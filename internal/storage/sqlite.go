package storage

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// Connection-pool sizing for the interaction log store. WAL mode lets
// readers run concurrently with each other and with a single writer,
// so raising MaxOpenConns unblocks parallel GET /api/v1/logs calls
// while the bounded log worker pool is appending rows in the
// background. Eight connections is a conservative ceiling — modest
// enough that file-handle and goroutine pressure stays bounded on
// constrained hosts, generous enough that a typical dashboard/SDK
// mix does not queue behind a single connection.
const (
	maxOpenConns = 8
	maxIdleConns = 8
)

const schema = `
CREATE TABLE IF NOT EXISTS interaction_logs (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    timestamp       TEXT    NOT NULL DEFAULT (datetime('now')),
    tenant_id       TEXT    NOT NULL DEFAULT '',
    agent_name      TEXT    NOT NULL,
    session_id      TEXT    NOT NULL DEFAULT '',
    protocol        TEXT    NOT NULL DEFAULT '',
    request_method  TEXT    NOT NULL DEFAULT 'POST',
    request_path    TEXT    NOT NULL DEFAULT '',
    request_body    TEXT,
    response_status INTEGER NOT NULL DEFAULT 200,
    response_body   TEXT,
    latency_ms      INTEGER NOT NULL DEFAULT 0,
    tool_calls_count INTEGER DEFAULT 0,
    streaming       INTEGER DEFAULT 0,
    error           TEXT,
    scenario_name   TEXT    DEFAULT '',
    truncated       INTEGER DEFAULT 0,
    chaos_action    TEXT    DEFAULT '',
    chaos_source    TEXT    DEFAULT '',
    chaos_seed      INTEGER,
    chaos_rate      REAL,
    source          TEXT    NOT NULL DEFAULT 'http',
    stream_model    TEXT    NOT NULL DEFAULT '',
    stream_prompt   INTEGER NOT NULL DEFAULT 0,
    stream_output   INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS idx_logs_agent     ON interaction_logs(agent_name);
CREATE INDEX IF NOT EXISTS idx_logs_session   ON interaction_logs(session_id);
CREATE INDEX IF NOT EXISTS idx_logs_timestamp ON interaction_logs(timestamp);
`

// SQLiteStore manages SQLite-backed interaction log storage.
type SQLiteStore struct {
	db *sql.DB
}

// NewSQLiteStore opens or creates a SQLite database at the given path.
//
// The DSN configures the standard WAL-mode tuning for log-class
// workloads:
//
//   - journal_mode=WAL   — concurrent readers + single writer without
//     blocking each other.
//   - synchronous=NORMAL — standard WAL pairing; durable against
//     process crashes, can lose the last ~millisecond of writes on a
//     hard power-off. Acceptable for interaction logs, which are a
//     debugging aid rather than a system of record.
//   - busy_timeout=5000  — lock-contention backoff in ms.
//
// Connection-pool sizing (MaxOpenConns=8) was raised from the v0.1
// default of 1 so GET /api/v1/logs, GET /api/v1/costs, and the async
// log worker can all make progress in parallel. Note that the
// tenancy store still deliberately uses MaxOpenConns=1 for a
// different reason (the `Resolve` path holds a Rows iterator open
// while issuing an UPDATE on the same connection; see
// internal/tenancy/store.go for the inline comment explaining that
// constraint). Do not copy that pattern here.
func NewSQLiteStore(dbPath string) (*SQLiteStore, error) {
	dsn := dbPath + "?_pragma=journal_mode(wal)&_pragma=synchronous(normal)&_pragma=busy_timeout(5000)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("opening database %s: %w", dbPath, err)
	}

	db.SetMaxOpenConns(maxOpenConns)
	db.SetMaxIdleConns(maxIdleConns)

	// Apply schema.
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("applying schema: %w", err)
	}
	if err := migrate(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrating schema: %w", err)
	}

	return &SQLiteStore{db: db}, nil
}

func migrate(db *sql.DB) error {
	hasTenant, err := columnExists(db, "interaction_logs", "tenant_id")
	if err != nil {
		return err
	}
	if !hasTenant {
		if _, err := db.Exec(`ALTER TABLE interaction_logs ADD COLUMN tenant_id TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	// truncated landed with the log-fidelity slice (REF-04). Additive,
	// defaulted to 0, so pre-existing rows read back as "not truncated".
	hasTruncated, err := columnExists(db, "interaction_logs", "truncated")
	if err != nil {
		return err
	}
	if !hasTruncated {
		if _, err := db.Exec(`ALTER TABLE interaction_logs ADD COLUMN truncated INTEGER DEFAULT 0`); err != nil {
			return err
		}
	}
	for _, column := range []string{"chaos_action", "chaos_source"} {
		exists, columnErr := columnExists(db, "interaction_logs", column)
		if columnErr != nil {
			return columnErr
		}
		if !exists {
			if _, columnErr = db.Exec(`ALTER TABLE interaction_logs ADD COLUMN ` + column + ` TEXT DEFAULT ''`); columnErr != nil {
				return columnErr
			}
		}
	}
	for column, kind := range map[string]string{
		"chaos_seed":    "INTEGER",
		"chaos_rate":    "REAL",
		"stream_model":  "TEXT NOT NULL DEFAULT ''",
		"stream_prompt": "INTEGER NOT NULL DEFAULT 0",
		"stream_output": "INTEGER NOT NULL DEFAULT 0",
	} {
		exists, columnErr := columnExists(db, "interaction_logs", column)
		if columnErr != nil {
			return columnErr
		}
		if !exists {
			if _, columnErr = db.Exec(`ALTER TABLE interaction_logs ADD COLUMN ` + column + ` ` + kind); columnErr != nil {
				return columnErr
			}
		}
	}
	// source landed when pipeline runs started being recorded. Defaulted to
	// 'http' so pre-existing rows read back as what they were: every row
	// written before this column existed came through the HTTP layer.
	hasSource, err := columnExists(db, "interaction_logs", "source")
	if err != nil {
		return err
	}
	if !hasSource {
		if _, err := db.Exec(`ALTER TABLE interaction_logs ADD COLUMN source TEXT NOT NULL DEFAULT 'http'`); err != nil {
			return err
		}
	}
	// Composite (tenant_id, id DESC) index for the tenant-scoped dashboard query
	// `WHERE tenant_id = ? ORDER BY id DESC LIMIT ?`: it serves both the equality
	// filter and the id-desc ordering from one index, so SQLite skips a separate
	// sort and the LIMIT short-circuits (PERF-13).
	if _, err = db.Exec(`CREATE INDEX IF NOT EXISTS idx_logs_tenant_id ON interaction_logs(tenant_id, id DESC)`); err != nil {
		return err
	}
	// The old single-column tenant index is now redundant — the composite's
	// leftmost column serves the same `WHERE tenant_id = ?` equality (incl.
	// DeleteForTenant) — so drop it to avoid the extra per-insert write cost.
	_, err = db.Exec(`DROP INDEX IF EXISTS idx_logs_tenant`)
	return err
}

func columnExists(db *sql.DB, table, column string) (bool, error) {
	rows, err := db.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, typ string
		var notNull int
		var defaultValue any
		var pk int
		if err := rows.Scan(&cid, &name, &typ, &notNull, &defaultValue, &pk); err != nil {
			return false, err
		}
		if name == column {
			return true, nil
		}
	}
	return false, rows.Err()
}

// Log inserts a single interaction log record.
func (s *SQLiteStore) Log(ctx context.Context, entry *InteractionLog) error {
	entry.Timestamp = NormalizeTimestamp(entry.Timestamp)
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO interaction_logs
			(timestamp, tenant_id, agent_name, session_id, protocol, request_method, request_path,
			 request_body, response_status, response_body, latency_ms,
			 tool_calls_count, streaming, error, scenario_name, truncated, chaos_action, chaos_source, chaos_seed, chaos_rate, source, stream_model, stream_prompt, stream_output)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		entry.Timestamp, entry.TenantID, entry.AgentName, entry.SessionID, entry.Protocol,
		entry.RequestMethod, entry.RequestPath,
		entry.RequestBody, entry.ResponseStatus, entry.ResponseBody,
		entry.LatencyMs, entry.ToolCallsCount, boolToInt(entry.Streaming),
		entry.Error, entry.ScenarioName, boolToInt(entry.Truncated), entry.ChaosAction, entry.ChaosSource, entry.ChaosSeed, entry.ChaosRate,
		defaultSource(entry.Source), entry.StreamUsage.Model, entry.StreamUsage.PromptTokens, entry.StreamUsage.CompletionTokens,
	)
	if err != nil {
		return err
	}
	// Populate the ID on the passed entry so async consumers
	// (LogBroadcaster subscribers, for example) can surface a clickable
	// /logs/{id} link to their clients. LastInsertId failures are not
	// fatal — the row is already persisted.
	if id, lerr := res.LastInsertId(); lerr == nil {
		entry.ID = id
	}
	return nil
}

// Query retrieves interaction logs matching the given filter.
func (s *SQLiteStore) Query(ctx context.Context, filter InteractionFilter) ([]InteractionLog, error) {
	query := `SELECT id, timestamp, tenant_id, agent_name, session_id, protocol,
		request_method, request_path, request_body, response_status,
		response_body, latency_ms, tool_calls_count, streaming, error, scenario_name, truncated, chaos_action, chaos_source, chaos_seed, chaos_rate, source, stream_model, stream_prompt, stream_output
		FROM interaction_logs WHERE 1=1`

	var args []any

	if filter.FilterTenantID {
		query += " AND tenant_id = ?"
		args = append(args, filter.TenantID)
	}
	if filter.AgentName != "" {
		query += " AND agent_name = ?"
		args = append(args, filter.AgentName)
	}
	if filter.SessionID != "" {
		query += " AND session_id = ?"
		args = append(args, filter.SessionID)
	} else if filter.SessionPrefix != "" {
		// LIKE 'prefix%' with no leading wildcard, so idx_logs_session is still
		// usable as a range scan. ESCAPE makes _ and % in a caller-supplied
		// prefix literal — a session id containing one would otherwise widen
		// the match silently, and "_" appears in ids more often than anyone
		// expects.
		query += ` AND session_id LIKE ? ESCAPE '\'`
		args = append(args, escapeLikePrefix(filter.SessionPrefix)+"%")
	}
	if filter.Since != "" {
		query += " AND timestamp >= ?"
		args = append(args, NormalizeTimestamp(filter.Since))
	}
	if filter.Until != "" {
		query += " AND timestamp <= ?"
		args = append(args, NormalizeTimestamp(filter.Until))
	}

	query += " ORDER BY id DESC"

	limit := filter.Limit
	if limit <= 0 {
		limit = DefaultLimit
	}
	if limit > MaxLimit {
		limit = MaxLimit
	}
	query += fmt.Sprintf(" LIMIT %d", limit)

	if filter.Offset > 0 {
		query += fmt.Sprintf(" OFFSET %d", filter.Offset)
	}

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("querying logs: %w", err)
	}
	defer rows.Close()

	// Pre-size to the page limit so a full page fills without growslice churn
	// (PERF-20). limit is already clamped to [1, MaxLimit] above.
	logs := make([]InteractionLog, 0, limit)
	for rows.Next() {
		var log InteractionLog
		var streaming, truncated int
		var errStr, reqBody, respBody, scenarioName, chaosAction, chaosSource sql.NullString
		var chaosSeed sql.NullInt64
		var chaosRate sql.NullFloat64
		if err := rows.Scan(
			&log.ID, &log.Timestamp, &log.TenantID, &log.AgentName, &log.SessionID,
			&log.Protocol, &log.RequestMethod, &log.RequestPath,
			&reqBody, &log.ResponseStatus,
			&respBody, &log.LatencyMs, &log.ToolCallsCount,
			&streaming, &errStr, &scenarioName, &truncated, &chaosAction, &chaosSource, &chaosSeed, &chaosRate,
			&log.Source, &log.StreamUsage.Model, &log.StreamUsage.PromptTokens, &log.StreamUsage.CompletionTokens,
		); err != nil {
			return nil, fmt.Errorf("scanning row: %w", err)
		}
		log.Streaming = streaming != 0
		log.Truncated = truncated != 0
		log.Error = errStr.String
		log.RequestBody = reqBody.String
		log.ResponseBody = respBody.String
		log.ScenarioName = scenarioName.String
		log.ChaosAction = chaosAction.String
		log.ChaosSource = chaosSource.String
		if chaosSeed.Valid {
			log.ChaosSeed = &chaosSeed.Int64
		}
		if chaosRate.Valid {
			log.ChaosRate = &chaosRate.Float64
		}
		logs = append(logs, log)
	}
	return logs, rows.Err()
}

// GetByID retrieves a single interaction log by its ID.
func (s *SQLiteStore) GetByID(ctx context.Context, id int64) (*InteractionLog, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, timestamp, tenant_id, agent_name, session_id, protocol,
			request_method, request_path, request_body, response_status,
			response_body, latency_ms, tool_calls_count, streaming, error, scenario_name, truncated, chaos_action, chaos_source, chaos_seed, chaos_rate, source, stream_model, stream_prompt, stream_output
		FROM interaction_logs WHERE id = ?`, id)

	var log InteractionLog
	var streaming, truncated int
	var errStr, reqBody, respBody, scenarioName, chaosAction, chaosSource sql.NullString
	var chaosSeed sql.NullInt64
	var chaosRate sql.NullFloat64
	if err := row.Scan(
		&log.ID, &log.Timestamp, &log.TenantID, &log.AgentName, &log.SessionID,
		&log.Protocol, &log.RequestMethod, &log.RequestPath,
		&reqBody, &log.ResponseStatus,
		&respBody, &log.LatencyMs, &log.ToolCallsCount,
		&streaming, &errStr, &scenarioName, &truncated, &chaosAction, &chaosSource, &chaosSeed, &chaosRate,
		&log.Source, &log.StreamUsage.Model, &log.StreamUsage.PromptTokens, &log.StreamUsage.CompletionTokens,
	); err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, fmt.Errorf("getting log %d: %w", id, err)
	}
	log.Streaming = streaming != 0
	log.Truncated = truncated != 0
	log.Error = errStr.String
	log.RequestBody = reqBody.String
	log.ResponseBody = respBody.String
	log.ScenarioName = scenarioName.String
	log.ChaosAction = chaosAction.String
	log.ChaosSource = chaosSource.String
	if chaosSeed.Valid {
		log.ChaosSeed = &chaosSeed.Int64
	}
	if chaosRate.Valid {
		log.ChaosRate = &chaosRate.Float64
	}
	return &log, nil
}

// DeleteAll removes all interaction logs. Returns the number of deleted rows.
func (s *SQLiteStore) DeleteAll(ctx context.Context) (int64, error) {
	result, err := s.db.ExecContext(ctx, "DELETE FROM interaction_logs")
	if err != nil {
		return 0, fmt.Errorf("deleting logs: %w", err)
	}
	return result.RowsAffected()
}

// DeleteForTenant removes interaction logs owned by tenantID. Returns
// the number of deleted rows.
func (s *SQLiteStore) DeleteForTenant(ctx context.Context, tenantID string) (int64, error) {
	result, err := s.db.ExecContext(ctx, "DELETE FROM interaction_logs WHERE tenant_id = ?", tenantID)
	if err != nil {
		return 0, fmt.Errorf("deleting logs for tenant: %w", err)
	}
	return result.RowsAffected()
}

// Count returns the total number of interaction logs.
func (s *SQLiteStore) Count(ctx context.Context) (int64, error) {
	var count int64
	err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM interaction_logs").Scan(&count)
	return count, err
}

// Ping verifies the database is reachable. It is the readiness probe's store
// check (R9): a connection round-trip, deliberately NOT a SELECT COUNT(*) —
// readiness must stay O(1) as the log table grows, and "can we talk to the
// database" is the question being asked.
func (s *SQLiteStore) Ping(ctx context.Context) error {
	return s.db.PingContext(ctx)
}

// Close closes the database connection.
func (s *SQLiteStore) Close() error {
	return s.db.Close()
}

// DatabaseSize returns approximate database size by querying page_count * page_size.
func (s *SQLiteStore) DatabaseSize(ctx context.Context) (int64, error) {
	var pageCount, pageSize int64
	if err := s.db.QueryRowContext(ctx, "PRAGMA page_count").Scan(&pageCount); err != nil {
		return 0, err
	}
	if err := s.db.QueryRowContext(ctx, "PRAGMA page_size").Scan(&pageSize); err != nil {
		return 0, err
	}
	return pageCount * pageSize, nil
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// PruneToMaxRows enforces a retention bound on the interaction-log table by
// deleting the oldest rows beyond the newest `max` (SEC-05). max <= 0 is a no-op
// (unlimited retention). Returns the number of rows deleted.
//
// The subquery finds the id of the (max+1)-th newest row; every row at or below
// it is older than the retained window and is removed. When the table holds <=
// max rows the OFFSET lands past the end, the subquery is NULL, and `id <= NULL`
// matches nothing — so nothing is deleted.
func (s *SQLiteStore) PruneToMaxRows(ctx context.Context, max int) (int64, error) {
	if max <= 0 {
		return 0, nil
	}
	res, err := s.db.ExecContext(ctx,
		`DELETE FROM interaction_logs WHERE id <= (
			SELECT id FROM interaction_logs ORDER BY id DESC LIMIT 1 OFFSET ?
		)`, max)
	if err != nil {
		return 0, fmt.Errorf("pruning interaction logs: %w", err)
	}
	return res.RowsAffected()
}

// TruncateBody returns a truncated version of a body string for summaries.
func TruncateBody(body string, maxLen int) string {
	if len(body) <= maxLen {
		return body
	}
	return body[:maxLen] + "..."
}

// SanitizeBody masks common API-key patterns (sk-*, key-*, Bearer tokens) in a
// body, replacing every occurrence's value with "***". It is idempotent:
// SanitizeBody(SanitizeBody(x)) == SanitizeBody(x). Used for log sanitization
// and cassette redaction (R-03).
func SanitizeBody(body string) string {
	sanitized := body
	for _, pattern := range []string{"sk-", "key-", "Bearer "} {
		offset := 0
		for {
			idx := strings.Index(sanitized[offset:], pattern)
			if idx < 0 {
				break
			}
			valStart := offset + idx + len(pattern)
			// Idempotent: skip an occurrence that is ALREADY fully masked — the
			// prefix is followed by "***" and then a value delimiter (or end of
			// string). This keeps SanitizeBody(SanitizeBody(x)) == SanitizeBody(x)
			// without mistaking a real secret like "sk-***moresecret" (where more
			// non-delimiter bytes follow the stars) for an already-masked token,
			// which would otherwise leave "moresecret" in the clear.
			if strings.HasPrefix(sanitized[valStart:], "***") {
				after := valStart + 3
				if after >= len(sanitized) || sanitized[after] == '"' || sanitized[after] == ' ' || sanitized[after] == ',' {
					offset = after
					continue
				}
			}
			end := valStart
			if pattern == "key-" {
				// A "key-" value is the run of key characters after the prefix.
				// Scanning to the next quote, space or comma instead made a key
				// followed by other punctuation ("key-abc…; rest") fail the
				// key-shape check below and stay in the clear.
				for end < len(sanitized) && isKeyChar(sanitized[end]) {
					end++
				}
			} else {
				for end < len(sanitized) && sanitized[end] != '"' && sanitized[end] != ' ' && sanitized[end] != ',' {
					end++
				}
			}
			// "sk-" and "key-" only start a credential at a word boundary and
			// when a credential-shaped value follows. Matching them anywhere
			// turned prose such as "risk-based" and "turkey-dinner" into
			// "risk-***" and "turkey-***", silently altering logged and
			// recorded content (review P-14). "Bearer " always precedes a token.
			if pattern != "Bearer " && !looksLikeKey(sanitized, offset+idx, valStart, end) {
				offset = valStart
				continue
			}
			sanitized = sanitized[:valStart] + "***" + sanitized[end:]
			offset = valStart + 3 // advance past the inserted "***"
		}
	}
	return sanitized
}

// minKeyDashValueLen is the shortest value after "key-" treated as a key
// (Mailgun-style keys are 32 hex characters); "key-value" in prose is not.
const minKeyDashValueLen = 16

// looksLikeKey reports whether the prefix at prefixStart begins a credential.
// Both prefixes must start a word (the preceding byte is not a letter or
// digit). "key-" is an ordinary English compound, so it additionally needs a
// credential-shaped value (letters, digits, '_' or '-', at least
// minKeyDashValueLen bytes); "sk-" at a word start is always treated as a key.
func looksLikeKey(s string, prefixStart, valStart, end int) bool {
	if prefixStart > 0 && isAlnum(s[prefixStart-1]) {
		return false
	}
	if !strings.HasPrefix(s[prefixStart:], "key-") {
		return true
	}
	if end-valStart < minKeyDashValueLen {
		return false
	}
	for i := valStart; i < end; i++ {
		if !isKeyChar(s[i]) {
			return false
		}
	}
	return true
}

// isKeyChar reports whether c can appear in a "key-" credential value.
func isKeyChar(c byte) bool {
	return isAlnum(c) || c == '_' || c == '-'
}

func isAlnum(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

// escapeLikePrefix makes a caller-supplied string safe as a LIKE prefix: the
// wildcards _ and % and the escape character itself become literals. Without
// it, a session id containing "_" would match any character in that position
// and quietly return rows from other sessions.
func escapeLikePrefix(prefix string) string {
	// Order matters only in that NewReplacer never re-scans its own output, so
	// the backslash rule cannot double-escape what the other two produce.
	r := strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`)
	return r.Replace(prefix)
}

// defaultSource keeps the wire value honest for callers that predate the field:
// everything written through the HTTP layer leaves Source empty, and that is
// what it is. A row is only "pipeline" when something says so explicitly.
func defaultSource(source string) string {
	if source == "" {
		return SourceHTTP
	}
	return source
}

// TimestampLayout is how interaction-log timestamps are stored: RFC3339 with
// a fixed nine-digit fraction, always UTC, so the Since/Until string
// comparisons order rows by time. Callers wrote three formats into one column
// (RFC3339, RFC3339Nano, SQLite's datetime default) and the lexical filters
// misordered rows at sub-second boundaries (review P-19).
const TimestampLayout = "2006-01-02T15:04:05.000000000Z07:00"

// NormalizeTimestamp rewrites an RFC3339 timestamp into TimestampLayout. An
// empty value becomes the current time (a blank timestamp used to be stored
// as ”, audit L-34); a value that does not parse is kept as given.
func NormalizeTimestamp(ts string) string {
	if strings.TrimSpace(ts) == "" {
		return time.Now().UTC().Format(TimestampLayout)
	}
	t, err := time.Parse(time.RFC3339Nano, ts)
	if err != nil {
		return ts
	}
	return t.UTC().Format(TimestampLayout)
}

package server

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mockagents/mockagents/internal/engine"
	"github.com/mockagents/mockagents/internal/pricing"
	"github.com/mockagents/mockagents/internal/storage"
	"github.com/mockagents/mockagents/internal/tenancy"
)

// LogHandlers holds dependencies for log query API handlers.
type LogHandlers struct {
	Store  *storage.SQLiteStore
	Prices *pricing.Table // optional; when nil, cost fields are zero.
	// Broadcaster is set when live-stream subscriptions are enabled.
	// Nil disables StreamLogs; the server only mounts the route when
	// this field is non-nil.
	Broadcaster *LogBroadcaster
	// StreamHeartbeat overrides the SSE keepalive cadence. Zero uses
	// the default 15s. Tests may set a short duration.
	StreamHeartbeat time.Duration
}

// LogWithCost is the wire shape returned by ListLogs when a pricing
// table is configured. It embeds InteractionLog and adds a computed
// cost breakdown from the adapter or the saved response body.
type LogWithCost struct {
	storage.InteractionLog
	PromptTokens     int     `json:"prompt_tokens"`
	CompletionTokens int     `json:"completion_tokens"`
	Model            string  `json:"model,omitempty"`
	CostUSD          float64 `json:"cost_usd"`
}

// interactionUsage prefers generated counts. Gemini JSON-array streams also
// contain wire usage, which must never be charged a second time.
func interactionUsage(row *storage.InteractionLog, body string) pricing.Usage {
	if row.StreamUsage.Model != "" || row.StreamUsage.Total() > 0 {
		return row.StreamUsage
	}
	return pricing.ExtractUsageForPath([]byte(body), row.RequestPath)
}

// annotate projects an interaction with its usage and estimated cost.
func annotate(row storage.InteractionLog, table *pricing.Table) LogWithCost {
	out := LogWithCost{InteractionLog: row}
	if table == nil {
		return out
	}
	usage := interactionUsage(&row, row.ResponseBody)
	out.PromptTokens = usage.PromptTokens
	out.CompletionTokens = usage.CompletionTokens
	out.Model = usage.Model
	out.CostUSD = table.Estimate(usage.Model, usage.PromptTokens, usage.CompletionTokens)
	return out
}

// ListLogs handles GET /api/v1/logs with optional filtering.
func (h *LogHandlers) ListLogs(w http.ResponseWriter, r *http.Request) {
	if h.Store == nil {
		writeError(w, http.StatusServiceUnavailable, "logging is not enabled")
		return
	}

	since, ok := parseTimestampParam(w, r.URL.Query().Get("since"), "since")
	if !ok {
		return
	}
	until, ok := parseTimestampParam(w, r.URL.Query().Get("until"), "until")
	if !ok {
		return
	}
	filter := storage.InteractionFilter{
		AgentName: r.URL.Query().Get("agent"),
		SessionID: r.URL.Query().Get("session_id"),
		// session_prefix exists because a pipeline run scopes each node's
		// session as "<session>::<pipeline>::<node>". The id the caller
		// submitted therefore matches nothing under equality, and "show me what
		// this run did" had no answer.
		SessionPrefix: r.URL.Query().Get("session_prefix"),
		Since:         since,
		Until:         until,
	}
	if tenantID := callerTenantID(r); tenantID != "" {
		filter.TenantID = tenantID
		filter.FilterTenantID = true
	}

	if limitStr := r.URL.Query().Get("limit"); limitStr != "" {
		limit, ok := parseBoundedInt(w, limitStr, "limit", 1, maxListLimit)
		if !ok {
			return
		}
		filter.Limit = limit
	}

	if offsetStr := r.URL.Query().Get("offset"); offsetStr != "" {
		offset, ok := parseBoundedInt(w, offsetStr, "offset", 0, maxListOffset)
		if !ok {
			return
		}
		filter.Offset = offset
	}

	logs, err := h.Store.Query(r.Context(), filter)
	if err != nil {
		// Generic 500 to the client; the wrapped detail is logged server-side so
		// SQLite/driver internals don't leak over the wire (SEC-02 / F-TN-006).
		writeServerError(w, fmt.Errorf("querying logs: %w", err))
		return
	}

	if logs == nil {
		logs = []storage.InteractionLog{}
	}
	// Annotate every row with computed token counts and cost pulled
	// from saved stream counts or the stored response body. Without prices this is a
	// cheap zero-cost passthrough.
	//
	// JSON cost can depend on the response body, so the
	// projection below has to come AFTER annotation or a metadata-only listing
	// would silently report every request as free.
	annotated := make([]LogWithCost, len(logs))
	for i, row := range logs {
		annotated[i] = annotate(row, h.Prices)
	}
	if metadataOnly(r) {
		for i := range annotated {
			annotated[i].RequestBody = ""
			annotated[i].ResponseBody = ""
		}
	}
	writeJSON(w, http.StatusOK, annotated)
}

// metadataOnly reports whether the caller asked for a body-free listing
// (`?fields=meta`).
//
// This is a real privacy boundary rather than a display one: without it every
// captured body in the window crosses the network before anyone asks to see a
// single one, and a UI that hides them can only claim they are not SHOWN, not
// that they were not sent. Bodies are then fetched one row at a time from
// GET /api/v1/logs/{id}.
//
// Any other value of `fields` returns the full row. An unknown projection must
// not silently drop data a caller is relying on, and rejecting it would break
// clients written against the older route for no benefit.
func metadataOnly(r *http.Request) bool {
	return r.URL.Query().Get("fields") == "meta"
}

// GetLog handles GET /api/v1/logs/{id}.
func (h *LogHandlers) GetLog(w http.ResponseWriter, r *http.Request) {
	if h.Store == nil {
		writeError(w, http.StatusServiceUnavailable, "logging is not enabled")
		return
	}

	idStr := r.PathValue("id")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid log ID")
		return
	}

	log, err := h.Store.GetByID(r.Context(), id)
	if err != nil {
		writeServerError(w, fmt.Errorf("fetching log %d: %w", id, err))
		return
	}
	if log == nil {
		writeError(w, http.StatusNotFound, fmt.Sprintf("log %d not found", id))
		return
	}
	if tenantID := callerTenantID(r); tenantID != "" && log.TenantID != tenantID {
		writeError(w, http.StatusNotFound, fmt.Sprintf("log %d not found", id))
		return
	}
	writeJSON(w, http.StatusOK, log)
}

// DeleteLogs handles DELETE /api/v1/logs.
func (h *LogHandlers) DeleteLogs(w http.ResponseWriter, r *http.Request) {
	if h.Store == nil {
		writeError(w, http.StatusServiceUnavailable, "logging is not enabled")
		return
	}

	var (
		count int64
		err   error
	)
	if tenantID := callerTenantID(r); tenantID != "" {
		count, err = h.Store.DeleteForTenant(r.Context(), tenantID)
	} else {
		count, err = h.Store.DeleteAll(r.Context())
	}
	if err != nil {
		writeServerError(w, fmt.Errorf("deleting logs: %w", err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"deleted_count": count,
	})
}

// captureWriterPool recycles captureWriter instances across requests.
// Each request acquires a writer, uses it for the duration of the
// handler chain, snapshots the body (which produces a defensive copy
// for the async worker), and releases the writer back to the pool
// before returning. The body slice's backing array is reused across
// acquisitions via `body[:0]`, which is the primary win on the hot
// path: a 1 KiB response no longer allocates a fresh slice per
// request under sustained load.
//
// Safe because:
//  1. The captured body is only ever read via snapshot(), which
//     copies bytes into a new slice the worker owns.
//  2. Release clears ResponseWriter to nil before returning to the
//     pool, so a stale pointer can never escape.
//  3. append(body[:0], ...) preserves the backing array across Put
//     cycles without retaining references to the old request.
var captureWriterPool = sync.Pool{
	New: func() any { return &captureWriter{} },
}

// acquireCaptureWriter gets a captureWriter from the pool and binds
// it to the given ResponseWriter. The returned writer has its body
// reset to an empty slice that shares any previously allocated
// backing array.
func acquireCaptureWriter(w http.ResponseWriter) *captureWriter {
	cw := captureWriterPool.Get().(*captureWriter)
	cw.ResponseWriter = w
	cw.statusCode = http.StatusOK
	cw.capture = true
	cw.truncated = false
	cw.streaming = false
	cw.sniffed = false
	cw.hijacked = false
	cw.body = cw.body[:0]
	return cw
}

// releaseCaptureWriter returns a captureWriter to the pool. Clearing
// the embedded ResponseWriter is essential — leaving a stale
// reference would pin the outer http.ResponseWriter (and whatever
// connection state it wraps) in memory for the lifetime of the pool
// entry.
func releaseCaptureWriter(cw *captureWriter) {
	cw.ResponseWriter = nil
	// Drop the backing array if it grew pathologically large so the
	// pool does not turn into a per-process memory high-water mark.
	// The normal case (small responses) keeps the slice for reuse.
	if cap(cw.body) > maxCaptureBodyBytes/4 {
		cw.body = nil
	}
	captureWriterPool.Put(cw)
}

// reqBodyBufPool recycles the bytes.Buffer instances that back the
// request-body tee, mirroring captureWriterPool on the response side so
// capturing the request payload doesn't allocate a fresh buffer per
// loggable request under sustained load.
var reqBodyBufPool = sync.Pool{
	New: func() any { return new(bytes.Buffer) },
}

// reqBodyCaptureReader wraps the request body so the interaction-capture
// middleware records up to maxCaptureBodyBytes of the bytes the handler
// actually reads. Wrapping (rather than draining the body up front and
// restoring it) preserves the upstream http.MaxBytesReader semantics: the
// handler reads straight through to the limited body and sees exactly the
// errors it would without capture. Bytes beyond the cap flip truncated and
// are not buffered, bounding worst-case memory the same way the response
// writer does.
type reqBodyCaptureReader struct {
	rc        io.ReadCloser
	buf       *bytes.Buffer
	truncated bool
}

func (t *reqBodyCaptureReader) Read(p []byte) (int, error) {
	n, err := t.rc.Read(p)
	if n > 0 {
		room := maxCaptureBodyBytes - t.buf.Len()
		switch {
		case room <= 0:
			t.truncated = true
		case n <= room:
			t.buf.Write(p[:n])
		default:
			t.buf.Write(p[:room])
			t.truncated = true
		}
	}
	return n, err
}

func (t *reqBodyCaptureReader) Close() error { return t.rc.Close() }

// LogBodyMode controls how much of a captured response body the interaction-log
// store persists, so privacy-sensitive deployments can redact or drop bodies
// that may carry sensitive content (SEC-05). Configured via MOCKAGENTS_LOG_BODIES.
type LogBodyMode string

const (
	// LogBodyFull persists the response body verbatim (default; v0.1 behavior).
	LogBodyFull LogBodyMode = "full"
	// LogBodySanitized redacts obvious secret tokens (sk-/key-/Bearer) before
	// persisting, leaving the usage block intact so cost annotation still works.
	LogBodySanitized LogBodyMode = "sanitized"
	// LogBodyNone drops the response body entirely. Body-derived cost/token
	// annotation is unavailable for rows captured in this mode.
	LogBodyNone LogBodyMode = "none"
)

// ParseLogBodyMode parses an operator-supplied capture mode strictly: blank
// means full, the three names are case-insensitive, and anything else is an
// error. MOCKAGENTS_LOG_BODIES is a privacy control, so a typo such as "NONE "
// or "sanitised" must not fall back to capturing every body in full, which is
// what NormalizeLogBodyMode does (2026-10-06 review C-05).
func ParseLogBodyMode(s string) (LogBodyMode, error) {
	switch mode := LogBodyMode(strings.ToLower(strings.TrimSpace(s))); mode {
	case "", LogBodyFull:
		return LogBodyFull, nil
	case LogBodySanitized, LogBodyNone:
		return mode, nil
	default:
		return "", fmt.Errorf("MOCKAGENTS_LOG_BODIES=%q is not a capture mode (use full, sanitized or none)", s)
	}
}

// NormalizeLogBodyMode maps a (possibly empty or unknown) mode string to a valid
// LogBodyMode, defaulting to LogBodyFull so an unset/garbage value preserves the
// historical behavior rather than silently dropping data.
func NormalizeLogBodyMode(s string) LogBodyMode {
	switch LogBodyMode(s) {
	case LogBodySanitized:
		return LogBodySanitized
	case LogBodyNone:
		return LogBodyNone
	default:
		return LogBodyFull
	}
}

// applyLogBodyMode transforms the captured body into the form to persist.
func applyLogBodyMode(mode LogBodyMode, body string) string {
	switch mode {
	case LogBodyNone:
		return ""
	case LogBodySanitized:
		return storage.SanitizeBody(body)
	default:
		return body
	}
}

// InteractionCapture is middleware that captures request/response data for logging.
//
// The writer buffers up to maxCaptureBodyBytes of the response body
// in memory so downstream cost-estimation (see internal/pricing) has
// the usage block to parse. Streaming responses are recognized by
// Content-Type and skip the body buffer to avoid pinning SSE chunks.
//
// Persistence is delegated to a LogWorker: the middleware builds the
// entry on the request goroutine and submits it to a bounded queue
// drained by a fixed worker pool. The old "spawn one goroutine per
// request" pattern caused unbounded fan-out under load (~54 % cum GC
// at 1.7 M ops/sec in the baseline profile). Submit is non-blocking;
// overflow increments the worker's Dropped counter.
//
// The captureWriter itself is pooled via captureWriterPool so each
// request reuses both the struct and the body slice's backing array.
// The optional spendHook receives only tenant identity and token usage.
func InteractionCapture(worker *LogWorker, bodyMode LogBodyMode, spendHook ...func(tenantID string, usage pricing.Usage)) func(http.Handler) http.Handler {
	var hook func(tenantID string, usage pricing.Usage)
	if len(spendHook) > 0 {
		hook = spendHook[0]
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Without a log store the capture still runs for the spend hook:
			// spend accrual must not depend on interaction logging being on, or
			// the monthly cap silently stops working when the log DB is
			// unavailable.
			logging := worker != nil && worker.store != nil
			if !logging && hook == nil {
				next.ServeHTTP(w, r)
				return
			}

			// Only log protocol adapter and engine endpoints.
			path := r.URL.Path
			if !isLoggablePath(path) {
				next.ServeHTTP(w, r)
				return
			}

			start := time.Now()
			cw := acquireCaptureWriter(w)
			defer releaseCaptureWriter(cw)

			// Attach a mutable RequestMeta to the context so the
			// adapter handlers can stamp the matched agent name,
			// model, protocol, scenario, tool count, and (on failure)
			// the engine error after resolution. Reading it back after
			// ServeHTTP returns gives an authoritative answer without
			// having to reparse the response body.
			r, meta := engine.WithRequestMeta(r)

			// Tee the request body so the persisted row can show what was
			// sent, subject to the configured privacy mode. LogBodyNone
			// skips capture entirely so the request payload is neither
			// buffered nor copied.
			var reqCap *reqBodyCaptureReader
			if bodyMode != LogBodyNone && r.Body != nil {
				buf := reqBodyBufPool.Get().(*bytes.Buffer)
				buf.Reset()
				reqCap = &reqBodyCaptureReader{rc: r.Body, buf: buf}
				r.Body = reqCap
			}

			next.ServeHTTP(cw, r)

			// Snapshot the captured request body (one copy into a string the
			// worker owns) and release the pooled buffer. Drop a pathologically
			// large backing array instead of pinning it in the pool, mirroring
			// releaseCaptureWriter.
			var reqBody string
			reqTruncated := false
			if reqCap != nil {
				reqBody = applyLogBodyMode(bodyMode, reqCap.buf.String())
				reqTruncated = reqCap.truncated
				if reqCap.buf.Cap() <= maxCaptureBodyBytes/4 {
					reqBodyBufPool.Put(reqCap.buf)
				}
			}

			// One independent copy of the body for the async worker; the
			// captureWriter is released and reused right after this block, so
			// the worker must not alias its pooled buffer.
			respBody := cw.bodyString()
			// cw.streaming was set by the writer the moment it sniffed a
			// stream Content-Type; for streams capture was disabled so respBody
			// is empty by design (F-LH-001 / X-SSE-001).
			streaming := cw.streaming
			agentName := meta.AgentName
			// If the engine never ran (validation error, chaos 429 before
			// resolve, etc.) fall back to a body probe so by_agent grouping
			// still captures something useful. Probe cw.body directly — it is
			// still live (release is deferred) — to avoid re-materializing it.
			if agentName == "" && respBody != "" {
				agentName = probeModel(cw.body)
			}

			// Apply the configured privacy mode to the body we persist (SEC-05).
			// The model probe above already ran against the raw body, so by_agent
			// grouping is unaffected even when the stored body is dropped.
			storedBody := applyLogBodyMode(bodyMode, respBody)

			// Truncated reflects whether the *persisted* body is clipped, so it
			// stays false in LogBodyNone where nothing is stored even if the
			// real payload was large.
			truncated := false
			if bodyMode != LogBodyNone {
				truncated = reqTruncated || cw.truncated
			}

			entry := &storage.InteractionLog{
				Timestamp:      start.UTC().Format(time.RFC3339),
				TenantID:       engine.TenantIDFromContext(r.Context()),
				Protocol:       meta.Protocol,
				RequestMethod:  r.Method,
				RequestPath:    path,
				RequestBody:    reqBody,
				ResponseStatus: cw.statusForLog(),
				LatencyMs:      time.Since(start).Milliseconds(),
				Streaming:      streaming,
				ResponseBody:   storedBody,
				AgentName:      agentName,
				ScenarioName:   meta.ScenarioName,
				ChaosAction:    cw.Header().Get("X-Mockagents-Chaos-Action"),
				ChaosSource:    cw.Header().Get("X-Mockagents-Chaos-Source"),
				ChaosSeed:      parseOptionalInt64(cw.Header().Get("X-Mockagents-Chaos-Seed")),
				ChaosRate:      parseOptionalFloat64(cw.Header().Get("X-Mockagents-Chaos-Rate")),
				ToolCallsCount: meta.ToolCallsCount,
				Error:          meta.Error,
				Truncated:      truncated,
			}
			// Prefer the engine session id the adapter resolved (the request's
			// X-Session-Id when the client sent one, otherwise the generated
			// sess-* id the turn history is keyed on). Fall back to the per-
			// request id when the engine never ran — e.g. a malformed request
			// rejected before the adapter built the inbound — so the row still
			// carries a correlatable id (F-LH-007).
			if meta.SessionID != "" {
				entry.SessionID = meta.SessionID
			} else if reqID := requestIDFromContext(r.Context()); reqID != "" {
				entry.SessionID = reqID
			}
			// Charge before queue submission, even when logging is disabled.
			// Stream frames never need to be copied or parsed for accounting.
			if entry.ResponseStatus >= 200 && entry.ResponseStatus < 300 {
				if u := meta.StreamUsage; u != nil {
					entry.StreamUsage = pricing.Usage{Model: u.Model, PromptTokens: u.PromptTokens, CompletionTokens: u.CompletionTokens}
				}
				if hook != nil {
					hook(entry.TenantID, interactionUsage(entry, respBody))
				}
			}
			if !logging {
				return
			}
			// Submit is non-blocking and drops on a full queue. The drop is
			// already metered (worker.Metrics().Dropped); surface it at debug
			// so an operator tailing logs can correlate a gap (F-LH-005).
			if !worker.Submit(entry) {
				worker.logger.Debug("interaction log dropped (queue full)",
					"path", path, "status", entry.ResponseStatus)
			}
		})
	}
}

func parseOptionalInt64(value string) *int64 {
	if value == "" {
		return nil
	}
	parsed, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return nil
	}
	return &parsed
}

func parseOptionalFloat64(value string) *float64 {
	if value == "" {
		return nil
	}
	parsed, err := strconv.ParseFloat(value, 64)
	if err != nil {
		return nil
	}
	return &parsed
}

// probeModel scans a response body for a top-level "model" string field and
// returns as soon as it finds one, so the engine-didn't-resolve fallback
// doesn't fully re-parse a body that can be up to maxCaptureBodyBytes just to
// read one field (F-LH-008). Returns "" when the body isn't a JSON object or
// has no top-level model. Nested "model" keys (inside choices/usage/etc.) are
// ignored — only the top-level field is the request's model.
func probeModel(body []byte) string {
	dec := json.NewDecoder(bytes.NewReader(body))
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('{') {
		return "" // not a JSON object
	}
	// Read top-level key/value pairs. dec.Token() yields the key (a string)
	// then the value; object/array values are skipped wholesale so nested
	// "model" keys (e.g. inside choices/usage) are ignored.
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return ""
		}
		key, _ := keyTok.(string)
		valTok, err := dec.Token()
		if err != nil {
			return ""
		}
		if d, ok := valTok.(json.Delim); ok && (d == '{' || d == '[') {
			if err := skipJSONValue(dec); err != nil {
				return ""
			}
			continue
		}
		if key == "model" {
			if s, ok := valTok.(string); ok {
				return s
			}
			return ""
		}
	}
	return ""
}

// skipJSONValue consumes tokens until the composite value whose opening
// delimiter was just read is fully closed.
func skipJSONValue(dec *json.Decoder) error {
	depth := 1
	for depth > 0 {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		if d, ok := tok.(json.Delim); ok {
			if d == '{' || d == '[' {
				depth++
			} else {
				depth--
			}
		}
	}
	return nil
}

// maxCaptureBodyBytes caps the response-body buffer used by the
// interaction-capture middleware. 1 MiB is enough for every tool-call
// response we care about in practice and bounds worst-case memory.
const maxCaptureBodyBytes = 1 << 20

func isLoggablePath(path string) bool {
	// The model-provider surfaces (OpenAI/Anthropic/Gemini) share one classifier
	// with the quota middleware (isLLMProviderPath) so logging and quota never
	// disagree about which routes count. /v1/engines/process is an internal engine
	// endpoint that isn't a public provider surface but is still logged.
	// /v1/moderations is logged but deliberately NOT in isLLMProviderPath: it is
	// free (no tokens/spend) so it is excluded from quota/billing, but its calls
	// still belong in the logs/dashboard/audit.
	return path == "/v1/engines/process" || path == "/v1/moderations" || isLLMProviderPath(path)
}

// captureWriter wraps ResponseWriter to capture the status code and,
// optionally, the response body (up to maxCaptureBodyBytes) so the
// interaction-capture middleware can persist it for downstream cost
// estimation.
type captureWriter struct {
	http.ResponseWriter
	statusCode int
	capture    bool
	body       []byte
	truncated  bool
	// streaming is set once the final Content-Type is sniffed and turns
	// out to be SSE, NDJSON, or AWS eventstream; capture is disabled in that case so the
	// stream's chunks are never buffered/pinned (F-LH-001). sniffed guards
	// the one-shot detection so it runs at most once per request.
	streaming bool
	sniffed   bool
	// hijacked is set when the handler took the connection over — a chaos
	// connection fault, which never writes a status line. Without it the log
	// would record the 200 statusCode is initialised to.
	hijacked bool
}

func (w *captureWriter) WriteHeader(code int) {
	w.statusCode = code
	// The Content-Type is final by the time WriteHeader runs, so this is
	// the right moment to decide whether to buffer the body.
	w.detectStreaming()
	w.ResponseWriter.WriteHeader(code)
}

// Unwrap exposes the wrapped writer so http.ResponseController can reach the
// underlying net.Conn for optional interfaces (Hijacker — used by the chaos
// connection-fault path, FB-03 slice 5 — plus ReaderFrom/SetWriteDeadline).
// Without it this wrapper would terminate the Unwrap chain and break Hijack.
func (w *captureWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

// Hijack records that the handler took the connection over, then delegates
// down the wrapper chain. Delegation goes through ResponseController rather
// than a direct type assertion because the writers below this one are
// wrappers too — the same shape as metricsWriter.Hijack, which solves this
// for the Prometheus counters.
//
// Intercepting Hijack is the only way to see a connection fault from
// middleware: the adapter hijacks and never calls WriteHeader, so the
// interaction log would otherwise record the 200 the writer starts at.
func (w *captureWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, buf, err := http.NewResponseController(w.ResponseWriter).Hijack()
	if err == nil {
		w.hijacked = true
		// Nothing more can reach this response, so stop buffering a body.
		w.capture = false
	}
	return conn, buf, err
}

// statusForLog reports 0 for a hijacked connection, matching what
// metricsWriter.statusForMetrics reports to the metrics registry: no HTTP
// status was ever sent. Recording 200 would have the log say the request
// succeeded while the client saw a TCP reset.
func (w *captureWriter) statusForLog() int {
	if w.hijacked {
		return 0
	}
	return w.statusCode
}

func (w *captureWriter) Write(p []byte) (int, error) {
	// A handler that writes without an explicit WriteHeader implies 200;
	// sniff here too so SSE started that way is still recognized before
	// the first chunk is buffered.
	w.detectStreaming()
	if w.capture && !w.truncated {
		remaining := maxCaptureBodyBytes - len(w.body)
		if remaining > 0 {
			take := len(p)
			if take > remaining {
				take = remaining
				w.truncated = true
			}
			w.body = append(w.body, p[:take]...)
		} else {
			w.truncated = true
		}
	}
	return w.ResponseWriter.Write(p)
}

// snapshot returns a defensive copy of the captured body for the
// async logger goroutine. Empty when capture is off or the response
// produced nothing.
// bodyString returns an independent, immutable copy of the captured body for
// the async log worker. `string(w.body)` copies the pooled bytes exactly once
// into a string the worker owns, so the captureWriter can be released and
// reused immediately afterward. This replaces the old snapshot()+string()
// double copy (PERF-09): one response-size allocation per loggable request
// instead of two. Empty when capture is off (e.g. SSE) or nothing was written.
func (w *captureWriter) bodyString() string {
	if !w.capture || len(w.body) == 0 {
		return ""
	}
	return string(w.body)
}

// detectStreaming inspects the final Content-Type exactly once. When the
// response is SSE, NDJSON, or AWS eventstream it records that fact and disables body capture
// so the stream's chunks are neither buffered nor pinned in memory
// (F-LH-001 / X-SSE-001). Matching tolerates a charset (or any) parameter
// via mime.ParseMediaType (F-LH-004).
func (w *captureWriter) detectStreaming() {
	if w.sniffed {
		return
	}
	w.sniffed = true
	if isEventStream(w.Header().Get("Content-Type")) {
		w.streaming = true
		w.capture = false
	}
}

// isEventStream reports whether a Content-Type header value denotes an SSE, NDJSON, or AWS
// eventstream, ignoring any media-type parameters (e.g.
// "text/event-stream; charset=utf-8"). Falls back to a prefix check when
// the header is malformed enough that mime.ParseMediaType rejects it.
func isEventStream(contentType string) bool {
	if contentType == "" {
		return false
	}
	if mediaType, _, err := mime.ParseMediaType(contentType); err == nil {
		return mediaType == "text/event-stream" || mediaType == "application/x-ndjson" || mediaType == "application/vnd.amazon.eventstream"
	}
	return strings.HasPrefix(contentType, "text/event-stream") || strings.HasPrefix(contentType, "application/x-ndjson") || strings.HasPrefix(contentType, "application/vnd.amazon.eventstream")
}

func (w *captureWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// StreamLogs implements GET /api/v1/logs/stream. It opens a long-lived
// Server-Sent Events response, subscribes to the LogBroadcaster, and
// writes each newly-persisted interaction log as one SSE frame:
//
//	event: log
//	data: {"id":42,"agent_name":"echo",...}
//
// A `:heartbeat\n\n` comment is emitted every 15s (configurable via
// StreamHeartbeat) so idle proxies don't reap the connection. When
// the client disconnects or the request context is cancelled the
// handler tears down the subscription and returns cleanly.
//
// Each frame is annotated with pricing data when a Prices table is
// configured, matching ListLogs' wire shape so the GUI can share its
// row-rendering code with the static log list.
// StreamMetrics implements GET /api/v1/logs/stream/metrics. Returns
// a JSON snapshot of every active /api/v1/logs/stream subscriber so
// operators can answer "is anyone currently falling behind?" — the
// cumulative per-tab drop count from §2.44 is per-subscription;
// this endpoint aggregates across every connection the server
// currently holds.
//
// Returns 503 when the broadcaster is nil (logging disabled) so
// clients get a clear error rather than an empty snapshot that
// could be misread as "no drops anywhere".
func (h *LogHandlers) StreamMetrics(w http.ResponseWriter, r *http.Request) {
	if h.Broadcaster == nil {
		writeError(w, http.StatusServiceUnavailable, "live feed disabled")
		return
	}
	// Platform operators and single-tenant mode see every subscription; a
	// tenant admin sees only its own tenant's.
	scope := ""
	if p := tenancy.PrincipalFrom(r.Context()); p != nil && p.Role != tenancy.RolePlatform {
		scope = p.TenantID
	}
	writeJSON(w, http.StatusOK, h.Broadcaster.SnapshotTenant(scope))
}

// heartbeatFrame is the SSE keepalive comment, kept as a package-level byte
// slice so emitting it never allocates a fresh []byte per tick (PERF-11).
var heartbeatFrame = []byte(":heartbeat\n\n")

// appendLogFrame frames one annotated row as an `event: log` SSE frame into the
// reused buffer, encoding the JSON straight into frame via the reused encoder
// (PERF-11). enc.Encode appends "<json>\n"; the trailing WriteString completes
// the "\n\n" frame terminator. On a JSON error frame is left partially written
// but is never flushed by the caller, so the stream stays well-formed.
func appendLogFrame(frame *bytes.Buffer, enc *json.Encoder, row LogWithCost) error {
	frame.Reset()
	frame.WriteString("event: log\ndata: ")
	if err := enc.Encode(row); err != nil {
		return err
	}
	frame.WriteString("\n")
	return nil
}

func (h *LogHandlers) StreamLogs(w http.ResponseWriter, r *http.Request) {
	if h.Broadcaster == nil {
		http.Error(w, "live feed disabled", http.StatusServiceUnavailable)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	heartbeat := h.StreamHeartbeat
	if heartbeat <= 0 {
		heartbeat = 15 * time.Second
	}

	// SSE feeds are long-lived, so the server's global WriteTimeout would
	// otherwise sever them after WriteTimeout elapses (F-SV-004). Reset the
	// per-connection write deadline before every write to a window larger
	// than the heartbeat interval: a healthy stream keeps writing (at least a
	// heartbeat every `heartbeat`) and so stays open indefinitely, while a
	// genuinely stuck write (client stopped reading) still fails after the
	// window. SetWriteDeadline reaches the net.Conn through the middleware
	// wrappers' Unwrap methods; if the chain doesn't support it the call is a
	// harmless no-op and behavior reverts to the global timeout.
	rc := http.NewResponseController(w)
	writeWindow := heartbeat + 30*time.Second
	bumpDeadline := func() { _ = rc.SetWriteDeadline(time.Now().Add(writeWindow)) }
	bumpDeadline()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	// Subscribe scoped to the caller's tenant so another tenant's volume can't
	// fill this subscriber's buffer and starve it of its own rows (F-LH-003).
	// Empty in single-tenant mode = receive everything. The per-row check in
	// the loop below stays as defense-in-depth.
	sub, cancel := h.Broadcaster.SubscribeTenant(0, callerTenantID(r))
	defer cancel()

	ticker := time.NewTicker(heartbeat)
	defer ticker.Stop()

	// lastDropped tracks the drop count we most recently surfaced
	// to the client. A slow subscriber that can't keep up will
	// see its dropped counter advance; the handler emits an
	// `event: dropped` frame at the top of every loop iteration
	// whenever the counter has moved, so the client learns about
	// backpressure regardless of whether it's a data tick, a
	// heartbeat, or just a context cancellation.
	var lastDropped uint64

	// Per-connection scratch reused for every frame so a busy stream doesn't
	// allocate a fresh JSON buffer and reflect-format an SSE envelope per row
	// (PERF-11). enc writes straight into frame and appends its own trailing
	// newline, which becomes the first of the SSE frame's "\n\n" terminator.
	var frame bytes.Buffer
	enc := json.NewEncoder(&frame)

	ctx := r.Context()
	for {
		if current := sub.Dropped(); current > lastDropped {
			newly := current - lastDropped
			frame.Reset()
			frame.WriteString("event: dropped\ndata: {\"count\":")
			frame.WriteString(strconv.FormatUint(current, 10))
			frame.WriteString(`,"new":`)
			frame.WriteString(strconv.FormatUint(newly, 10))
			frame.WriteString("}\n\n")
			// Bump the write deadline only just before the write (F-SV-004), not
			// once per loop iteration — a syscall on every heartbeat/idle wakeup
			// was wasted (PERF-11). The heartbeat path refreshes it at least
			// every `heartbeat`, so any write lands inside a valid window.
			bumpDeadline()
			if _, err := w.Write(frame.Bytes()); err != nil {
				return
			}
			lastDropped = current
			flusher.Flush()
		}

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			bumpDeadline()
			if _, err := w.Write(heartbeatFrame); err != nil {
				return
			}
			flusher.Flush()
		case entry, ok := <-sub.C():
			if !ok {
				return
			}
			row := annotate(*entry, h.Prices)
			if tenantID := callerTenantID(r); tenantID != "" && row.TenantID != tenantID {
				continue
			}
			if err := appendLogFrame(&frame, enc, row); err != nil {
				// Malformed rows are skipped rather than dropping the whole
				// stream. Extremely unlikely — InteractionLog is always
				// JSON-safe. frame is discarded (never written to w).
				continue
			}
			bumpDeadline()
			if _, err := w.Write(frame.Bytes()); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

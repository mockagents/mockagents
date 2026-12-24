package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mockagents/mockagents/internal/storage"
	"github.com/mockagents/mockagents/internal/tenancy"
)

func logMux(h *LogHandlers) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/logs", h.ListLogs)
	mux.HandleFunc("GET /api/v1/logs/{id}", h.GetLog)
	mux.HandleFunc("DELETE /api/v1/logs", h.DeleteLogs)
	mux.HandleFunc("GET /api/v1/logs/stream/metrics", h.StreamMetrics)
	mux.HandleFunc("GET /api/v1/logs/stream", h.StreamLogs)
	return mux
}

// GET /api/v1/logs/{id} returns captured prompt and response bodies, so a
// tenant must not be able to walk the integer ids of another tenant's rows.
func TestGetLog_TenantIsolation(t *testing.T) {
	store := newWorkerStore(t)
	for _, tenant := range []string{"ten_a", "ten_b", ""} {
		e := makeEntry(0)
		e.TenantID, e.RequestBody = tenant, "secret-of-"+tenant
		require.NoError(t, store.Log(t.Context(), e))
	}
	rows, err := store.Query(t.Context(), storage.InteractionFilter{Limit: 10})
	require.NoError(t, err)
	ids := map[string]int64{}
	for _, r := range rows {
		ids[r.TenantID] = r.ID
	}
	mux := logMux(&LogHandlers{Store: store})
	asA := servePrincipal(&tenancy.Principal{TenantID: "ten_a", KeyID: "k", Role: tenancy.RoleAdmin}, mux)

	own := serveJSON(asA, "GET", fmt.Sprintf("/api/v1/logs/%d", ids["ten_a"]), "")
	require.Equal(t, http.StatusOK, own.Code)
	var row storage.InteractionLog
	require.NoError(t, json.Unmarshal(own.Body.Bytes(), &row))
	assert.Equal(t, "secret-of-ten_a", row.RequestBody)

	// Another tenant's row, an unowned row and a nonexistent row must be
	// indistinguishable apart from the id the caller already supplied.
	for _, id := range []int64{ids["ten_b"], ids[""], 999999} {
		rec := serveJSON(asA, "GET", fmt.Sprintf("/api/v1/logs/%d", id), "")
		assert.Equal(t, http.StatusNotFound, rec.Code)
		assert.Contains(t, rec.Body.String(), fmt.Sprintf("log %d not found", id))
		assert.NotContains(t, rec.Body.String(), "secret-of-")
	}

	// Single-tenant mode has no principal and sees every row.
	for _, id := range ids {
		assert.Equal(t, http.StatusOK, serveJSON(mux, "GET", fmt.Sprintf("/api/v1/logs/%d", id), "").Code)
	}
}

func TestLogHandlers_InputAndStoreFailures(t *testing.T) {
	disabled := logMux(&LogHandlers{})
	for _, tc := range [][2]string{
		{"GET", "/api/v1/logs"}, {"GET", "/api/v1/logs/1"}, {"DELETE", "/api/v1/logs"},
		{"GET", "/api/v1/logs/stream"}, {"GET", "/api/v1/logs/stream/metrics"},
	} {
		assert.Equal(t, http.StatusServiceUnavailable, serveJSON(disabled, tc[0], tc[1], "").Code, "%v", tc)
	}

	store := newWorkerStore(t)
	mux := logMux(&LogHandlers{Store: store})
	assert.Equal(t, 400, serveJSON(mux, "GET", "/api/v1/logs/abc", "").Code)
	assert.Equal(t, 400, serveJSON(mux, "GET", "/api/v1/logs?offset=-1", "").Code)
	assert.JSONEq(t, `[]`, serveJSON(mux, "GET", "/api/v1/logs", "").Body.String(), "empty must be [] and not null")

	require.NoError(t, store.Close())
	for _, tc := range [][2]string{{"GET", "/api/v1/logs"}, {"GET", "/api/v1/logs/1"}, {"DELETE", "/api/v1/logs"}} {
		rec := serveJSON(mux, tc[0], tc[1], "")
		assert.Equal(t, 500, rec.Code, "%v", tc)
		assert.NotContains(t, rec.Body.String(), "database", "%v", tc)
	}
}

func TestListLogs_OffsetPages(t *testing.T) {
	store := newWorkerStore(t)
	for i := range 3 {
		e := makeEntry(i)
		e.SessionID = fmt.Sprintf("s%d", i)
		require.NoError(t, store.Log(t.Context(), e))
	}
	mux := logMux(&LogHandlers{Store: store})
	seen := map[string]bool{}
	for off := range 3 {
		var rows []LogWithCost
		rec := serveJSON(mux, "GET", fmt.Sprintf("/api/v1/logs?limit=1&offset=%d", off), "")
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &rows))
		require.Len(t, rows, 1)
		seen[rows[0].SessionID] = true
	}
	assert.Len(t, seen, 3, "each page must hold a different row")
}

// A tenant admin sees only its own live-feed subscribers; the platform
// operator sees all of them.
func TestStreamMetrics_TenantScope(t *testing.T) {
	b := &LogBroadcaster{}
	_, cancelA := b.SubscribeTenant(1, "ten_a")
	defer cancelA()
	_, cancelB := b.SubscribeTenant(1, "ten_b")
	defer cancelB()
	mux := logMux(&LogHandlers{Broadcaster: b})
	count := func(p *tenancy.Principal) int {
		var snap BroadcasterSnapshot
		h := http.Handler(mux)
		if p != nil {
			h = servePrincipal(p, mux)
		}
		rec := serveJSON(h, "GET", "/api/v1/logs/stream/metrics", "")
		require.Equal(t, 200, rec.Code)
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &snap))
		return len(snap.Subscribers)
	}
	assert.Equal(t, 1, count(&tenancy.Principal{TenantID: "ten_a", Role: tenancy.RoleAdmin}))
	assert.Equal(t, 0, count(&tenancy.Principal{TenantID: "ten_c", Role: tenancy.RoleAdmin}))
	assert.Equal(t, 2, count(&tenancy.Principal{TenantID: "ten_ops", Role: tenancy.RolePlatform}))
	assert.Equal(t, 2, count(nil))
}

// A row whose write failed must be counted as failed and never fanned out to
// live subscribers, who treat a frame as proof the row is durable.
func TestLogWorker_FailedWriteIsNotPublished(t *testing.T) {
	store := newWorkerStore(t)
	require.NoError(t, store.Close())
	b := &LogBroadcaster{}
	sub, cancel := b.Subscribe(4)
	defer cancel()
	w := NewLogWorker(store, testLogger(), LogWorkerConfig{Workers: 1, QueueSize: 4, Broadcaster: b})
	w.Submit(makeEntry(0))
	w.Shutdown(5 * time.Second)
	m := w.Metrics()
	assert.Equal(t, uint64(1), m.Failed)
	assert.Zero(t, m.Written)
	select {
	case e := <-sub.C():
		t.Fatalf("unwritten row was published: %+v", e)
	default:
	}
}

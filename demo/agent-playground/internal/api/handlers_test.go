package api_test

import (
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/mockagents/mockagents/demo/agent-playground/internal/app"
)

const refundTicket = "Task: resolve billing ticket\nTicket: duplicate charge on ORD-1001, please refund"

// raw sends a body verbatim.
func (e *env) raw(method, path, body string, headers ...string) (int, http.Header, string) {
	e.t.Helper()
	req, err := http.NewRequest(method, e.srv.URL+path, strings.NewReader(body))
	require.NoError(e.t, err)
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(e.t, err)
	defer resp.Body.Close()
	out, err := io.ReadAll(resp.Body)
	require.NoError(e.t, err)
	return resp.StatusCode, resp.Header, string(out)
}

func errCode(body any) any { return obj(obj(body)["error"])["code"] }

// An invoke that needs a human answers 202 with the review to act on, and the
// run can then be cancelled exactly once.
func TestInvokeAwaitingApprovalThenCancel(t *testing.T) {
	e := newEnv(t, app.Options{})
	st, body := e.do("POST", "/api/agents/billing-specialist/invoke", map[string]any{"input": refundTicket, "tier": "llm", "options": map[string]any{"review_mode": "manual"}})
	require.Equal(t, 202, st)
	e.valid("InvokeResponse", body)
	require.Equal(t, "awaiting_approval", obj(body)["phase"])
	pending := obj(body)["pending_reviews"].([]any)
	require.Len(t, pending, 1)
	require.Equal(t, "tool_approval", obj(pending[0])["kind"])
	id := obj(body)["run_id"].(string)

	st, body = e.do("POST", "/api/runs/"+id+"/cancel", map[string]any{"why": "typo"})
	require.Equal(t, 400, st, "unknown fields are rejected")
	require.Equal(t, "invalid_request", errCode(body))
	st, body = e.do("POST", "/api/runs/"+id+"/cancel", map[string]any{"reason": "changed my mind"})
	require.Equal(t, 200, st)
	e.valid("Run", body)
	require.Equal(t, "failed", obj(body)["status"])
	require.Equal(t, "cancelled", errCode(body))
	require.Contains(t, obj(obj(body)["error"])["message"], "changed my mind")

	st, body = e.do("POST", "/api/runs/"+id+"/cancel", nil)
	require.Equal(t, 409, st)
	e.valid("Error", body)
	require.Equal(t, "already_finished", errCode(body))
	st, body = e.do("POST", "/api/runs/nope/cancel", nil)
	require.Equal(t, 404, st)
	require.Equal(t, "not_found", errCode(body))
	// The approval died with its run.
	st, body = e.do("POST", "/api/reviews/"+obj(pending[0])["id"].(string)+"/decision", map[string]any{"action": "approve"})
	require.Equal(t, 409, st)
	require.Contains(t, obj(obj(body)["error"])["message"], "expired")
}

func TestStreamingInvokeStopsAtTheApproval(t *testing.T) {
	e := newEnv(t, app.Options{})
	// Accept alone selects streaming.
	st, h, out := e.raw("POST", "/api/agents/billing-specialist/invoke", `{"input":"`+strings.ReplaceAll(refundTicket, "\n", " ")+`","options":{"review_mode":"manual"}}`, "Accept", "text/event-stream")
	require.Equal(t, 200, st)
	require.Contains(t, h.Get("Content-Type"), "text/event-stream")
	events := readEvents(t, strings.NewReader(out))
	require.Contains(t, events, "approval_requested")
	require.Equal(t, "done", events[len(events)-1])
	last := out[strings.LastIndex(out, "data: ")+len("data: "):]
	var done any
	require.NoError(t, json.Unmarshal([]byte(last), &done))
	e.valid("InvokeResponse", done)
	require.Equal(t, "awaiting_approval", obj(done)["phase"])
	require.Len(t, obj(done)["pending_reviews"], 1)

	st, _, out = e.raw("POST", "/api/agents/assistant/invoke", `{"input":"x","stream":true,"options":{"review_mode":"maybe"}}`)
	require.Equal(t, 400, st, "a rejected launch is a plain error, not a stream")
	require.Contains(t, out, `"invalid_input"`)
}

// A client that disconnects mid-stream does not take the run down with it.
func TestStreamingClientDisconnect(t *testing.T) {
	e := newEnv(t, app.Options{})
	resp, err := http.Post(e.srv.URL+"/api/agents/drill-flaky/invoke?stream=true", "application/json", strings.NewReader(`{"input":"status"}`))
	require.NoError(t, err)
	sc := bufio.NewScanner(resp.Body)
	var first struct {
		RunID string `json:"run_id"`
	}
	for sc.Scan() {
		if data, ok := strings.CutPrefix(sc.Text(), "data: "); ok {
			require.NoError(t, json.Unmarshal([]byte(data), &first))
			break
		}
	}
	resp.Body.Close()
	require.NotEmpty(t, first.RunID)
	waitFor(t, func() bool {
		_, b := e.do("GET", "/api/runs/"+first.RunID, nil)
		return obj(b)["status"] == "completed"
	})
}

func TestRequestErrors(t *testing.T) {
	e := newEnv(t, app.Options{})
	for _, tc := range []struct {
		method, path, body string
		status             int
		code, message      string
	}{
		{"GET", "/api/workflows/nope", "", 404, "not_found", "nope"},
		{"GET", "/api/agents/nope", "", 404, "not_found", "nope"},
		{"GET", "/api/runs/nope/trace", "", 404, "not_found", ""},
		{"GET", "/api/runs/nope/events", "", 404, "not_found", ""},
		{"GET", "/api/reviews/nope", "", 404, "not_found", ""},
		{"POST", "/api/agents/nope/invoke", `{"input":"x"}`, 404, "not_found", "nope"},
		{"POST", "/api/tools/nope/execute", `{}`, 404, "not_found", "nope"},
		{"POST", "/api/workflows/nope/runs", `{}`, 404, "not_found", "nope"},
		{"PATCH", "/api/agents/nope", `{"tier":"llm"}`, 404, "not_found", "nope"},
		{"POST", "/api/reviews/nope/decision", `{"action":"approve"}`, 404, "not_found", ""},

		{"GET", "/api/runs?status=stuck", "", 400, "invalid_request", "status must be"},
		{"GET", "/api/runs?limit=0", "", 400, "invalid_request", "limit must be"},
		{"GET", "/api/runs?limit=501", "", 400, "invalid_request", "limit must be"},
		{"GET", "/api/runs?limit=many", "", 400, "invalid_request", "limit must be"},
		{"GET", "/api/reviews?blocking=maybe", "", 400, "invalid_request", "blocking must be"},
		{"POST", "/api/workflows/research-brief/runs?wait=-1", `{"input":{"topic":"t"}}`, 400, "invalid_request", "wait must be"},
		{"POST", "/api/workflows/research-brief/runs?wait=soon", `{"input":{"topic":"t"}}`, 400, "invalid_request", "wait must be"},

		{"POST", "/api/agents/planner/invoke", "", 400, "invalid_request", "body is required"},
		{"POST", "/api/agents/planner/invoke", `{"input":`, 400, "invalid_request", "invalid JSON"},
		{"POST", "/api/agents/planner/invoke", `{"input":"a"} {"input":"b"}`, 400, "invalid_request", "single JSON object"},
		{"POST", "/api/agents/planner/invoke", `{"input":"` + strings.Repeat("x", 1<<20) + `"}`, 400, "invalid_request", "exceeds 1048576 bytes"},
		{"POST", "/api/agents/planner/invoke", `{"input":"x","tier":"xl"}`, 400, "invalid_input", ""},
		{"PATCH", "/api/config", `{"x":"` + strings.Repeat("x", 1<<20) + `"}`, 400, "invalid_request", "exceeds 1048576 bytes"},
		{"PATCH", "/api/config", " ", 400, "invalid_request", "body is required"},
		{"PATCH", "/api/config", `{"defaults":{"typo":1}}`, 400, "invalid_config", "does not fit the schema"},
		{"PATCH", "/api/agents/planner", `[]`, 400, "invalid_request", "must be a JSON object"},
		{"PATCH", "/api/agents/planner", `{"max_tokens":"many"}`, 400, "invalid_config", "does not fit the schema"},

		{"POST", "/api/tools/calculator/execute", "", 400, "invalid_request", "body is required"},
		{"POST", "/api/tools/calculator/execute", `{"arguments":{"expression":5}}`, 400, "invalid_arguments", "must be of type string"},
		{"POST", "/api/tools/calculator/execute", `{"arguments":{"expression":"1/0"}}`, 422, "tool_error", "division by zero"},

		{"POST", "/api/reviews/nope/decision", "", 400, "invalid_request", "body is required"},
		{"POST", "/api/reviews/nope/decision", `{"action":" Revise "}`, 400, "invalid_request", "needs a comment"},
		{"POST", "/api/reviews/nope/decision", `{"action":"approve","comment":"` + strings.Repeat("x", 2001) + `"}`, 400, "invalid_request", "too long"},
		{"POST", "/api/reviews/nope/decision", `{"action":"approve","reviewer":"` + strings.Repeat("x", 81) + `"}`, 400, "invalid_request", "too long"},
	} {
		st, _, out := e.raw(tc.method, tc.path, tc.body)
		name := tc.method + " " + tc.path + " " + truncate(tc.body, 60)
		var body any
		require.NoError(t, json.Unmarshal([]byte(out), &body), name)
		require.Equal(t, tc.status, st, "%s: %s", name, out)
		require.Equal(t, tc.code, errCode(body), name)
		require.Contains(t, obj(obj(body)["error"])["message"], tc.message, name)
		e.valid("Error", body)
	}
	_, body := e.do("GET", "/api/runs", nil)
	require.Empty(t, obj(body)["runs"], "no rejected request may create a run")
	_, body = e.do("GET", "/api/config", nil)
	require.EqualValues(t, 1, obj(body)["version"], "no rejected patch may change the config")
}

// ?wait= is capped by MaxWait: the caller gets the running snapshot back.
func TestWaitIsCapped(t *testing.T) {
	e := newEnv(t, app.Options{})
	e.app.Server.MaxWait = 50 * time.Millisecond
	st, body := e.do("POST", "/api/workflows/support-triage/runs?wait=20", map[string]any{"input": map[string]any{"ticket": "refund ORD-1001"}, "options": map[string]any{"review_mode": "manual"}})
	require.Equal(t, 201, st)
	e.valid("Run", body)
	_, body = e.do("GET", "/api/runs?status=in_progress&workflow=support-triage&limit=1", nil)
	require.Len(t, obj(body)["runs"], 1, "it is blocked on a human")

	// The mock takes 2.5 s and each attempt 800 ms, so this cannot finish
	// within the cap.
	st, body = e.do("POST", "/api/agents/drill-slow/invoke", map[string]any{"input": "x"})
	require.Equal(t, 202, st)
	require.Equal(t, "in_progress", obj(body)["status"])
}

// The mock's management API is proxied verbatim, including fixture authoring.
func TestMockProxyAuthoring(t *testing.T) {
	e := newEnv(t, app.Options{})
	st, body := e.do("GET", "/api/mock/agents/pg-backup", nil)
	require.Equal(t, 200, st)
	require.Contains(t, toJSON(body), "slm-backup")
	for _, h := range [][]string{{"Accept", "application/yaml"}, nil} {
		path := "/api/mock/agents/pg-backup"
		if h == nil {
			path += "?format=yaml"
		}
		st, hdr, out := e.raw("GET", path, "", h...)
		require.Equal(t, 200, st)
		require.Contains(t, hdr.Get("Content-Type"), "yaml")
		require.Equal(t, "mockagents", hdr.Get("X-Proxied-From"))
		require.Contains(t, out, "kind: Agent")
	}

	rawFixture, err := os.ReadFile("../../mockagents/backup.yaml")
	require.NoError(t, err)
	// A Windows checkout may have CRLF line endings.
	fixture := strings.ReplaceAll(string(rawFixture), "\r\n", "\n")
	st, _, out := e.raw("POST", "/api/mock/validate", fixture) // no Content-Type: YAML is assumed
	require.Equal(t, 200, st, out)
	require.Contains(t, out, `"ok":true`)

	edited := strings.Replace(fixture, "backup tier. It is labelled", "EDITED tier. It is labelled", 1)
	require.NotEqual(t, fixture, edited)
	st, _, out = e.raw("PUT", "/api/mock/agents/pg-backup", edited, "Content-Type", "text/plain")
	require.Equal(t, 200, st, out)
	st, body = e.do("POST", "/api/agents/backup/invoke", map[string]any{"input": "status?"})
	require.Equal(t, 200, st)
	require.Contains(t, obj(obj(body)["result"])["output"], "EDITED tier", "the agent is served by the edited fixture")

	st, _ = e.do("GET", "/api/mock/agents/nope", nil)
	require.Equal(t, 404, st, "the mock's own status passes through")
	st, body = e.do("GET", "/api/mock/pipelines", nil)
	require.Equal(t, 200, st)
	require.Contains(t, toJSON(body), "pg-native-brief")
	st, _ = e.do("POST", "/api/mock/agents/pg-drill-flaky/reload", nil)
	require.Equal(t, 200, st)
	st, _, out = e.raw("PUT", "/api/mock/agents/pg-backup", strings.Repeat("x", 1<<20+1))
	require.Equal(t, 400, st, out)
}

func TestMockUnreachable(t *testing.T) {
	e := newEnv(t, app.Options{MockURL: "http://127.0.0.1:1"})
	st, body := e.do("GET", "/healthz", nil)
	require.Equal(t, 200, st, "liveness does not depend on the mock")
	require.NotNil(t, body)
	st, body = e.do("GET", "/readyz", nil)
	require.Equal(t, 503, st)
	require.Equal(t, "not_ready", obj(body)["status"])
	for _, p := range []string{"/api/mock/status", "/api/mock/logs", "/api/mock/costs"} {
		st, body = e.do("GET", p, nil)
		require.Equal(t, 502, st, p)
		e.valid("Error", body)
		require.Equal(t, "mock_unreachable", errCode(body))
		require.Equal(t, "http://127.0.0.1:1", obj(obj(obj(body)["error"])["details"])["mock_url"])
	}
}

// A half-broken mock: healthy, but its catalog fails, and it omits the
// Content-Type.
func TestMockPartialFailure(t *testing.T) {
	logQuery := make(chan string, 1)
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/health":
			_, _ = io.WriteString(w, `{"status":"ok"}`)
		case "/api/v1/logs":
			logQuery <- r.URL.RawQuery
			w.Header()["Content-Type"] = nil // suppress sniffing
			_, _ = io.WriteString(w, `[]`)
		default:
			w.WriteHeader(500)
		}
	}))
	defer mock.Close()
	e := newEnv(t, app.Options{MockURL: mock.URL})
	st, body := e.do("GET", "/api/mock/status", nil)
	require.Equal(t, 502, st)
	require.Equal(t, "mock_unreachable", errCode(body))

	st, h, out := e.raw("GET", "/api/mock/logs?agent=pg-backup&secret=1", "")
	require.Equal(t, 200, st)
	require.Equal(t, "[]", out)
	require.Equal(t, "application/json; charset=utf-8", h.Get("Content-Type"))
	require.Equal(t, "agent=pg-backup&limit=50", <-logQuery, "known filters only, with a default limit")
}

func TestHandlerPanicBecomesA500(t *testing.T) {
	e := newEnv(t, app.Options{MockURL: "http://127.0.0.1:1"})
	e.app.Server.Engine = nil // any handler bug
	st, body := e.do("GET", "/api/workflows", nil)
	require.Equal(t, 500, st)
	e.valid("Error", body)
	require.Equal(t, "internal", errCode(body))
	st, _ = e.do("GET", "/healthz", nil)
	require.Equal(t, 200, st, "the server survives")
}

func toJSON(v any) string {
	raw, _ := json.Marshal(v)
	return string(raw)
}

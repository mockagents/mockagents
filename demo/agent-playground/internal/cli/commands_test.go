package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// stub is a fake playground API: canned bodies by "METHOD /path", recording
// every request. Unknown routes answer 404 in the API's error envelope.
type stub struct {
	*httptest.Server
	mu   sync.Mutex
	reqs []string // "METHOD /path?query body"
	auth []string
}

func newStub(t *testing.T, routes map[string]string) *stub {
	t.Helper()
	s := &stub{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		s.reqs = append(s.reqs, strings.TrimSpace(r.Method+" "+r.URL.RequestURI()+" "+string(raw)))
		s.auth = append(s.auth, r.Header.Get("Authorization"))
		s.mu.Unlock()
		body, ok := routes[r.Method+" "+r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			body = `{"error":{"code":"not_found","message":"no such thing"}}`
		} else if strings.HasPrefix(body, "event:") {
			w.Header().Set("Content-Type", "text/event-stream")
		} else if strings.Contains(body, `"error":{"code":"invalid`) {
			w.WriteHeader(http.StatusBadRequest)
		}
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *stub) requests() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.reqs...)
}

// cli runs Main and returns its exit code and output.
func cli(args ...string) (int, string, string) {
	var out, errOut bytes.Buffer
	code := Main(args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func contains(t *testing.T, got string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(got, w) {
			t.Errorf("output lacks %q:\n%s", w, got)
		}
	}
}

const (
	runJSON = `{"id":"run_1","workflow":"support-triage","status":"failed","phase":"done","duration_ms":42,
 "error":{"code":"agent_failed","message":"model down"},
 "steps":[{"name":"classify","status":"completed","tier":"slm","model":"gemini/small","duration_ms":7,"retries":2,"fallback":true,"escalated":true,"notes":["unsure"]},
          {"name":"resolve","status":"failed","error":"boom"},{"name":"skip me","status":"skipped"}],
 "stats":{"llm_calls":3,"slm_calls":1,"llm_tier_calls":2,"retries":2,"cost_usd":0.5},"output":{"reply":"sorry"}}`
	waitingJSON = `{"id":"run_2","workflow":"w","status":"in_progress","phase":"awaiting_review","steps":[]}`
	doneJSON    = `{"id":"run_2","workflow":"w","status":"completed","phase":"done"}`
)

func TestMainUsageAndExitCodes(t *testing.T) {
	for _, args := range [][]string{nil, {"help"}, {"-h"}, {"--help"}} {
		if code, out, _ := cli(args...); code != 0 || !strings.Contains(out, "playground serve") {
			t.Errorf("%v: exit %d, output %q", args, code, out)
		}
	}
	if code, out, _ := cli("version"); code != 0 || out != "playground 1.0.0\n" {
		t.Errorf("version: %d %q", code, out)
	}
	// Misuse exits 2 with the usage text, before any request is sent.
	s := newStub(t, nil)
	t.Setenv("PLAYGROUND_URL", s.URL)
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"frobnicate"}, `unknown command "frobnicate"`},
		{[]string{"runs", "--bogus"}, "flag provided but not defined: -bogus"},
		{[]string{"runs", "--limit"}, "flag needs an argument"},
		{[]string{"run"}, "run requires a workflow name"},
		{[]string{"run", "w", "--input", "[1]"}, "--input must be a JSON object"},
		{[]string{"show"}, "show requires a run id"},
		{[]string{"trace"}, "trace requires a run id"},
		{[]string{"cancel"}, "cancel requires a run id"},
		{[]string{"approve"}, "approve requires a review id"},
		{[]string{"configure", "planner"}, "configure requires an agent and key=value pairs"},
		{[]string{"configure", "planner", "tier"}, `expected key=value, got "tier"`},
		{[]string{"invoke", "planner"}, "invoke requires an agent and a message"},
		{[]string{"config", "frob"}, "config subcommands"},
		{[]string{"config", "set", "=x"}, `expected key=value, got "=x"`},
		{[]string{"mock", "frob"}, "mock subcommands"},
		{[]string{"mock", "pipeline", "p"}, "mock pipeline NAME INPUT"},
		{[]string{"serve", "--log-level", "loud"}, "invalid --log-level"},
		{[]string{"serve", "--bogus"}, "not defined"},
		{[]string{"verify", "--bogus"}, "not defined"},
	} {
		code, _, stderr := cli(tc.args...)
		if code != 2 || !strings.Contains(stderr, "error: ") || !strings.Contains(stderr, tc.want) || !strings.Contains(stderr, "Global flags:") {
			t.Errorf("%v: exit %d stderr %.120q, want 2 with %q", tc.args, code, stderr, tc.want)
		}
	}
	if got := s.requests(); len(got) != 0 {
		t.Errorf("misuse must not reach the server: %v", got)
	}
}

func TestEveryCommandReportsServerErrors(t *testing.T) {
	s := newStub(t, nil)
	for _, args := range []string{
		"workflows", "run w", "run w --example e", "runs", "show r", "trace r", "cancel r", "reviews", "approve r", "agents",
		"configure a k=v", "invoke a hi", "invoke a hi --stream", "config", "config set a=1", "config reset",
		"mock", "mock logs", "mock costs", "mock pipeline p hi",
	} {
		code, out, stderr := cli(append(strings.Fields(args), "--server", s.URL)...)
		if code != 1 || !strings.Contains(stderr, "HTTP 404") || !strings.Contains(stderr, "no such thing") || strings.Contains(stderr, "Global flags") || out != "" {
			t.Errorf("%s: exit %d stdout %q stderr %q", args, code, out, stderr)
		}
	}
	s.Close()
	if code, _, stderr := cli("runs", "--server", s.URL); code != 1 || !strings.HasPrefix(stderr, "error: ") {
		t.Errorf("unreachable server: exit %d %q", code, stderr)
	}
	if code, _, _ := cli("invoke", "a", "hi", "--stream", "--server", s.URL); code != 1 {
		t.Errorf("unreachable server, streaming: exit %d", code)
	}
}

func TestEnvironmentDefaultsAndFlagOverride(t *testing.T) {
	s := newStub(t, map[string]string{"GET /api/config": `{"version":1}`, "POST /api/reviews/rev_1/decision": `{"id":"rev_1","status":"approved","run_id":"r"}`,
		"POST /api/agents/a/invoke": "event: done\ndata: {}\n\n"})
	t.Setenv("PLAYGROUND_URL", s.URL+"/")
	t.Setenv("PLAYGROUND_TOKEN", "from-env")
	t.Setenv("USER", "")
	t.Setenv("USERNAME", "win-user")
	for _, args := range [][]string{{"config"}, {"config", "show", "--token", "from-flag"}, {"approve", "rev_1"}, {"invoke", "a", "hi", "--stream"}} {
		if code, _, stderr := cli(args...); code != 0 {
			t.Fatalf("%v: %s", args, stderr)
		}
	}
	if want := []string{"Bearer from-env", "Bearer from-flag", "Bearer from-env", "Bearer from-env"}; !reflect.DeepEqual(s.auth, want) {
		t.Errorf("Authorization headers %q, want %q", s.auth, want)
	}
	if got := s.requests()[2]; !strings.Contains(got, `"reviewer":"win-user"`) {
		t.Errorf("the reviewer defaults to the OS user: %s", got)
	}
}

// Each command sends the documented request and renders the answer.
func TestCommandRequestsAndOutput(t *testing.T) {
	routes := map[string]string{
		"GET /api/workflows":             `{"workflows":[{"name":"w","summary":"does w","patterns":["p1","p2"],"examples":[{"name":"ex","description":"an example","input":{"n":1}}]}]}`,
		"GET /api/workflows/w":           `{"examples":[{"name":"other","input":{"n":0}},{"name":"ex","input":{"n":1}}]}`,
		"POST /api/workflows/w/runs":     runJSON,
		"GET /api/runs":                  `{"runs":[` + runJSON + `,` + doneJSON + `],"counts":{"in_progress":1,"completed":2,"failed":3}}`,
		"GET /api/runs/run_1":            runJSON,
		"GET /api/runs/run_1/trace":      `{"spans":[{"id":"s1","name":"root","status":"running","start":"2026-01-01T00:00:00Z"}]}`,
		"POST /api/runs/run_1/cancel":    `{"id":"run_1","status":"failed","error":{"code":"cancelled"}}`,
		"GET /api/reviews":               `{"reviews":[{"id":"rev_1","kind":"output_gate","status":"pending","run_id":"run_2","title":"Reply","content":"line1\nline2","allowed_actions":["approve","reject"]}]}`,
		"POST /api/reviews/r/decision":   `{"id":"r","status":"rejected","run_id":"run_2"}`,
		"GET /api/agents":                `{"agents":[{"name":"planner","role":"plan","tier":"auto","tools":["a","b"],"effective_route":{"tier":"llm","model":{"provider":"anthropic","model":"big"}}}]}`,
		"PATCH /api/agents/planner":      `{"name":"planner"}`,
		"POST /api/agents/a/invoke":      `{"run_id":"run_9","result":{"output":"hello","tier":"slm","model":{"provider":"openai","model":"small"},"attempts":2,"retries":1,"fallback_used":false,"cost_usd":0.25}}`,
		"POST /api/agents/bare/invoke":   `{"run_id":"run_9","status":"failed"}`,
		"POST /api/agents/plain/invoke":  `{"run_id":"run_9","result":{"output":"x","model":"just-a-name"}}`,
		"PATCH /api/config":              `{"version":7}`,
		"POST /api/config/reset":         `{"version":8}`,
		"GET /api/mock/status":           `{"mode":"embedded"}`,
		"GET /api/mock/logs":             `[]`,
		"GET /api/mock/costs":            `{"total":0}`,
		"POST /api/mock/pipelines/p/run": `{"nodes":[]}`,
	}
	for _, tc := range []struct {
		args []string
		req  string
		out  []string
	}{
		{[]string{"workflows"}, "GET /api/workflows", []string{"w\n  does w\n  patterns: p1, p2\n", "--example ex", `an example  {"n":1}`}},
		{[]string{"workflows", "--json"}, "GET /api/workflows", []string{`"summary": "does w"`}},
		{[]string{"run", "w", "--input", `{"a":2}`, "--review-mode=auto", "--wait", "5"}, `POST /api/workflows/w/runs?wait=5 {"input":{"a":2},"options":{"review_mode":"auto"}}`,
			[]string{"status=failed", "llm_calls=3 (slm=1 llm=2)", "OK   classify", "[slm gemini/small] retries=2 fallback escalated", "- unsure", "FAIL resolve", "! boom", "SKIP skip me", "error: agent_failed: model down", `"reply": "sorry"`}},
		{[]string{"run", "--example", "ex", "w", "--wait=0", "--json"}, `POST /api/workflows/w/runs {"input":{"n":1}}`, []string{`"id": "run_1"`}},
		{[]string{"runs", "--status", "failed", "--workflow", "w", "--limit", "3"}, "GET /api/runs?limit=3&status=failed&workflow=w", []string{"run_1", "agent_failed", "run_2", "in_progress=1 completed=2 failed=3"}},
		{[]string{"runs", "--json"}, "GET /api/runs?limit=20", []string{`"counts"`}},
		{[]string{"show", "run_1"}, "GET /api/runs/run_1", []string{"run run_1  workflow=support-triage"}},
		{[]string{"show", "run_1", "--json"}, "GET /api/runs/run_1", []string{`"phase": "done"`}},
		{[]string{"trace", "run_1"}, "GET /api/runs/run_1/trace", []string{"~ root", "running"}},
		{[]string{"trace", "run_1", "--json"}, "GET /api/runs/run_1/trace", []string{`"spans"`}},
		{[]string{"cancel", "run_1", "--reason", "oops"}, `POST /api/runs/run_1/cancel {"reason":"oops"}`, []string{"run_1 is now failed (cancelled)"}},
		{[]string{"reviews"}, "GET /api/reviews?blocking=true&status=pending", []string{"rev_1  [output_gate/pending] run=run_2  Reply\n    line1 line2\n    actions: approve, reject"}},
		{[]string{"reviews", "--all", "--json"}, "GET /api/reviews", []string{`"id": "rev_1"`}},
		{[]string{"reject", "r", "--comment", "no", "--reviewer", "me"}, `POST /api/reviews/r/decision {"action":"reject","comment":"no","reviewer":"me"}`, []string{"r -> rejected (run run_2)"}},
		{[]string{"reject", "r", "--reviewer", "me", "--json"}, `POST /api/reviews/r/decision {"action":"reject","comment":"","reviewer":"me"}`, []string{`"status": "rejected"`}},
		{[]string{"agents"}, "GET /api/agents", []string{"planner", "anthropic/big", "a,b"}},
		{[]string{"agents", "--json"}, "GET /api/agents", []string{`"effective_route"`}},
		{[]string{"configure", "planner", "tier=llm", "retry.max_retries=5"}, `PATCH /api/agents/planner {"retry":{"max_retries":5},"tier":"llm"}`, []string{`"name": "planner"`}},
		{[]string{"invoke", "a", "two", "words", "--tier", "slm"}, `POST /api/agents/a/invoke {"input":"two words","tier":"slm"}`, []string{"hello\n", "[slm via openai/small | attempts=2 retries=1 fallback=false | $0.250000 | run run_9]"}},
		{[]string{"invoke", "a", "--", "--not-a-flag"}, `POST /api/agents/a/invoke {"input":"--not-a-flag"}`, []string{"hello"}},
		{[]string{"invoke", "a", "-", "--json"}, `POST /api/agents/a/invoke {"input":"-"}`, []string{`"run_id": "run_9"`}},
		{[]string{"invoke", "bare", "x"}, `POST /api/agents/bare/invoke {"input":"x"}`, []string{`"status": "failed"`}},
		{[]string{"invoke", "plain", "x"}, `POST /api/agents/plain/invoke {"input":"x"}`, []string{"via just-a-name", "$0.000000"}},
		{[]string{"config", "set", "router.escalation_threshold=0.7"}, `PATCH /api/config {"router":{"escalation_threshold":0.7}}`, []string{"config updated (version 7)"}},
		{[]string{"config", "reset"}, "POST /api/config/reset", []string{"config reset (version 8)"}},
		{[]string{"mock"}, "GET /api/mock/status", []string{`"mode": "embedded"`}},
		{[]string{"mock", "logs", "--limit", "4"}, "GET /api/mock/logs?limit=4", []string{"[]"}},
		{[]string{"mock", "costs"}, "GET /api/mock/costs", []string{`"total": 0`}},
		{[]string{"mock", "pipeline", "p", "in", "put"}, `POST /api/mock/pipelines/p/run {"input":"in put"}`, []string{`"nodes"`}},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			s := newStub(t, routes)
			t.Setenv("PLAYGROUND_URL", s.URL)
			code, out, stderr := cli(tc.args...)
			if code != 0 {
				t.Fatalf("exit %d: %s", code, stderr)
			}
			reqs := s.requests()
			if got := reqs[len(reqs)-1]; got != tc.req {
				t.Errorf("request\n got %s\nwant %s", got, tc.req)
			}
			contains(t, out, tc.out...)
			if strings.Contains(strings.Join(tc.args, " "), "--json") && !json.Valid([]byte(out)) {
				t.Errorf("--json output is not JSON: %s", out)
			}
		})
	}

	s := newStub(t, map[string]string{"GET /api/workflows/w": routes["GET /api/workflows/w"], "GET /api/reviews": `{"reviews":[]}`})
	if code, _, stderr := cli("run", "w", "--example", "nope", "--server", s.URL); code != 2 || !strings.Contains(stderr, `workflow w has no example "nope"`) {
		t.Errorf("unknown example: %d %s", code, stderr)
	}
	if _, out, _ := cli("reviews", "--server", s.URL); out != "no reviews\n" {
		t.Errorf("empty list: %q", out)
	}
}

func TestRunShowsPendingReviewsOrWatches(t *testing.T) {
	routes := map[string]string{"POST /api/workflows/w/runs": waitingJSON, "GET /api/runs/run_2": doneJSON,
		"GET /api/reviews": `{"reviews":[{"id":"rev_1","kind":"output_gate","title":"Reply","allowed_actions":["approve"]}]}`}
	s := newStub(t, routes)
	code, out, stderr := cli("run", "w", "--server", s.URL)
	if code != 0 {
		t.Fatal(stderr)
	}
	contains(t, out, ">> waiting for review rev_1 (output_gate): Reply", "allowed: approve", "playground approve rev_1")
	if got := s.requests()[1]; got != "GET /api/reviews?blocking=true&run_id=run_2&status=pending" {
		t.Errorf("only this run's blocking reviews: %s", got)
	}

	code, out, stderr = cli("run", "w", "--watch", "--server", s.URL)
	if code != 0 || !strings.Contains(out, "status=completed") || strings.Contains(out, ">> waiting") {
		t.Errorf("--watch: exit %d %s\n%s", code, stderr, out)
	}
	delete(routes, "GET /api/runs/run_2")
	if code, _, stderr = cli("run", "w", "--watch", "--server", s.URL); code != 1 || !strings.Contains(stderr, "HTTP 404") {
		t.Errorf("--watch on a vanished run: %d %s", code, stderr)
	}
}

func TestRejectedConfigurationPrintsFieldDetails(t *testing.T) {
	bad := `{"error":{"code":"invalid_config","message":"the change was rejected","details":[{"path":"agents[0].tier","message":"must be auto"}]}}`
	s := newStub(t, map[string]string{"PATCH /api/config": bad, "PATCH /api/agents/a": bad})
	for _, args := range [][]string{{"configure", "a", "tier=xl"}, {"config", "set", "a=1"}} {
		code, _, stderr := cli(append(args, "--server", s.URL)...)
		if code != 1 {
			t.Errorf("exit %d", code)
		}
		contains(t, stderr, "HTTP 400 invalid_config: the change was rejected", `"path": "agents[0].tier"`)
	}
}

func TestInvokeStreamRendersEveryEvent(t *testing.T) {
	s := newStub(t, map[string]string{"POST /api/agents/a/invoke": strings.Join([]string{
		"event: run\ndata: {}",
		`event: route` + "\n" + `data: {"agent":"a","model":"m","reason":"policy"}`,
		`event: delta` + "\n" + `data: {"text":"Hel"}`, `event: delta` + "\n" + `data: {"text":"lo"}`,
		`event: reset` + "\n" + `data: {"reason":"cut"}`,
		`event: retry` + "\n" + `data: {"attempt":1,"reason":"http_503","delay_ms":100}`,
		`event: fallback` + "\n" + `data: {"from":"m","to":"n"}`,
		`event: tool_call` + "\n" + `data: {"tool":"calc","arguments":"{}"}`,
		`event: done` + "\n" + `data: {"status":"completed","run_id":"run_1"}`,
		`event: delta` + "\n" + `data: {"text":"after the end"}`,
	}, "\n\n") + "\n\n"})
	code, out, stderr := cli("invoke", "a", "hi", "--stream", "--tier", "llm", "--server", s.URL)
	want := "[route: a -> m (policy)]\nHello\n[stream broken: cut; retrying without streaming]\n\n[retry after attempt 1: http_503, waiting 100ms]\n" +
		"\n[fallback m -> n]\n\n[tool calc({})]\n\n\n[done: status=completed run=run_1]\n"
	if code != 0 || out != want {
		t.Errorf("exit %d %s\n got %q\nwant %q", code, stderr, out, want)
	}
	if got := s.requests()[0]; got != `POST /api/agents/a/invoke {"input":"hi","stream":true,"tier":"llm"}` {
		t.Errorf("request %s", got)
	}
}

func TestPrintTraceRendersATree(t *testing.T) {
	at := func(ms int) time.Time { return time.Unix(100, 0).Add(time.Duration(ms) * time.Millisecond) }
	end := func(ms int) *time.Time { e := at(ms); return &e }
	var spans []Span
	raw := `[{"id":"1","name":"wf","kind":"workflow","status":"error","error":"hidden here"},
	 {"id":"3","parent_id":"1","name":"second","kind":"step","status":"error","error":"` + strings.Repeat("e", 170) + `"},
	 {"id":"2","parent_id":"1","name":"first","kind":"llm","status":"ok","attrs":{"model":"m","fallback":false,"attempts":2,"private":"x"},"events":[{"name":"retry scheduled","attrs":{"b":2,"a":1}}]},
	 {"id":"4","parent_id":"2","name":"leaf","kind":"attempt","status":"running","attrs":{"fallback":true}}]`
	if err := json.Unmarshal([]byte(raw), &spans); err != nil {
		t.Fatal(err)
	}
	spans[0].Start, spans[0].End = at(0), end(50)
	spans[1].Start, spans[1].End = at(20), end(45)
	spans[2].Start, spans[2].End = at(5), end(15)
	spans[3].Start = at(6)
	var b strings.Builder
	PrintTrace(&b, spans)
	got := regexp.MustCompile(` +`).ReplaceAllString(b.String(), " ")
	want := "x wf 50ms @0 \n + first 10ms @5 model=m attempts=2\n * retry scheduled a=1 b=2\n ~ leaf running @6 fallback=true\n x second 25ms @20 \n ! " + strings.Repeat("e", 160) + "...\n"
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	if !strings.Contains(b.String(), "\n    ~ leaf") {
		t.Errorf("a grandchild is indented two levels:\n%s", b.String())
	}
	b.Reset()
	PrintTrace(&b, nil)
	if b.Len() != 0 {
		t.Errorf("no spans, no output: %q", b.String())
	}
}

func TestParseInterspersed(t *testing.T) {
	fs := flag.NewFlagSet("x", flag.ContinueOnError)
	b, s := fs.Bool("b", false, ""), fs.String("s", "", "")
	pos, err := parseInterspersed(fs, []string{"one", "--b", "two", "-s", "-", "three", "--", "--s", "x"})
	if err != nil || !*b || *s != "-" || !reflect.DeepEqual(pos, []string{"one", "two", "three", "--s", "x"}) {
		t.Errorf("pos %q b %v s %q err %v", pos, *b, *s, err)
	}
}

func TestClientErrors(t *testing.T) {
	s := newStub(t, map[string]string{"GET /garbled": "<html>", "PUT /yaml": "", "GET /api/runs/run_2": waitingJSON})
	c := NewClient(s.URL, "")
	ctx := context.Background()
	var out any
	if err := c.Get(ctx, "/garbled", nil, &out); err == nil || !strings.Contains(err.Error(), "decode GET /garbled") {
		t.Errorf("garbled 200: %v", err)
	}
	if _, err := c.Do(ctx, "PUT", "/yaml", nil, []byte("kind: Agent"), &out); err != nil {
		t.Errorf("an empty 2xx body is fine: %v", err)
	}
	if got := s.requests()[1]; got != "PUT /yaml kind: Agent" {
		t.Errorf("[]byte bodies are sent verbatim: %s", got)
	}
	if _, err := c.Post(ctx, "/x", nil, func() {}, nil); err == nil {
		t.Error("an unencodable body must be an error")
	}
	if err := c.Get(ctx, "/%zz", nil, nil); err == nil {
		t.Error("an invalid URL must be an error")
	}
	if e := (&APIError{Status: 502, Body: "proxy says no"}).Error(); e != "HTTP 502: proxy says no" {
		t.Errorf("APIError without an envelope = %q", e)
	}

	run, err := c.WaitRun(ctx, "run_2", nil, 0)
	if err == nil || run.ID != "run_2" || !strings.Contains(err.Error(), "timed out waiting for run run_2 (status in_progress, phase awaiting_review)") {
		t.Errorf("WaitRun timeout: %+v %v", run, err)
	}
	cctx, cancel := context.WithCancel(ctx)
	if _, err := c.WaitRun(cctx, "run_2", func(*Run) bool { cancel(); return false }, time.Hour); !errors.Is(err, context.Canceled) {
		t.Errorf("WaitRun cancellation: %v", err)
	}
}

// syncBuffer is a log sink that is read while the server writes to it.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestServeStartupErrors(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.json")
	if code, _, stderr := cli("serve", "--config", missing); code != 1 || !strings.Contains(stderr, "read config") {
		t.Errorf("missing config: %d %s", code, stderr)
	}
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	if code, _, stderr := cli("serve", "--mock", "http://127.0.0.1:1", "--addr", busy.Addr().String()); code != 1 || !strings.Contains(stderr, "listen tcp") {
		t.Errorf("busy address: %d %s", code, stderr)
	}
}

// TestServeUntilSignal runs `playground serve` in this process and stops it
// the way an operator does. Windows cannot signal a process this way.
func TestServeUntilSignal(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no SIGTERM on Windows")
	}
	// Keep a handler of our own, so the signal can never kill the test binary.
	guard := make(chan os.Signal, 1)
	signal.Notify(guard, syscall.SIGTERM)
	defer signal.Stop(guard)

	t.Setenv("PLAYGROUND_REVIEW_MODE", "auto")
	var logs syncBuffer
	done := make(chan int, 1)
	go func() {
		done <- Main([]string{"serve", "--addr", "127.0.0.1:0", "--mock", "http://127.0.0.1:1", "--token", "s3cret"}, io.Discard, &logs)
	}()
	ui := regexp.MustCompile(`ui=http://(\S+)/ `)
	var base string
	var info struct {
		ReviewMode   string `json:"review_mode"`
		AuthRequired bool   `json:"auth_required"`
	}
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if m := ui.FindStringSubmatch(logs.String()); m != nil {
			base = "http://" + m[1]
			if NewClient(base, "").Get(context.Background(), "/api/info", nil, &info) == nil {
				break // serving, so the signal handler is installed
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("not serving:\n%s", logs.String())
		}
	}
	if info.ReviewMode != "auto" || !info.AuthRequired {
		t.Errorf("flags and environment not applied: %+v", info)
	}
	if code, _, stderr := cli("config", "reset", "--server", base); code != 1 || !strings.Contains(stderr, "HTTP 401 unauthorized") {
		t.Errorf("mutation without the token: %d %s", code, stderr)
	}
	if code, _, stderr := cli("config", "reset", "--server", base, "--token", "s3cret"); code != 0 {
		t.Errorf("mutation with the token: %s", stderr)
	}
	p, err := os.FindProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case code := <-done:
		if code != 0 {
			t.Errorf("exit %d:\n%s", code, logs.String())
		}
	case <-time.After(20 * time.Second):
		t.Fatal("serve ignored SIGTERM")
	}
}

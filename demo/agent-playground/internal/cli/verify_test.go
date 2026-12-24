package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestVerifyEndToEnd boots the whole playground with its embedded mockagents
// server, serves it on a real port, and runs the checklist through
// `playground verify --embedded`: every agent, tool, workflow, retry/fallback path,
// human-review path, configuration change and mock surface.
func TestVerifyEndToEnd(t *testing.T) {
	if testing.Short() {
		t.Skip("end-to-end verification skipped in -short mode")
	}
	var out, stderr bytes.Buffer
	code := Main([]string{"verify", "--embedded", "--json"}, &out, &stderr)
	// The JSON report sits between the per-check lines and the totals.
	start := strings.Index(out.String(), "\n{")
	if start < 0 {
		t.Fatalf("no JSON report (exit %d) %s\n%s", code, stderr.String(), out.String())
	}
	var rep Report
	if err := json.NewDecoder(strings.NewReader(out.String()[start:])).Decode(&rep); err != nil {
		t.Fatal(err)
	}
	for _, c := range rep.Checks {
		if !c.Passed {
			t.Errorf("[%s] %s: %s", c.Area, c.Name, c.Detail)
		}
	}
	t.Logf("%d checks passed, %d failed", rep.Passed, rep.Failed)
	if code != 0 || !rep.OK() {
		t.Fatalf("verification failed: exit %d %s", code, stderr.String())
	}
	if rep.Passed < 45 {
		t.Fatalf("only %d checks ran", rep.Passed)
	}
	if !strings.Contains(out.String(), "verifying an embedded playground at http://127.0.0.1:") ||
		strings.Count(out.String(), "[PASS] ") != rep.Passed || !strings.HasSuffix(out.String(), fmt.Sprintf("\n%d passed, 0 failed\n", rep.Passed)) {
		t.Errorf("text output does not match the report:\n%s", out.String())
	}
}

// fakePlayground answers every request. Bodies are looked up by
// "METHOD /path"; everything else gets an empty object. Successive listings of
// pending blocking reviews take successive entries of reviews.
type fakePlayground struct {
	routes   map[string]string // "!400 " prefixes a status
	run      string            // every workflow launch and run lookup
	launch   string            // overrides run for support-triage launches
	reviews  []string
	reviewed int
	mu       sync.Mutex
}

func (f *fakePlayground) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	body, ok := f.routes[r.Method+" "+r.URL.Path]
	switch {
	case ok:
	case r.URL.Path == "/api/workflows/support-triage/runs" && f.launch != "":
		body = f.launch
	case strings.HasPrefix(r.URL.Path, "/api/workflows/"), strings.HasPrefix(r.URL.Path, "/api/runs/"):
		body = f.run
	case r.URL.Path == "/api/reviews" && r.URL.Query().Get("blocking") == "true":
		body = `{"reviews":[]}`
		if f.reviewed < len(f.reviews) {
			body = `{"reviews":[` + f.reviews[f.reviewed] + `]}`
		}
		f.reviewed++
	default:
		body = "{}"
	}
	if rest, bad := strings.CutPrefix(body, "!400 "); bad {
		body = rest
		w.WriteHeader(http.StatusBadRequest)
	}
	_, _ = io.WriteString(w, body)
}

const (
	humanReview = "approval-gated refund + revise + approve via API"
	toolItem    = `{"id":"rev_1","kind":"tool_approval"}`
	gateItem    = `{"id":"rev_2","kind":"output_gate","content":"draft"}`
	failedRun   = `{"id":"r","status":"failed","phase":"done","error":{"code":"agent_failed","message":"model down"}}`
	approvalRun = `{"id":"r","status":"in_progress","phase":"awaiting_approval"}`
)

// Verify is only worth running if it catches a playground that misbehaves
// while still answering 200. Each scenario breaks some behaviours and lists
// the verdict expected for them ("" = the check passes).
func TestVerifyCatchesMisbehaviour(t *testing.T) {
	for name, sc := range map[string]struct {
		f    *fakePlayground
		want map[string]string
	}{
		"everything succeeds but does nothing": {
			&fakePlayground{
				run: `{"id":"r","status":"completed","phase":"done"}`,
				routes: map[string]string{
					"GET /api/agents":                          `{"agents":[{"name":"planner"},{"name":"drill-overloaded"}]}`,
					"POST /api/agents/planner/invoke":          `{"status":"completed","result":{}}`,
					"POST /api/agents/assistant/invoke":        "event: delta\ndata: {}\n\n",
					"POST /api/agents/drill-overloaded/invoke": `{"status":"completed"}`,
					"GET /api/mock/logs":                       `[]`,
					"GET /api/runs":                            `{"runs":[{"id":"r","status":"stuck"}]}`,
				},
			},
			map[string]string{
				"health and readiness (mock reachable)":                          "",
				"OpenAPI document served (YAML + JSON)":                          "unexpected OpenAPI document (paths=0)",
				"mock status: every fixture loaded":                              "mock has 0 agents",
				"agent catalog":                                                  "only 2 agents",
				"invoke planner":                                                 `status=completed output=""`,
				"invoke drill-overloaded":                                        "expected a clean failure, got completed",
				"SSE streaming invoke (assistant)":                               "deltas=1 done=false",
				"execute calculator":                                             `lacks "3200"`,
				"issue_refund is approval-gated (403 when called directly)":      "expected 403, got <nil>",
				"research-brief: plan -> tools -> SLM summary -> guard -> judge": "stats {",
				"planted hallucination caught, regenerated on LLM tier":          "regenerations=<nil> escalations=0",
				"support-triage: SLM stays on SLM for a general ticket":          "",
				"support-triage: unsure SLM escalates to LLM":                    "escalated=<nil>",
				"decision-review: consensus (Which database should the sing...)": "method=<nil>",
				"resilience-drill: every fault recovered or failed cleanly":      "retries=0 fallbacks=0",
				"fail_hard drill ends in the terminal failed state":              "run r is completed, want failed",
				"retry policy above 5 retries is rejected (400)":                 "expected 400, got <nil>",
				humanReview: "expected awaiting_approval, got completed/done",
				"every AI output recorded as an audit review item":       "only 0 audit items",
				"unanswered review times out -> failed (review_timeout)": "run r is completed, want failed",
				"cancel moves a waiting run to failed (cancelled)":       "status=completed",
				"runtime agent reconfiguration (summarizer -> llm tier)": "tier=",
				"invalid config change rejected, previous config kept":   "expected 400, got <nil>",
				"native pipeline executed by mockagents":                 "nodes=0",
				"interaction logs + cost rollup from the mock":           "recorded no interactions",
				"no run left in_progress; only valid states":             `run r has invalid status "stuck"`,
				"Prometheus metrics exported":                            "",
			},
		},
		"every run fails": {
			&fakePlayground{run: failedRun, launch: approvalRun, reviews: []string{gateItem}, routes: map[string]string{
				"PATCH /api/config":                        "!400 {}",
				"GET /api/config":                          `{"config":{"defaults":{"retry":{"max_retries":9}}}}`,
				"POST /api/workflows/decision-review/runs": `!400 {"error":{"code":"invalid_input"}}`,
			}},
			map[string]string{
				"research-brief: plan -> tools -> SLM summary -> guard -> judge": "run r is failed, want completed agent_failed: model down",
				"resilience-drill: every fault recovered or failed cleanly":      "want completed",
				"fail_hard drill ends in the terminal failed state":              "",
				"retry policy above 5 retries is rejected (400)":                 "",
				humanReview: "pending=[{rev_2",
				"unanswered review times out -> failed (review_timeout)": "code=agent_failed",
				"invalid config change rejected, previous config kept":   "invalid value was applied",
			},
		},
		"decision refused": {
			&fakePlayground{run: failedRun, launch: approvalRun, reviews: []string{toolItem}, routes: map[string]string{"POST /api/reviews/rev_1/decision": "!400 {}"}},
			map[string]string{humanReview: "HTTP 400"},
		},
		"no gate after the approval": {
			&fakePlayground{run: failedRun, launch: approvalRun, reviews: []string{toolItem}},
			map[string]string{humanReview: "expected an output gate, got []"},
		},
		"revision never produced": {
			&fakePlayground{run: failedRun, launch: approvalRun, reviews: []string{toolItem, gateItem}},
			map[string]string{humanReview: "revised draft missing feedback"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(sc.f)
			defer srv.Close()
			// Bounds a check that waits for a state the fake never reaches.
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			got := map[string]Check{}
			rep := Verify(ctx, NewClient(srv.URL, ""), func(c Check) { got[c.Name] = c })
			if rep.OK() || rep.Passed+rep.Failed != len(rep.Checks) || len(got) != len(rep.Checks) {
				t.Errorf("report %d passed %d failed of %d checks, %d reported", rep.Passed, rep.Failed, len(rep.Checks), len(got))
			}
			for check, want := range sc.want {
				c, ok := got[check]
				if !ok || c.Passed != (want == "") || !strings.Contains(c.Detail, want) {
					t.Errorf("%s: ran=%v passed=%v detail %q, want %q", check, ok, c.Passed, c.Detail, want)
				}
			}
		})
	}
}

func TestVerifyCommandAgainstADeadServer(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close()
	var out, stderr bytes.Buffer
	code := Main([]string{"verify", "--server", srv.URL}, &out, &stderr)
	if code != 1 || stderr.String() != "error: verification failed\n" {
		t.Errorf("exit %d stderr %q", code, stderr.String())
	}
	if !strings.HasPrefix(out.String(), "verifying the playground at "+srv.URL) || strings.Contains(out.String(), "[PASS]") ||
		!strings.Contains(out.String(), "\n0 passed, ") || strings.Count(out.String(), "[FAIL] ") < 25 {
		t.Errorf("every check must be reported as failed:\n%s", out.String())
	}
	if (&Report{}).OK() {
		t.Error("a report without checks proves nothing")
	}
}

func TestKVPatch(t *testing.T) {
	p, err := kvPatch([]string{"tier=llm", "retry.max_retries=5", "stream=true", "system_prompt=be brief", "temperature=null"})
	if err != nil {
		t.Fatal(err)
	}
	if p["tier"] != "llm" || p["retry"].(map[string]any)["max_retries"] != float64(5) || p["stream"] != true || p["system_prompt"] != "be brief" || p["temperature"] != nil {
		t.Fatalf("patch %v", p)
	}
	if p, _ := kvPatch([]string{"a=1", "a.b=2"}); p["a"].(map[string]any)["b"] != 2.0 {
		t.Errorf("a nested key replaces an earlier scalar: %v", p)
	}
	if _, err := kvPatch([]string{"novalue"}); err == nil {
		t.Error("expected an error")
	}
}

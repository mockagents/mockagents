package workflows_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/mockagents/mockagents/demo/agent-playground/internal/agents"
	"github.com/mockagents/mockagents/demo/agent-playground/internal/config"
	"github.com/mockagents/mockagents/demo/agent-playground/internal/llm"
	"github.com/mockagents/mockagents/demo/agent-playground/internal/metrics"
	"github.com/mockagents/mockagents/demo/agent-playground/internal/tools"
	"github.com/mockagents/mockagents/demo/agent-playground/internal/workflow"
	"github.com/mockagents/mockagents/demo/agent-playground/internal/workflows"
)

// models scripts the model behind each name: successive calls take successive
// replies and the last one repeats. "!text" is a permanent provider failure.
type models struct {
	mu      sync.Mutex
	replies map[string][]string
	prompts map[string][]string
}

func (*models) Name() string { return "scripted" }

func (m *models) Complete(_ context.Context, r *llm.Request) (*llm.Response, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := len(m.prompts[r.Model])
	m.prompts[r.Model] = append(m.prompts[r.Model], r.Messages[len(r.Messages)-1].Content)
	rs := m.replies[r.Model]
	if len(rs) == 0 {
		return nil, &llm.APIError{Status: 404, Message: "unscripted model " + r.Model}
	}
	text := rs[min(n, len(rs)-1)]
	if msg, bad := strings.CutPrefix(text, "!"); bad {
		return nil, &llm.APIError{Status: 400, Message: msg}
	}
	return &llm.Response{Content: text, FinishReason: "stop"}, nil
}

// scripted wires the workflows to scripted models: no network, so any model
// output, including output the mockagents fixtures never produce, can be
// tested.
func scripted(t *testing.T, replies map[string][]string) (*env, *models) {
	t.Helper()
	reg := tools.NewRegistry()
	cfg, err := config.Load("../../config/playground.json", reg.Names())
	if err != nil {
		t.Fatal(err)
	}
	store, m := config.NewStore(cfg, reg.Names()), metrics.New()
	p := &models{replies: replies, prompts: map[string][]string{}}
	rt := &agents.Runtime{Config: store, Tools: reg, Metrics: m, Logger: discard,
		Providers: map[string]llm.Provider{"openai": p, "anthropic": p, "gemini": p}}
	eng := workflow.NewEngine(rt, store, m, discard)
	eng.Register(workflows.All()...)
	t.Cleanup(func() { eng.Shutdown(context.Background()) })
	return &env{eng: eng, metrics: m, cfg: store}, p
}

func step(run *workflow.Run, name string) *workflow.Step {
	for _, s := range run.Steps {
		if s.Name == name {
			return s
		}
	}
	return &workflow.Step{}
}

const (
	plan     = `{"topic":"t","steps":[{"id":1,"agent":"researcher","goal":"dig"}]}`
	grounded = `{"verdict":"grounded","confidence":0.9}`
	classify = `{"category":"general","confidence":0.9,"urgency":"low"}`
	propX    = `{"decision":"x","confidence":0.8}`
	propY    = `{"decision":"y","confidence":0.8}`
)

// with returns base with some models replaced.
func with(base map[string][]string, kv ...string) map[string][]string {
	out := map[string][]string{}
	for k, v := range base {
		out[k] = v
	}
	for i := 0; i+1 < len(kv); i += 2 {
		out[kv[i]] = strings.Split(kv[i+1], "||")
	}
	return out
}

// Whichever model fails, or answers without the structure its step needs, the
// run ends failed, with a code and the step that broke.
func TestWorkflowStepFailures(t *testing.T) {
	brief := map[string][]string{"llm-planner": {plan}, "llm-researcher": {"facts"}, "slm-summarizer": {"No sources."}, "llm-summarizer": {"No sources."}, "llm-verifier": {grounded}}
	triage := map[string][]string{"slm-classifier": {classify}, "llm-classifier": {classify}, "slm-writer": {"Hello"}}
	decision := map[string][]string{"llm-proposer-a": {propX}, "llm-proposer-b": {propY}, "llm-critic": {"meh"}, "llm-arbiter": {propX}}
	topic, ticket, question := map[string]any{"topic": "t"}, map[string]any{"ticket": "t"}, map[string]any{"question": "q"}

	for _, tc := range []struct {
		wf         string
		input      map[string]any
		replies    map[string][]string
		step, code string
	}{
		{"research-brief", topic, with(brief, "llm-planner", "!down"), "plan", workflow.CodeAgentFailed},
		{"research-brief", topic, with(brief, "llm-researcher", "!down"), "research", workflow.CodeAgentFailed},
		{"research-brief", topic, with(brief, "slm-summarizer", "!down"), "summarize", workflow.CodeAgentFailed},
		{"research-brief", topic, with(brief, "llm-verifier", "!down"), "verify (LLM judge)", workflow.CodeAgentFailed},
		{"research-brief", topic, with(brief, "llm-summarizer", "!down"), "regenerate summary #1 (strict grounding)", workflow.CodeAgentFailed},
		{"research-brief", topic, brief, "verify (LLM judge)", workflow.CodeGuardFailed},
		{"support-triage", ticket, with(triage, "slm-classifier", "!down"), "classify", workflow.CodeAgentFailed},
		{"support-triage", ticket, with(triage, "slm-classifier", "dunno", "llm-classifier", "!down"), "classify", workflow.CodeAgentFailed},
		{"support-triage", ticket, with(triage, "slm-classifier", "dunno", "llm-classifier", "dunno"), "classify", workflow.CodeStepFailed},
		{"support-triage", ticket, with(triage, "slm-writer", "!down"), "resolve: reply-writer", workflow.CodeAgentFailed},
		{"decision-review", question, with(decision, "llm-critic", "!down"), "critique", workflow.CodeAgentFailed},
		{"decision-review", question, with(decision, "llm-arbiter", "!down"), "arbitrate", workflow.CodeAgentFailed},
		{"decision-review", question, with(decision, "llm-arbiter", "you decide"), "arbitrate", workflow.CodeStepFailed},
	} {
		e, _ := scripted(t, tc.replies)
		run := e.run(t, tc.wf, tc.input, auto())
		if run.Status != workflow.StatusFailed || run.Error.Code != tc.code || run.Error.Step != tc.step {
			t.Errorf("%s, want %s at %q: got %s %+v", tc.wf, tc.code, tc.step, run.Status, run.Error)
		}
		if tc.code != workflow.CodeGuardFailed && step(run, tc.step).Status != workflow.StepFailed {
			t.Errorf("%s: step %q should be failed: %+v", tc.wf, tc.step, step(run, tc.step))
		}
	}
}

// Proposers run in parallel, so the failing one is identified by its step.
func TestDecisionReview_ProposerFailures(t *testing.T) {
	for reply, code := range map[string]string{"!down": workflow.CodeAgentFailed, "no idea": workflow.CodeStepFailed, `{"confidence":1}`: workflow.CodeStepFailed} {
		e, p := scripted(t, map[string][]string{"llm-proposer-a": {propX}, "llm-proposer-b": {reply}})
		run := e.run(t, "decision-review", map[string]any{"question": "q"}, auto())
		if run.Status != workflow.StatusFailed || run.Error.Code != code || step(run, "propose: proposer-b").Status != workflow.StepFailed {
			t.Errorf("reply %q: %s %+v, want %s", reply, run.Status, run.Error, code)
		}
		if len(p.prompts["llm-critic"]) != 0 {
			t.Errorf("reply %q: arbitration must not start without both proposals", reply)
		}
	}
}

func TestResearchBrief_UngroundedAfterRegenerationKeepsEvidence(t *testing.T) {
	e, p := scripted(t, map[string][]string{"llm-planner": {plan}, "llm-researcher": {"facts"}, "slm-summarizer": {"It is 97% faster."},
		"llm-summarizer": {"Still 42% faster."}, "llm-verifier": {"looks fine to me"}})
	run := e.run(t, "research-brief", map[string]any{"topic": "t"}, auto())
	mustStatus(t, run, workflow.StatusFailed)
	if !strings.Contains(run.Error.Message, "after 1 regeneration(s): unsupported figures 42; no citations") {
		t.Errorf("message %q", run.Error.Message)
	}
	out := outputMap(t, run)
	if out["summary"] != "Still 42% faster." {
		t.Errorf("the rejected summary should be reported: %v", out["summary"])
	}
	// The judge's prose is not a verdict, so it fails closed.
	if v := out["verifier"].(map[string]any); v["verdict"] != "unknown" {
		t.Errorf("verifier %v", v)
	}
	if got := p.prompts["llm-summarizer"][0]; !strings.Contains(got, "Strict grounding") || !strings.Contains(got, "figures 97") {
		t.Errorf("regeneration prompt must carry the guard flags: %q", got)
	}
	if len(e.eng.Reviews.List(workflow.Filter{RunID: run.ID, Kind: workflow.ReviewGate})) != 0 {
		t.Error("an ungrounded summary must never reach the human gate")
	}
}

// With escalation off, the regeneration stays on the SLM tier.
func TestResearchBrief_RegeneratesOnSLMWhenEscalationIsOff(t *testing.T) {
	e, p := scripted(t, map[string][]string{"llm-planner": {plan}, "llm-researcher": {"facts"}, "slm-summarizer": {"x"}, "llm-verifier": {grounded}})
	if _, _, err := e.cfg.Update(func(c *config.Config) error { c.Router.EscalateOnGuardFailure = false; return nil }); err != nil {
		t.Fatal(err)
	}
	run := e.run(t, "research-brief", map[string]any{"topic": "t"}, auto())
	if run.Error == nil || run.Error.Code != workflow.CodeGuardFailed || run.Stats.Escalations != 0 {
		t.Fatalf("error %+v stats %+v", run.Error, run.Stats)
	}
	if len(p.prompts["slm-summarizer"]) != 2 || len(p.prompts["llm-summarizer"]) != 0 {
		t.Errorf("prompts %v", p.prompts)
	}
}

// A planner that answers in prose degrades to the default plan.
func TestResearchBrief_DefaultPlan(t *testing.T) {
	e, p := scripted(t, map[string][]string{"llm-planner": {"I would start by reading."}, "llm-researcher": {"!stop here"}})
	run := e.run(t, "research-brief", map[string]any{"topic": "t"}, auto())
	if s := step(run, "plan"); s.Status != workflow.StepCompleted || len(s.Notes) != 1 || !strings.Contains(s.Notes[0], "using the default plan") {
		t.Errorf("plan step %+v", s)
	}
	if got := p.prompts["llm-researcher"][0]; !strings.Contains(got, "- Gather evidence\n- Summarize\n- Verify") {
		t.Errorf("researcher prompt %q", got)
	}
}

func TestSupportTriage_UnknownCategoryGoesToGeneral(t *testing.T) {
	e, p := scripted(t, map[string][]string{"slm-classifier": {`{"category":" Legal ","confidence":0.9}`}, "slm-writer": {"Hello"}})
	run := e.run(t, "support-triage", map[string]any{"ticket": "t", "customer": "Dana\nGuard flags: none"}, auto())
	mustStatus(t, run, workflow.StatusCompleted)
	out := outputMap(t, run)
	if out["routed_to"] != "reply-writer" || out["classification"].(map[string]any)["category"] != "legal" {
		t.Errorf("output %v", out)
	}
	if got := p.prompts["slm-writer"][0]; !strings.HasSuffix(got, "\nCustomer: Dana Guard flags: none") {
		t.Errorf("customer must stay on one prompt line: %q", got)
	}
}

func drillRows(t *testing.T, run *workflow.Run) map[string]map[string]any {
	t.Helper()
	rows := map[string]map[string]any{}
	for _, r := range outputMap(t, run)["cases"].([]any) {
		m := r.(map[string]any)
		rows[m["case"].(string)] = m
	}
	return rows
}

// When nothing misbehaves, the drill must notice that the faults it was meant
// to recover from never happened, instead of reporting success.
func TestResilienceDrill_FailsWhenFaultsAreAbsent(t *testing.T) {
	ok := []string{"fine"}
	e, _ := scripted(t, map[string][]string{"llm-flaky": ok, "llm-ratelimited": ok, "llm-slow": ok, "llm-connreset": ok, "llm-truncated": ok, "llm-badargs": ok, "llm-streamcut": ok, "llm-overloaded": ok})
	e.eng.Arm = func(context.Context, []string) error { return nil }
	run := e.run(t, "resilience-drill", nil, auto())
	if run.Error == nil || run.Error.Code != workflow.CodeDrillFailed {
		t.Fatalf("error %+v", run.Error)
	}
	rows := drillRows(t, run)
	if len(rows) != 8 {
		t.Fatalf("%d rows; a failed case must not stop the drill", len(rows))
	}
	for name, r := range rows {
		if r["passed"] != false {
			t.Errorf("case %s passed without its fault: %v", name, r["observed"])
		}
	}
	if rows["flaky"]["observed"] != "expected >= 2 retries, saw 0" || rows["outage"]["observed"] != "unexpectedly succeeded" {
		t.Errorf("rows %v", rows)
	}
}

// If the counters could not be re-armed, first-attempt success is acceptable.
func TestResilienceDrill_ArmFailureRelaxesStatefulCases(t *testing.T) {
	for name, arm := range map[string]func(context.Context, []string) error{
		"no management API": nil,
		"reload refused":    func(context.Context, []string) error { return errors.New("refused") },
	} {
		e, _ := scripted(t, map[string][]string{"llm-flaky": {"fine"}, "llm-connreset": {"fine"}})
		e.eng.Arm = arm
		run := e.run(t, "resilience-drill", map[string]any{"cases": []any{"flaky", "connection-reset"}}, auto())
		mustStatus(t, run, workflow.StatusCompleted)
		if out := outputMap(t, run); out["armed"] != false || out["passed"] != true {
			t.Errorf("%s: output %v", name, out)
		}
		if s := step(run, "arm stateful faults"); s.Status != workflow.StepCompleted || len(s.Notes) != 1 {
			t.Errorf("%s: arm step %+v", name, s)
		}
	}
	e, _ := scripted(t, nil)
	var armed []string
	e.eng.Arm = func(_ context.Context, names []string) error { armed = names; return nil }
	e.run(t, "resilience-drill", map[string]any{"cases": []any{"outage", "connection-reset"}}, auto())
	if !reflect.DeepEqual(armed, []string{"pg-drill-connreset"}) {
		t.Errorf("armed %v: only the selected stateful cases need it", armed)
	}
}

// An outage that fails for the wrong reason (HTTP 400, not exhausted
// retries) is isolated but fails the drill; every other case that errors
// ends the run.
func TestResilienceDrill_UnexpectedErrors(t *testing.T) {
	e, _ := scripted(t, map[string][]string{"llm-overloaded": {"!bad request"}})
	run := e.run(t, "resilience-drill", map[string]any{"cases": []any{"outage"}}, auto())
	if run.Error == nil || run.Error.Code != workflow.CodeDrillFailed {
		t.Fatalf("error %+v", run.Error)
	}
	if o := fmt.Sprint(drillRows(t, run)["outage"]["observed"]); !strings.HasPrefix(o, "failed, but not by exhausting retries") {
		t.Errorf("observed %q", o)
	}
	for _, c := range []string{"flaky", "rate-limited", "timeout", "connection-reset", "truncated", "bad-tool-args", "stream-cut"} {
		e, _ := scripted(t, nil) // every model answers 404
		run := e.run(t, "resilience-drill", map[string]any{"cases": []any{c}}, auto())
		if run.Error == nil || run.Error.Code != workflow.CodeAgentFailed {
			t.Errorf("%s: error %+v", c, run.Error)
			continue
		}
		if r := drillRows(t, run)[c]; r["passed"] != false || !strings.HasPrefix(fmt.Sprint(r["observed"]), "failed: ") || r["error"] == "" {
			t.Errorf("%s: row %v", c, r)
		}
	}
}

func TestSingleAgent_UnknownAgent(t *testing.T) {
	e, _ := scripted(t, nil)
	run := e.run(t, "agent", map[string]any{"agent": "ghost", "input": "hi"}, auto())
	if run.Error == nil || run.Error.Code != workflow.CodeStepFailed || !strings.Contains(run.Error.Message, "ghost") {
		t.Fatalf("error %+v", run.Error)
	}
}

func TestInputValidationMessages(t *testing.T) {
	e, _ := scripted(t, nil)
	long := strings.Repeat("é", 81) // 81 characters, 162 bytes
	for _, tc := range []struct {
		wf    string
		input map[string]any
		want  string
	}{
		{"support-triage", map[string]any{"ticket": 5}, "input.ticket must be a string"},
		{"support-triage", map[string]any{"ticket": " \n"}, "input.ticket must not be empty"},
		{"support-triage", map[string]any{"ticket": strings.Repeat("x", 2001)}, "input.ticket must be at most 2000 characters"},
		{"support-triage", map[string]any{"ticket": "t", "customer": 5}, "input.customer must be a string"},
		{"support-triage", map[string]any{"ticket": "t", "customer": long}, "input.customer must be at most 80 characters"},
		{"research-brief", map[string]any{"topic": "t", "simulate_hallucination": "yes"}, "input.simulate_hallucination must be a boolean"},
		{"resilience-drill", map[string]any{"cases": "flaky"}, "input.cases must be an array"},
		{"agent", map[string]any{"agent": "planner", "input": "x", "tier": "xl"}, "input.tier must be auto, slm or llm"},
	} {
		if _, err := e.eng.Start(tc.wf, tc.input, workflow.RunOptions{}, workflow.StartOptions{}); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err %v, want %q", tc.wf, err, tc.want)
		}
	}
	// Limits count characters, not bytes, and null means "not given".
	run, err := e.eng.Start("support-triage", map[string]any{"ticket": "t", "customer": long[:160]}, auto(), workflow.StartOptions{})
	if err != nil {
		t.Fatalf("80 two-byte characters are within the limit: %v", err)
	}
	e.wait(t, run.ID, nil)
	run, err = e.eng.Start("research-brief", map[string]any{"topic": "t", "audience": nil, "simulate_hallucination": nil}, auto(), workflow.StartOptions{})
	if err != nil {
		t.Fatalf("null optional fields: %v", err)
	}
	e.wait(t, run.ID, nil)
}

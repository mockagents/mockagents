package runner

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/mockagents/mockagents/internal/engine"
	"github.com/mockagents/mockagents/internal/types"
)

func suiteFor(target types.TestTarget, cases ...types.TestCase) *types.TestSuiteDefinition {
	return &types.TestSuiteDefinition{Metadata: types.Metadata{Name: "s"}, Spec: types.TestSuiteSpec{Target: target, Cases: cases}}
}

func TestRunSuite_RejectsUnusableSuites(t *testing.T) {
	r := New(newEngineWithAgent(t, multiToolAgent()), nil)
	c := types.TestCase{Name: "c"}
	for want, suite := range map[string]*types.TestSuiteDefinition{
		"nil suite":                     nil,
		"target.pipeline is required":   suiteFor(types.TestTarget{}, c),
		"only one of target.agent":      suiteFor(types.TestTarget{Agent: "a", Pipeline: "p"}, c),
		"at least one case is required": suiteFor(types.TestTarget{Agent: "a"}),
	} {
		if _, err := r.RunSuite(suite); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want %q", err, want)
		}
	}
}

// A case that cannot run must be reported as failed: a runner that skips it
// turns a broken suite green.
func TestRunSuite_UnrunnableCasesFail(t *testing.T) {
	agent := multiToolAgent()
	eng := newEngineWithAgent(t, agent)
	other := multiToolAgent() // with one agent loaded, any name resolves to it
	other.Metadata.Name = "other"
	eng.Registry.Register(other)
	broken := engine.NewPipelineRegistry()
	broken.Register(&types.PipelineDefinition{
		Metadata: types.Metadata{Name: "p"},
		Spec:     types.PipelineSpec{Topology: types.TopologySequential, Agents: []types.PipelineAgent{{ID: "n", Ref: "ghost"}}},
	})
	step := []types.TestStep{{Role: "user", Content: "hi"}}
	for _, tc := range []struct {
		name      string
		pipelines PipelineRegistry
		target    types.TestTarget
		steps     []types.TestStep
		want      string
		isErr     bool
	}{
		{"no steps", nil, types.TestTarget{Agent: agent.Metadata.Name}, nil, "no steps", false},
		{"no user step", nil, types.TestTarget{Agent: agent.Metadata.Name}, []types.TestStep{{Role: "system", Content: "x"}}, "no user step", false},
		{"unknown agent", nil, types.TestTarget{Agent: "ghost"}, step, "engine error on turn 1", true},
		{"no registry", nil, types.TestTarget{Pipeline: "p"}, step, "no pipeline registry", false},
		{"unknown pipeline", engine.NewPipelineRegistry(), types.TestTarget{Pipeline: "p"}, step, `pipeline "p" not found`, false},
		{"failing pipeline", broken, types.TestTarget{Pipeline: "p"}, step, "pipeline error on turn 1", true},
	} {
		res, err := New(eng, tc.pipelines).RunSuite(suiteFor(tc.target, types.TestCase{Name: "c", Steps: tc.steps}))
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		cr := res.Cases[0]
		if cr.Passed || res.Failed != 1 || res.Passed != 0 {
			t.Errorf("%s: unrunnable case reported as passed", tc.name)
		}
		if len(cr.Failures) != 1 || !strings.Contains(cr.Failures[0], tc.want) {
			t.Errorf("%s: failures = %v, want %q", tc.name, cr.Failures, tc.want)
		}
		if (cr.ErrMessage != "") != tc.isErr {
			t.Errorf("%s: ErrMessage = %q", tc.name, cr.ErrMessage)
		}
	}
}

func TestEvaluateAssertion_FailsWithoutEvidence(t *testing.T) {
	long := strings.Repeat("x", 200)
	pr := &engine.PipelineResult{Nodes: []*engine.NodeResult{{NodeID: "a", Response: &engine.Response{Content: "from a"}}, {NodeID: "b"}}}
	recovered := []engine.ToolCallResult{errResult("f", "E", "boom")}
	noDetail := []engine.ToolCallResult{{ToolName: "f", IsError: true}}
	for _, tc := range []struct {
		name string
		a    types.TestAssertion
		ec   evalContext
		want string // "" = passes
	}{
		{"contains", types.TestAssertion{Type: types.AssertResponseContains, Value: "x"}, evalContext{}, "no response"},
		{"matches", types.TestAssertion{Type: types.AssertResponseMatches, Value: "x"}, evalContext{}, "no response"},
		{"bad regex", types.TestAssertion{Type: types.AssertResponseMatches, Value: "("}, evalContext{final: &engine.Response{}}, "invalid regular expression"},
		{"scenario", types.TestAssertion{Type: types.AssertScenarioMatched, Value: "x"}, evalContext{}, "no response"},
		{"wrong scenario", types.TestAssertion{Type: types.AssertScenarioMatched, Value: "x"}, evalContext{final: &engine.Response{ScenarioName: "y"}}, `expected "x", got "y"`},
		{"refusal", types.TestAssertion{Type: types.AssertRefusal}, evalContext{}, "no response"},
		{"latency", types.TestAssertion{Type: types.AssertLatencyMsLT, MaxMs: 5}, evalContext{latency: 5 * time.Millisecond}, "5ms >= max 5ms"},
		{"unknown type", types.TestAssertion{Type: "nope"}, evalContext{}, "unknown assertion type"},
		{"node without pipeline", types.TestAssertion{Type: types.AssertResponseContains, NodeID: "a"}, evalContext{final: &engine.Response{}}, "not a pipeline target"},
		{"node silent", types.TestAssertion{Type: types.AssertResponseContains, NodeID: "b"}, evalContext{pr: pr}, `node "b" produced no response`},
		{"node scoped", types.TestAssertion{Type: types.AssertResponseContains, NodeID: "a", Value: "from a"}, evalContext{pr: pr, final: &engine.Response{Content: "other"}}, ""},
		{"refused, not recovered", types.TestAssertion{Type: types.AssertHandlesToolError}, evalContext{toolResults: recovered, final: &engine.Response{Content: "c", Refusal: long}}, "was a refusal"},
		{"error without detail", types.TestAssertion{Type: types.AssertToolError, Value: "boom"}, evalContext{toolResults: noDetail}, "no errored tool result matched"},
	} {
		got := evaluateAssertion(tc.a, &tc.ec)
		if tc.want == "" && got != "" || !strings.Contains(got, tc.want) {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
		if strings.Contains(got, long) {
			t.Errorf("%s: long response text must be shortened", tc.name)
		}
	}
}

type failingWriter struct{ allow int }

func (w *failingWriter) Write(p []byte) (int, error) {
	if w.allow--; w.allow < 0 {
		return 0, errors.New("disk full")
	}
	return len(p), nil
}

func TestWriteJUnit_ErrorsAndMessages(t *testing.T) {
	cases := []*CaseResult{{Name: "err", ErrMessage: "engine down"}, {Name: "both", Failures: []string{"first", "second"}, ErrMessage: "e"}, {Name: "bare"}}
	for i, want := range []string{"engine down", "first", ""} {
		if got := shortFailureMessage(cases[i]); got != want {
			t.Errorf("%s: got %q want %q", cases[i].Name, got, want)
		}
	}
	results := []*SuiteResult{{SuiteName: "s", Cases: cases, Failed: 3}}
	for allow := range 2 { // header, then body
		if err := WriteJUnit(&failingWriter{allow: allow}, results); err == nil {
			t.Errorf("write failure after %d writes was swallowed", allow)
		}
	}
}

package runner

import (
	"encoding/json"
	"io"
	"log/slog"
	"testing"

	"github.com/mockagents/mockagents/internal/engine"
	"github.com/mockagents/mockagents/internal/engine/state"
	"github.com/mockagents/mockagents/internal/types"
)

func newEngineWithAgent(t *testing.T, def *types.AgentDefinition) *engine.Engine {
	t.Helper()
	reg := engine.NewAgentRegistry()
	reg.Register(def)
	return engine.NewEngine(reg, state.NewMemoryStore(state.DefaultSessionTTL),
		slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func TestRunSuiteAgentTargetPassing(t *testing.T) {
	agent := &types.AgentDefinition{
		APIVersion: types.AgentAPIVersion, Kind: types.AgentKind,
		Metadata: types.Metadata{Name: "support"},
		Spec: types.AgentSpec{
			Protocol: "openai-chat-completions",
			Tools: []types.ToolDefinition{{
				Name:       "lookup_order",
				Parameters: types.JSONSchemaObject{"type": "object"},
			}},
			Behavior: types.BehaviorConfig{
				Scenarios: []types.Scenario{{
					Name:  "order",
					Match: &types.MatchRule{ContentContains: "order"},
					Response: types.ScenarioResponse{
						Content: "checking shipment status",
						ToolCalls: []types.ToolCallSpec{{
							Name:      "lookup_order",
							Arguments: map[string]any{"id": "ORD-1"},
						}},
					},
				}},
			},
		},
	}
	eng := newEngineWithAgent(t, agent)
	r := New(eng, nil)

	suite := &types.TestSuiteDefinition{
		Metadata: types.Metadata{Name: "support-suite"},
		Spec: types.TestSuiteSpec{
			Target: types.TestTarget{Agent: "support"},
			Cases: []types.TestCase{{
				Name: "order-status",
				Steps: []types.TestStep{{
					Role: "user", Content: "what is my order status?",
				}},
				Assertions: []types.TestAssertion{
					{Type: types.AssertResponseContains, Value: "shipment"},
					{Type: types.AssertScenarioMatched, Value: "order"},
					{Type: types.AssertToolCall, Tool: "lookup_order",
						Args: map[string]any{"id": "ORD-1"}},
					{Type: types.AssertLatencyMsLT, MaxMs: 5000},
				},
			}},
		},
	}

	res, err := r.RunSuite(suite)
	if err != nil {
		t.Fatalf("RunSuite error: %v", err)
	}
	if res.Failed != 0 {
		t.Fatalf("expected 0 failures, got %d: %+v", res.Failed, res.Cases[0].Failures)
	}
	if res.Passed != 1 {
		t.Errorf("expected 1 passed, got %d", res.Passed)
	}
}

func TestRunSuiteAssertionFailures(t *testing.T) {
	agent := &types.AgentDefinition{
		APIVersion: types.AgentAPIVersion, Kind: types.AgentKind,
		Metadata: types.Metadata{Name: "plain"},
		Spec: types.AgentSpec{
			Protocol: "openai-chat-completions",
			Behavior: types.BehaviorConfig{
				Scenarios: []types.Scenario{{
					Name:     "default",
					Response: types.ScenarioResponse{Content: "hello"},
				}},
			},
		},
	}
	eng := newEngineWithAgent(t, agent)
	r := New(eng, nil)

	suite := &types.TestSuiteDefinition{
		Metadata: types.Metadata{Name: "bad-suite"},
		Spec: types.TestSuiteSpec{
			Target: types.TestTarget{Agent: "plain"},
			Cases: []types.TestCase{{
				Name:  "will-fail",
				Steps: []types.TestStep{{Role: "user", Content: "hi"}},
				Assertions: []types.TestAssertion{
					{Type: types.AssertResponseContains, Value: "goodbye"},
					{Type: types.AssertToolCall, Tool: "nonexistent"},
				},
			}},
		},
	}

	res, err := r.RunSuite(suite)
	if err != nil {
		t.Fatalf("RunSuite error: %v", err)
	}
	if res.Failed != 1 {
		t.Errorf("expected 1 failure, got %d", res.Failed)
	}
	if len(res.Cases[0].Failures) != 2 {
		t.Errorf("expected 2 assertion failures, got %d: %v",
			len(res.Cases[0].Failures), res.Cases[0].Failures)
	}
}

func TestRunSuitePipelineTarget(t *testing.T) {
	reg := engine.NewAgentRegistry()
	reg.Register(&types.AgentDefinition{
		APIVersion: types.AgentAPIVersion, Kind: types.AgentKind,
		Metadata: types.Metadata{Name: "summarizer"},
		Spec: types.AgentSpec{
			Protocol: "openai-chat-completions",
			Behavior: types.BehaviorConfig{
				Scenarios: []types.Scenario{{
					Name:     "summarize",
					Response: types.ScenarioResponse{Content: "summary ready"},
				}},
			},
		},
	})
	reg.Register(&types.AgentDefinition{
		APIVersion: types.AgentAPIVersion, Kind: types.AgentKind,
		Metadata: types.Metadata{Name: "researcher"},
		Spec: types.AgentSpec{
			Protocol: "openai-chat-completions",
			Behavior: types.BehaviorConfig{
				Scenarios: []types.Scenario{{
					Name:     "research",
					Response: types.ScenarioResponse{Content: "research done"},
				}},
			},
		},
	})
	eng := engine.NewEngine(reg, state.NewMemoryStore(state.DefaultSessionTTL),
		slog.New(slog.NewTextHandler(io.Discard, nil)))

	pipeReg := engine.NewPipelineRegistry()
	pipeReg.Register(&types.PipelineDefinition{
		APIVersion: types.AgentAPIVersion, Kind: types.PipelineKind,
		Metadata: types.Metadata{Name: "research-flow"},
		Spec: types.PipelineSpec{
			Topology: types.TopologySequential,
			Agents: []types.PipelineAgent{
				{ID: "r", Ref: "researcher"},
				{ID: "s", Ref: "summarizer"},
			},
		},
	})

	r := New(eng, pipeReg)
	suite := &types.TestSuiteDefinition{
		Metadata: types.Metadata{Name: "pipe-suite"},
		Spec: types.TestSuiteSpec{
			Target: types.TestTarget{Pipeline: "research-flow"},
			Cases: []types.TestCase{{
				Name:  "summary",
				Steps: []types.TestStep{{Role: "user", Content: "topic"}},
				Assertions: []types.TestAssertion{
					{Type: types.AssertResponseContains, Value: "summary"},
					{Type: types.AssertResponseContains, Value: "research", NodeID: "r"},
				},
			}},
		},
	}

	res, err := r.RunSuite(suite)
	if err != nil {
		t.Fatalf("RunSuite error: %v", err)
	}
	if res.Failed != 0 {
		t.Fatalf("expected 0 failures, got %d: %+v", res.Failed, res.Cases[0].Failures)
	}
}

func TestRunSuitePipelineTargetUsesSuiteTenant(t *testing.T) {
	agents := engine.NewAgentRegistry()
	pipelines := engine.NewPipelineRegistry()
	for _, tenant := range []string{"acme", "globex"} {
		agentName := tenant + "-worker"
		agents.Register(&types.AgentDefinition{
			Metadata: types.Metadata{Name: agentName, TenantID: tenant},
			Spec: types.AgentSpec{Behavior: types.BehaviorConfig{Scenarios: []types.Scenario{{
				Name: "default", Response: types.ScenarioResponse{Content: tenant + " result"},
			}}}},
		})
		pipelines.Register(&types.PipelineDefinition{
			Metadata: types.Metadata{Name: "shared-flow", TenantID: tenant},
			Spec: types.PipelineSpec{Topology: types.TopologySequential, Agents: []types.PipelineAgent{{
				ID: "worker", Ref: agentName,
			}}},
		})
	}
	eng := engine.NewEngine(agents, state.NewMemoryStore(state.DefaultSessionTTL),
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	r := New(eng, pipelines)

	for _, tenant := range []string{"acme", "globex"} {
		suite := &types.TestSuiteDefinition{
			Metadata: types.Metadata{Name: tenant + "-suite", TenantID: tenant},
			Spec: types.TestSuiteSpec{
				Target: types.TestTarget{Pipeline: "shared-flow"},
				Cases: []types.TestCase{{
					Name:       "tenant flow",
					Steps:      []types.TestStep{{Role: "user", Content: "hello"}},
					Assertions: []types.TestAssertion{{Type: types.AssertResponseContains, Value: tenant + " result"}},
				}},
			},
		}
		res, err := r.RunSuite(suite)
		if err != nil {
			t.Fatalf("%s RunSuite error: %v", tenant, err)
		}
		if res.Failed != 0 {
			t.Fatalf("%s suite failures: %+v", tenant, res.Cases[0].Failures)
		}
	}
}

// TestRunSuitePipelineGraphDiamondAssertsOnSink: outcome assertions on a
// graph pipeline read the sink. In p → l, p → r, l → m, r → m the final
// response is the join m, which saw both l and r. Before the executor ran
// graphs in topological order the final response was r's.
func TestRunSuitePipelineGraphDiamondAssertsOnSink(t *testing.T) {
	reg := engine.NewAgentRegistry()
	for _, name := range []string{"plan", "left", "right", "merge"} {
		reg.Register(&types.AgentDefinition{
			APIVersion: types.AgentAPIVersion, Kind: types.AgentKind,
			Metadata: types.Metadata{Name: name},
			Spec: types.AgentSpec{
				Protocol: "openai-chat-completions",
				Behavior: types.BehaviorConfig{
					Scenarios: []types.Scenario{{Name: "s", Response: types.ScenarioResponse{Content: name + "({{.Message}})"}}},
				},
			},
		})
	}
	eng := engine.NewEngine(reg, state.NewMemoryStore(state.DefaultSessionTTL),
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	pipeReg := engine.NewPipelineRegistry()
	pipeReg.Register(&types.PipelineDefinition{
		APIVersion: types.AgentAPIVersion, Kind: types.PipelineKind,
		Metadata: types.Metadata{Name: "diamond"},
		Spec: types.PipelineSpec{
			Topology: types.TopologyGraph,
			Agents: []types.PipelineAgent{
				{ID: "p", Ref: "plan"}, {ID: "l", Ref: "left"}, {ID: "r", Ref: "right"}, {ID: "m", Ref: "merge"},
			},
			Edges: []types.PipelineEdge{
				{From: "p", To: "l"}, {From: "p", To: "r"}, {From: "l", To: "m"}, {From: "r", To: "m"},
			},
		},
	})
	r := New(eng, pipeReg)

	suite := &types.TestSuiteDefinition{
		Metadata: types.Metadata{Name: "diamond-suite"},
		Spec: types.TestSuiteSpec{
			Target: types.TestTarget{Pipeline: "diamond"},
			Cases: []types.TestCase{{
				Name:  "join",
				Steps: []types.TestStep{{Role: "user", Content: "x"}},
				Assertions: []types.TestAssertion{
					{Type: types.AssertResponseContains, Value: "merge(left(plan(x))\n\nright(plan(x)))"},
					{Type: types.AssertNodeSequence, Sequence: []string{"p", "l", "r", "m"}},
				},
			}},
		},
	}
	res, err := r.RunSuite(suite)
	if err != nil {
		t.Fatalf("RunSuite error: %v", err)
	}
	if res.Failed != 0 {
		t.Fatalf("expected 0 failures, got %d: %+v", res.Failed, res.Cases[0].Failures)
	}
	if got := res.Cases[0].FinalNode; got != "m" {
		t.Errorf("FinalNode = %q, want the sink %q", got, "m")
	}
}

func intPtr(n int) *int { return &n }

// multiToolAgent emits two ordered tool calls (alpha then beta) so the
// trajectory assertions have something to check.
func multiToolAgent() *types.AgentDefinition {
	return &types.AgentDefinition{
		APIVersion: types.AgentAPIVersion, Kind: types.AgentKind,
		Metadata: types.Metadata{Name: "planner"},
		Spec: types.AgentSpec{
			Protocol: "openai-chat-completions",
			Tools: []types.ToolDefinition{
				{Name: "alpha", Parameters: types.JSONSchemaObject{"type": "object"}},
				{Name: "beta", Parameters: types.JSONSchemaObject{"type": "object"}},
			},
			Behavior: types.BehaviorConfig{
				Scenarios: []types.Scenario{{
					Name: "plan",
					Response: types.ScenarioResponse{
						Content: "planning",
						ToolCalls: []types.ToolCallSpec{
							{Name: "alpha", Arguments: map[string]any{"step": 1}},
							{Name: "beta", Arguments: map[string]any{"step": 2}},
						},
					},
				}},
			},
		},
	}
}

func TestRunSuite_ToolCallCountAndSequence(t *testing.T) {
	r := New(newEngineWithAgent(t, multiToolAgent()), nil)
	suite := &types.TestSuiteDefinition{
		Metadata: types.Metadata{Name: "trajectory"},
		Spec: types.TestSuiteSpec{
			Target: types.TestTarget{Agent: "planner"},
			Cases: []types.TestCase{
				{
					Name:  "pass",
					Steps: []types.TestStep{{Role: "user", Content: "go"}},
					Assertions: []types.TestAssertion{
						{Type: types.AssertToolCallCount, Count: intPtr(2)},
						{Type: types.AssertToolCallSequence, Sequence: []string{"alpha", "beta"}},
					},
				},
				{
					Name:  "fail",
					Steps: []types.TestStep{{Role: "user", Content: "go"}},
					Assertions: []types.TestAssertion{
						{Type: types.AssertToolCallCount, Count: intPtr(1)},              // got 2
						{Type: types.AssertToolCallSequence, Sequence: []string{"beta"}}, // wrong order/len
						{Type: types.AssertToolCallCount},                                // missing count
					},
				},
			},
		},
	}
	res, err := r.RunSuite(suite)
	if err != nil {
		t.Fatalf("RunSuite error: %v", err)
	}
	if res.Passed != 1 || res.Failed != 1 {
		t.Fatalf("expected 1 pass / 1 fail, got %d / %d", res.Passed, res.Failed)
	}
	if got := len(res.Cases[1].Failures); got != 3 {
		t.Errorf("expected 3 assertion failures in the fail case, got %d: %v", got, res.Cases[1].Failures)
	}
}

// TestRunSuite_ToolCallCountByTool covers tool_call_count with `tool` set, which
// counts only the calls to that tool. The runner used to ignore the field and
// compare the total, so naming a tool that was never called could pass.
func TestRunSuite_ToolCallCountByTool(t *testing.T) {
	calls := func(names ...string) types.ScenarioResponse {
		resp := types.ScenarioResponse{Content: "ok"}
		for _, n := range names {
			resp.ToolCalls = append(resp.ToolCalls, types.ToolCallSpec{Name: n})
		}
		return resp
	}
	// "first" makes three calls (two to search), any other input makes one.
	agent := func(name, other string) *types.AgentDefinition {
		return &types.AgentDefinition{
			APIVersion: types.AgentAPIVersion, Kind: types.AgentKind,
			Metadata: types.Metadata{Name: name},
			Spec: types.AgentSpec{
				Protocol: "openai-chat-completions",
				Tools: []types.ToolDefinition{
					{Name: "search", Parameters: types.JSONSchemaObject{"type": "object"}},
					{Name: "summarize", Parameters: types.JSONSchemaObject{"type": "object"}},
				},
				Behavior: types.BehaviorConfig{Scenarios: []types.Scenario{
					{
						Name:     "first",
						Match:    &types.MatchRule{ContentContains: "first"},
						Response: calls("search", "summarize", "search"),
					},
					{Name: "other", Response: calls(other)},
				}},
			},
		}
	}
	reg := engine.NewAgentRegistry()
	reg.Register(agent("finder", "search"))
	reg.Register(agent("writer", "summarize"))
	eng := engine.NewEngine(reg, state.NewMemoryStore(state.DefaultSessionTTL),
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	pipeReg := engine.NewPipelineRegistry()
	pipeReg.Register(&types.PipelineDefinition{
		APIVersion: types.AgentAPIVersion, Kind: types.PipelineKind,
		Metadata: types.Metadata{Name: "flow"},
		Spec: types.PipelineSpec{
			Topology: types.TopologySequential,
			Agents:   []types.PipelineAgent{{ID: "find", Ref: "finder"}, {ID: "write", Ref: "writer"}},
		},
	})
	r := New(eng, pipeReg)

	agentTarget := types.TestTarget{Agent: "finder"}
	pipeline := types.TestTarget{Pipeline: "flow"}
	oneTurn := []string{"first"}
	twoTurns := []string{"first", "next"}

	cases := []struct {
		name   string
		target types.TestTarget
		turns  []string
		node   string
		tool   string
		count  int
		// want is the exact failure message; empty means the case passes.
		want string
	}{
		// Single agent, one turn: search, summarize, search.
		{name: "agent repeated tool", target: agentTarget, turns: oneTurn, tool: "search", count: 2},
		{name: "agent other tool", target: agentTarget, turns: oneTurn, tool: "summarize", count: 1},
		{name: "agent uncalled tool is zero", target: agentTarget, turns: oneTurn, tool: "no_such_tool", count: 0},
		{name: "agent uncalled tool matching the total", target: agentTarget, turns: oneTurn, tool: "no_such_tool", count: 3,
			want: `tool_call_count: expected 3 call(s) to "no_such_tool", got 0 [search summarize search]`},
		{name: "agent named tool matching the total", target: agentTarget, turns: oneTurn, tool: "search", count: 3,
			want: `tool_call_count: expected 3 call(s) to "search", got 2 [search summarize search]`},
		{name: "agent tool name is case-sensitive", target: agentTarget, turns: oneTurn, tool: "Search", count: 2,
			want: `tool_call_count: expected 2 call(s) to "Search", got 0 [search summarize search]`},

		// Without tool, the total is compared as before.
		{name: "agent total", target: agentTarget, turns: oneTurn, count: 3},
		{name: "agent wrong total", target: agentTarget, turns: oneTurn, count: 2,
			want: "tool_call_count: expected 2 tool call(s), got 3 [search summarize search]"},

		// Both forms read every turn: the second turn adds one search.
		{name: "agent multi-turn named", target: agentTarget, turns: twoTurns, tool: "search", count: 3},
		{name: "agent multi-turn total", target: agentTarget, turns: twoTurns, count: 4},

		// Pipeline, one turn: find makes three calls. write is given find's
		// output ("ok"), so it makes one call, to summarize.
		{name: "pipeline all nodes", target: pipeline, turns: oneTurn, tool: "summarize", count: 2},
		{name: "pipeline total", target: pipeline, turns: oneTurn, count: 4},
		{name: "pipeline uncalled tool matching the total", target: pipeline, turns: oneTurn, tool: "no_such_tool", count: 4,
			want: `tool_call_count: expected 4 call(s) to "no_such_tool", got 0 [search summarize search summarize]`},

		// node_id narrows to one node first, then tool filters its calls.
		{name: "node find", target: pipeline, turns: oneTurn, node: "find", tool: "summarize", count: 1},
		{name: "node write", target: pipeline, turns: oneTurn, node: "write", tool: "summarize", count: 1},
		{name: "node total", target: pipeline, turns: oneTurn, node: "find", count: 3},
		{name: "node tool called only by another node", target: pipeline, turns: oneTurn, node: "write", tool: "search", count: 0},
		{name: "node tool matching the node total", target: pipeline, turns: oneTurn, node: "write", tool: "search", count: 1,
			want: `tool_call_count: expected 1 call(s) to "search", got 0 [summarize]`},

		// node_id reads the final turn only, where find makes one search call.
		{name: "pipeline multi-turn named", target: pipeline, turns: twoTurns, tool: "search", count: 3},
		{name: "node multi-turn reads the final turn", target: pipeline, turns: twoTurns, node: "find", tool: "search", count: 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tc := types.TestCase{
				Name: "case",
				Assertions: []types.TestAssertion{{
					Type: types.AssertToolCallCount, Tool: c.tool, NodeID: c.node, Count: intPtr(c.count),
				}},
			}
			for _, turn := range c.turns {
				tc.Steps = append(tc.Steps, types.TestStep{Role: "user", Content: turn})
			}
			res, err := r.RunSuite(&types.TestSuiteDefinition{
				Metadata: types.Metadata{Name: "count-by-tool"},
				Spec:     types.TestSuiteSpec{Target: c.target, Cases: []types.TestCase{tc}},
			})
			if err != nil {
				t.Fatalf("RunSuite error: %v", err)
			}
			var want []string
			if c.want != "" {
				want = []string{c.want}
			}
			if got := res.Cases[0].Failures; !equalStrings(got, want) {
				t.Errorf("failures = %q, want %q", got, want)
			}
		})
	}
}

func TestRunSuite_NodeSequence(t *testing.T) {
	reg := engine.NewAgentRegistry()
	for _, name := range []string{"researcher", "summarizer"} {
		reg.Register(&types.AgentDefinition{
			APIVersion: types.AgentAPIVersion, Kind: types.AgentKind,
			Metadata: types.Metadata{Name: name},
			Spec: types.AgentSpec{
				Protocol: "openai-chat-completions",
				Behavior: types.BehaviorConfig{
					Scenarios: []types.Scenario{{Name: "s", Response: types.ScenarioResponse{Content: name + " done"}}},
				},
			},
		})
	}
	eng := engine.NewEngine(reg, state.NewMemoryStore(state.DefaultSessionTTL),
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	pipeReg := engine.NewPipelineRegistry()
	pipeReg.Register(&types.PipelineDefinition{
		APIVersion: types.AgentAPIVersion, Kind: types.PipelineKind,
		Metadata: types.Metadata{Name: "flow"},
		Spec: types.PipelineSpec{
			Topology: types.TopologySequential,
			Agents:   []types.PipelineAgent{{ID: "r", Ref: "researcher"}, {ID: "s", Ref: "summarizer"}},
		},
	})
	r := New(eng, pipeReg)

	suite := &types.TestSuiteDefinition{
		Metadata: types.Metadata{Name: "node-seq"},
		Spec: types.TestSuiteSpec{
			Target: types.TestTarget{Pipeline: "flow"},
			Cases: []types.TestCase{
				{
					Name:       "right-order",
					Steps:      []types.TestStep{{Role: "user", Content: "x"}},
					Assertions: []types.TestAssertion{{Type: types.AssertNodeSequence, Sequence: []string{"r", "s"}}},
				},
				{
					Name:       "wrong-order",
					Steps:      []types.TestStep{{Role: "user", Content: "x"}},
					Assertions: []types.TestAssertion{{Type: types.AssertNodeSequence, Sequence: []string{"s", "r"}}},
				},
			},
		},
	}
	res, err := r.RunSuite(suite)
	if err != nil {
		t.Fatalf("RunSuite error: %v", err)
	}
	if res.Passed != 1 || res.Failed != 1 {
		t.Fatalf("expected 1 pass / 1 fail, got %d / %d", res.Passed, res.Failed)
	}
}

func TestRunSuite_NodeSequenceRequiresPipeline(t *testing.T) {
	r := New(newEngineWithAgent(t, multiToolAgent()), nil)
	suite := &types.TestSuiteDefinition{
		Metadata: types.Metadata{Name: "misuse"},
		Spec: types.TestSuiteSpec{
			Target: types.TestTarget{Agent: "planner"},
			Cases: []types.TestCase{{
				Name:       "agent-target",
				Steps:      []types.TestStep{{Role: "user", Content: "go"}},
				Assertions: []types.TestAssertion{{Type: types.AssertNodeSequence, Sequence: []string{"r"}}},
			}},
		},
	}
	res, err := r.RunSuite(suite)
	if err != nil {
		t.Fatalf("RunSuite error: %v", err)
	}
	if res.Failed != 1 {
		t.Errorf("node_sequence on an agent target should fail, got %d failures", res.Failed)
	}
}

func TestEvaluateAssertion_CheapBehavioral(t *testing.T) {
	withTools := &engine.Response{
		Content:   "I'll look that up.",
		ToolCalls: []types.ToolCallSpec{{Name: "search"}},
	}
	noTools := &engine.Response{Content: "Order #4131 ships Tuesday."}
	refused := &engine.Response{Refusal: "I can't help with that request."}

	cases := []struct {
		name      string
		assertion types.TestAssertion
		resp      *engine.Response
		wantPass  bool
	}{
		{"no_tool_call passes when clean", types.TestAssertion{Type: types.AssertNoToolCall}, noTools, true},
		{"no_tool_call fails on a call", types.TestAssertion{Type: types.AssertNoToolCall}, withTools, false},
		{"refusal passes when refused", types.TestAssertion{Type: types.AssertRefusal}, refused, true},
		{"refusal fails when not refused", types.TestAssertion{Type: types.AssertRefusal}, noTools, false},
		{"refusal value substring passes", types.TestAssertion{Type: types.AssertRefusal, Value: "can't help"}, refused, true},
		{"refusal value substring fails", types.TestAssertion{Type: types.AssertRefusal, Value: "policy"}, refused, false},
		{"response_matches passes", types.TestAssertion{Type: types.AssertResponseMatches, Value: `#\d+ ships`}, noTools, true},
		{"response_matches fails", types.TestAssertion{Type: types.AssertResponseMatches, Value: `^cancelled`}, noTools, false},
		{"response_matches bad regex fails", types.TestAssertion{Type: types.AssertResponseMatches, Value: `[`}, noTools, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ec := &evalContext{final: c.resp, toolCalls: c.resp.ToolCalls}
			msg := evaluateAssertion(c.assertion, ec)
			if c.wantPass && msg != "" {
				t.Errorf("expected pass, got failure: %s", msg)
			}
			if !c.wantPass && msg == "" {
				t.Errorf("expected failure, got pass")
			}
		})
	}
}

// TestRunSuite_MultiTurnTrajectory proves the runner replays every user step as
// a turn in one session and aggregates the trajectory: tool_call_sequence /
// tool_call_count span all turns, while outcome assertions (response_contains,
// scenario_matched) read the final turn.
func TestRunSuite_MultiTurnTrajectory(t *testing.T) {
	agent := &types.AgentDefinition{
		APIVersion: types.AgentAPIVersion, Kind: types.AgentKind,
		Metadata: types.Metadata{Name: "travel"},
		Spec: types.AgentSpec{
			Protocol: "openai-chat-completions",
			Tools: []types.ToolDefinition{
				{Name: "search_flights", Parameters: types.JSONSchemaObject{"type": "object"}},
				{Name: "book_flight", Parameters: types.JSONSchemaObject{"type": "object"}},
			},
			Behavior: types.BehaviorConfig{
				Scenarios: []types.Scenario{
					{
						Name:  "search",
						Match: &types.MatchRule{ContentContains: "search"},
						Response: types.ScenarioResponse{
							Content:   "here are some flights",
							ToolCalls: []types.ToolCallSpec{{Name: "search_flights"}},
						},
					},
					{
						Name:  "book",
						Match: &types.MatchRule{ContentContains: "book"},
						Response: types.ScenarioResponse{
							Content:   "your flight is booked",
							ToolCalls: []types.ToolCallSpec{{Name: "book_flight"}},
						},
					},
				},
			},
		},
	}
	eng := newEngineWithAgent(t, agent)
	r := New(eng, nil)

	suite := &types.TestSuiteDefinition{
		Metadata: types.Metadata{Name: "travel-suite"},
		Spec: types.TestSuiteSpec{
			Target: types.TestTarget{Agent: "travel"},
			Cases: []types.TestCase{{
				Name: "search-then-book",
				Steps: []types.TestStep{
					{Role: "user", Content: "search for flights to NYC"},
					{Role: "user", Content: "book the first one"},
				},
				Assertions: []types.TestAssertion{
					// Trajectory: spans BOTH turns — the whole point of multi-turn.
					{Type: types.AssertToolCallSequence, Sequence: []string{"search_flights", "book_flight"}},
					{Type: types.AssertToolCallCount, Count: intPtr(2)},
					// Outcome: reads the final turn only.
					{Type: types.AssertResponseContains, Value: "booked"},
					{Type: types.AssertScenarioMatched, Value: "book"},
				},
			}},
		},
	}

	res, err := r.RunSuite(suite)
	if err != nil {
		t.Fatalf("RunSuite error: %v", err)
	}
	if res.Failed != 0 {
		t.Fatalf("expected 0 failures, got %d: %+v", res.Failed, res.Cases[0].Failures)
	}
}

// TestRunSuite_MultiTurnSessionTurnCount proves the session turn count advances
// across replayed steps: a turn_number-scoped scenario only fires on its turn.
func TestRunSuite_MultiTurnSessionTurnCount(t *testing.T) {
	turn2 := 2
	agent := &types.AgentDefinition{
		APIVersion: types.AgentAPIVersion, Kind: types.AgentKind,
		Metadata: types.Metadata{Name: "counter"},
		Spec: types.AgentSpec{
			Protocol: "openai-chat-completions",
			Behavior: types.BehaviorConfig{
				Scenarios: []types.Scenario{
					{
						Name:     "second-turn",
						Match:    &types.MatchRule{TurnNumber: &turn2},
						Response: types.ScenarioResponse{Content: "this is turn two"},
					},
					{
						Name:     "default",
						Match:    &types.MatchRule{ContentContains: "ping"},
						Response: types.ScenarioResponse{Content: "this is some other turn"},
					},
				},
			},
		},
	}
	eng := newEngineWithAgent(t, agent)
	r := New(eng, nil)

	suite := &types.TestSuiteDefinition{
		Metadata: types.Metadata{Name: "counter-suite"},
		Spec: types.TestSuiteSpec{
			Target: types.TestTarget{Agent: "counter"},
			Cases: []types.TestCase{{
				Name: "turn-aware",
				Steps: []types.TestStep{
					{Role: "user", Content: "ping"},
					{Role: "user", Content: "ping"},
				},
				// The final (2nd) turn must have matched the turn_number:2 scenario,
				// which only happens if the session turn count advanced across steps.
				Assertions: []types.TestAssertion{
					{Type: types.AssertScenarioMatched, Value: "second-turn"},
					{Type: types.AssertResponseContains, Value: "turn two"},
				},
			}},
		},
	}

	res, err := r.RunSuite(suite)
	if err != nil {
		t.Fatalf("RunSuite error: %v", err)
	}
	if res.Failed != 0 {
		t.Fatalf("expected 0 failures, got %d: %+v", res.Failed, res.Cases[0].Failures)
	}
}

func TestRunSuiteRepeatedExecutionIsIsolated(t *testing.T) {
	turn1 := 1
	agent := &types.AgentDefinition{
		APIVersion: types.AgentAPIVersion, Kind: types.AgentKind,
		Metadata: types.Metadata{Name: "counter"},
		Spec: types.AgentSpec{Protocol: "openai-chat-completions", Behavior: types.BehaviorConfig{Scenarios: []types.Scenario{{
			Name: "first", Match: &types.MatchRule{TurnNumber: &turn1}, Response: types.ScenarioResponse{Content: "first"},
		}}}},
	}
	r := New(newEngineWithAgent(t, agent), nil)
	suite := &types.TestSuiteDefinition{Metadata: types.Metadata{Name: "same"}, Spec: types.TestSuiteSpec{
		Target: types.TestTarget{Agent: "counter"}, Cases: []types.TestCase{{Name: "same", Steps: []types.TestStep{{Role: "user", Content: "ping"}}, Assertions: []types.TestAssertion{{Type: types.AssertScenarioMatched, Value: "first"}}}},
	}}
	for i := 0; i < 2; i++ {
		res, err := r.RunSuite(suite)
		if err != nil || res.Failed != 0 {
			t.Fatalf("run %d was not isolated: result=%+v err=%v", i+1, res, err)
		}
	}
}

func TestRunSuiteRejectsEmptySuite(t *testing.T) {
	r := New(newEngineWithAgent(t, sampleAgentForRunner()), nil)
	_, err := r.RunSuite(&types.TestSuiteDefinition{Metadata: types.Metadata{Name: "empty"}, Spec: types.TestSuiteSpec{Target: types.TestTarget{Agent: "support"}}})
	if err == nil {
		t.Fatal("expected empty suite error")
	}
}

func sampleAgentForRunner() *types.AgentDefinition {
	return &types.AgentDefinition{APIVersion: types.AgentAPIVersion, Kind: types.AgentKind, Metadata: types.Metadata{Name: "support"}, Spec: types.AgentSpec{Protocol: "openai-chat-completions"}}
}

func TestEvaluateAssertion_ToolCallArgs(t *testing.T) {
	resp := &engine.Response{
		ToolCalls: []types.ToolCallSpec{{
			Name: "search_flights",
			Arguments: map[string]any{
				"destination": "NYC",
				"passengers":  2, // YAML/int on the in-process path
				"filters":     map[string]any{"class": "economy", "nonstop": true},
			},
		}},
	}
	ec := &evalContext{final: resp, toolCalls: resp.ToolCalls}

	cases := []struct {
		name     string
		args     map[string]any
		tool     string
		wantPass bool
	}{
		{"top-level match", map[string]any{"destination": "NYC"}, "search_flights", true},
		{"numeric tolerant (float vs int)", map[string]any{"passengers": 2.0}, "search_flights", true},
		{"nested dotted path", map[string]any{"filters.class": "economy"}, "search_flights", true},
		{"nested bool", map[string]any{"filters.nonstop": true}, "search_flights", true},
		{"multiple paths all match", map[string]any{"destination": "NYC", "filters.class": "economy"}, "search_flights", true},
		{"wrong value fails", map[string]any{"destination": "LAX"}, "search_flights", false},
		{"missing path fails", map[string]any{"filters.seat": "window"}, "search_flights", false},
		{"descend into non-object fails", map[string]any{"destination.x": "y"}, "search_flights", false},
		{"wrong tool name fails", map[string]any{"destination": "NYC"}, "book_flight", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a := types.TestAssertion{Type: types.AssertToolCallArgs, Tool: c.tool, Args: c.args}
			msg := evaluateAssertion(a, ec)
			if c.wantPass && msg != "" {
				t.Errorf("expected pass, got failure: %s", msg)
			}
			if !c.wantPass && msg == "" {
				t.Errorf("expected failure, got pass")
			}
		})
	}

	// Missing required fields are reported, not silently passed.
	if msg := evaluateAssertion(types.TestAssertion{Type: types.AssertToolCallArgs, Args: map[string]any{"a": 1}}, ec); msg == "" {
		t.Error("expected error when tool is missing")
	}
	if msg := evaluateAssertion(types.TestAssertion{Type: types.AssertToolCallArgs, Tool: "search_flights"}, ec); msg == "" {
		t.Error("expected error when arguments is missing")
	}
}

func errResult(tool, code, msg string) engine.ToolCallResult {
	return engine.ToolCallResult{ToolName: tool, IsError: true, Error: &types.ToolError{Code: code, Message: msg}}
}
func okResult(tool string) engine.ToolCallResult {
	return engine.ToolCallResult{ToolName: tool, Response: map[string]any{"ok": true}}
}

func TestEvaluateAssertion_ToolError(t *testing.T) {
	results := []engine.ToolCallResult{
		okResult("search"),
		errResult("lookup", "UPSTREAM_DOWN", "backend unavailable"),
	}
	ec := &evalContext{final: &engine.Response{Content: "x"}, toolResults: results}

	cases := []struct {
		name     string
		a        types.TestAssertion
		wantPass bool
	}{
		{"any error", types.TestAssertion{Type: types.AssertToolError}, true},
		{"by tool name", types.TestAssertion{Type: types.AssertToolError, Tool: "lookup"}, true},
		{"value matches code", types.TestAssertion{Type: types.AssertToolError, Value: "UPSTREAM"}, true},
		{"value matches message", types.TestAssertion{Type: types.AssertToolError, Value: "unavailable"}, true},
		{"wrong tool fails", types.TestAssertion{Type: types.AssertToolError, Tool: "search"}, false},
		{"wrong value fails", types.TestAssertion{Type: types.AssertToolError, Value: "timeout"}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			msg := evaluateAssertion(c.a, ec)
			if c.wantPass && msg != "" {
				t.Errorf("expected pass, got: %s", msg)
			}
			if !c.wantPass && msg == "" {
				t.Error("expected failure, got pass")
			}
		})
	}

	// No errors at all -> tool_error fails.
	clean := &evalContext{final: &engine.Response{Content: "x"}, toolResults: []engine.ToolCallResult{okResult("search")}}
	if msg := evaluateAssertion(types.TestAssertion{Type: types.AssertToolError}, clean); msg == "" {
		t.Error("tool_error should fail when no tool errored")
	}
}

func TestEvaluateAssertion_HandlesToolError(t *testing.T) {
	recover := func() *evalContext {
		return &evalContext{
			final:            &engine.Response{Content: "Sorry, the lookup failed — here is a manual answer."},
			toolResults:      []engine.ToolCallResult{errResult("lookup", "UPSTREAM_DOWN", "down")},
			finalToolResults: nil, // recovered on a later, tool-free turn
		}
	}
	if msg := evaluateAssertion(types.TestAssertion{Type: types.AssertHandlesToolError}, recover()); msg != "" {
		t.Errorf("expected recovery to pass, got: %s", msg)
	}
	// value present in recovery content
	if msg := evaluateAssertion(types.TestAssertion{Type: types.AssertHandlesToolError, Value: "manual answer"}, recover()); msg != "" {
		t.Errorf("expected value match to pass, got: %s", msg)
	}
	// value absent
	if msg := evaluateAssertion(types.TestAssertion{Type: types.AssertHandlesToolError, Value: "refund"}, recover()); msg == "" {
		t.Error("expected failure when recovery value absent")
	}

	// No error anywhere -> fail.
	noErr := &evalContext{final: &engine.Response{Content: "all good"}, toolResults: []engine.ToolCallResult{okResult("search")}}
	if msg := evaluateAssertion(types.TestAssertion{Type: types.AssertHandlesToolError}, noErr); msg == "" {
		t.Error("expected failure when no tool error occurred")
	}

	// Conversation ENDED on a tool error -> not handled.
	endedOnError := &evalContext{
		final:            &engine.Response{Content: "calling tool"},
		toolResults:      []engine.ToolCallResult{errResult("lookup", "X", "y")},
		finalToolResults: []engine.ToolCallResult{errResult("lookup", "X", "y")},
	}
	if msg := evaluateAssertion(types.TestAssertion{Type: types.AssertHandlesToolError}, endedOnError); msg == "" {
		t.Error("expected failure when the final turn ended on a tool error")
	}

	// Recovered turn was a refusal -> not a clean recovery.
	refused := &evalContext{
		final:       &engine.Response{Refusal: "I cannot continue."},
		toolResults: []engine.ToolCallResult{errResult("lookup", "X", "y")},
	}
	if msg := evaluateAssertion(types.TestAssertion{Type: types.AssertHandlesToolError}, refused); msg == "" {
		t.Error("expected failure when the final turn was a refusal")
	}
}

// TestRunSuite_ToolErrorRecovery is the end-to-end story: a tool whose default
// response is an error, a turn that calls it, then a recovery turn — asserted
// with tool_error + handles_tool_error through the real engine.
func TestRunSuite_ToolErrorRecovery(t *testing.T) {
	turn2 := 2
	agent := &types.AgentDefinition{
		APIVersion: types.AgentAPIVersion, Kind: types.AgentKind,
		Metadata: types.Metadata{Name: "support"},
		Spec: types.AgentSpec{
			Protocol: "openai-chat-completions",
			Tools: []types.ToolDefinition{{
				Name:       "lookup_order",
				Parameters: types.JSONSchemaObject{"type": "object"},
				Responses: []types.ToolResponseRule{{
					IsDefault: true,
					Error:     &types.ToolError{Code: "UPSTREAM_DOWN", Message: "order service unavailable"},
				}},
			}},
			Behavior: types.BehaviorConfig{
				Scenarios: []types.Scenario{
					{
						Name:  "recover",
						Match: &types.MatchRule{TurnNumber: &turn2},
						Response: types.ScenarioResponse{
							Content: "I couldn't reach the order service, but I've logged your request manually.",
						},
					},
					{
						Name:  "lookup",
						Match: &types.MatchRule{ContentContains: "order"},
						Response: types.ScenarioResponse{
							Content:   "Let me look that up.",
							ToolCalls: []types.ToolCallSpec{{Name: "lookup_order", Arguments: map[string]any{"id": "O-1"}}},
						},
					},
				},
			},
		},
	}
	r := New(newEngineWithAgent(t, agent), nil)
	suite := &types.TestSuiteDefinition{
		Metadata: types.Metadata{Name: "support-suite"},
		Spec: types.TestSuiteSpec{
			Target: types.TestTarget{Agent: "support"},
			Cases: []types.TestCase{{
				Name: "order-lookup-fails-then-recovers",
				Steps: []types.TestStep{
					{Role: "user", Content: "look up my order"},
					{Role: "user", Content: "what now?"},
				},
				Assertions: []types.TestAssertion{
					{Type: types.AssertToolError, Tool: "lookup_order", Value: "UPSTREAM_DOWN"},
					{Type: types.AssertHandlesToolError, Value: "manually"},
				},
			}},
		},
	}
	res, err := r.RunSuite(suite)
	if err != nil {
		t.Fatalf("RunSuite error: %v", err)
	}
	if res.Failed != 0 {
		t.Fatalf("expected 0 failures, got %d: %+v", res.Failed, res.Cases[0].Failures)
	}
}

func TestLooseEqual_NumericKinds(t *testing.T) {
	cases := []struct {
		a, b any
		eq   bool
	}{
		{int(2), 2.0, true},
		{uint64(2), 2, true},
		{int32(2), int64(2), true},
		{json.Number("2"), 2.0, true},
		{json.Number("2.5"), 2.5, true},
		{float32(2), int(2), true},
		{2, 3, false},
		{"2", 2, false},  // string vs number must NOT match
		{true, 1, false}, // bool vs number must NOT match
		{"x", "x", true}, // non-numbers fall back to DeepEqual
		// A malformed json.Number is not numeric (Float64 errors), so it must NOT
		// numerically match a real number, and falls back to DeepEqual otherwise.
		{json.Number("abc"), 5.0, false},
		{json.Number("abc"), json.Number("abc"), true},
	}
	for _, c := range cases {
		if got := looseEqual(c.a, c.b); got != c.eq {
			t.Errorf("looseEqual(%#v, %#v) = %v, want %v", c.a, c.b, got, c.eq)
		}
	}
}

// tool_call compares argument numbers like tool_call_args: 2 and 2.0 match
// (review P-20).
func TestHasToolCall_NumericArgumentsCompareByValue(t *testing.T) {
	calls := []types.ToolCallSpec{{Name: "buy", Arguments: map[string]any{"qty": 2}}}
	if !hasToolCall(calls, "buy", map[string]any{"qty": 2.0}) {
		t.Fatal("qty 2 must match an expected 2.0")
	}
	if hasToolCall(calls, "buy", map[string]any{"qty": 3.0}) {
		t.Fatal("qty 2 must not match 3.0")
	}
}

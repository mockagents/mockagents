package engine

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/mockagents/mockagents/internal/engine/state"
	"github.com/mockagents/mockagents/internal/observability"
	"github.com/mockagents/mockagents/internal/types"
)

func edgeEngine(defs ...*types.AgentDefinition) *Engine {
	reg := NewAgentRegistry()
	for _, d := range defs {
		reg.Register(d)
	}
	return NewEngine(reg, state.NewMemoryStore(state.DefaultSessionTTL), slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func edgeAgent(name string, resp types.ScenarioResponse) *types.AgentDefinition {
	return &types.AgentDefinition{
		Metadata: types.Metadata{Name: name},
		Spec: types.AgentSpec{
			Protocol: "openai-chat-completions", Model: name + "-model",
			Behavior: types.BehaviorConfig{Scenarios: []types.Scenario{{Name: "default", Response: resp}}},
		},
	}
}

func ask(agent string) *InboundRequest {
	return &InboundRequest{AgentName: agent, Messages: []RequestMessage{{Role: "user", Content: "hi"}}}
}

func names(calls []types.ToolCallSpec) []string {
	var out []string
	for _, c := range calls {
		out = append(out, c.Name)
	}
	return out
}

// Warn mode reports what strict mode does; strict mode does it. Each row checks
// both, so the two can never drift apart.
func TestApplyStrictToolChoice_EnforceAndWarnAgree(t *testing.T) {
	agent := edgeAgent("a", types.ScenarioResponse{})
	agent.Spec.Tools = []types.ToolDefinition{{Name: "agent_tool"}}
	bare := edgeAgent("bare", types.ScenarioResponse{})
	for _, tc := range []struct {
		name     string
		choice   ToolChoice
		emitted  []string
		reqTools []string
		agent    *types.AgentDefinition
		protocol string
		want     []string // calls after enforcement
		warn     string   // warn-mode text; "" means no violation
		finish   string
	}{
		{name: "none is not forcing", choice: ToolChoice{None: true, Required: true}},
		{name: "named, wrong call", choice: ToolChoice{Required: true, Name: "x"}, emitted: []string{"y"}, want: []string{"x"}, warn: `"x" was not the emitted call`, finish: "stop"},
		{name: "named, satisfied", choice: ToolChoice{Required: true, Name: "x"}, emitted: []string{"x"}, want: []string{"x"}, finish: "stop"},
		{name: "required, from allowlist", choice: ToolChoice{Required: true, AllowedNames: []string{"b"}}, reqTools: []string{"r"}, want: []string{"b"}, warn: `synthesize "b"`, finish: "stop"},
		{name: "required, from request tools", choice: ToolChoice{Required: true}, reqTools: []string{"r"}, want: []string{"r"}, warn: `synthesize "r"`, finish: "stop"},
		{name: "required, from agent tools", choice: ToolChoice{Required: true}, want: []string{"agent_tool"}, warn: `synthesize "agent_tool"`, finish: "stop"},
		{name: "outside allowlist", choice: ToolChoice{Required: true, AllowedNames: []string{"b", "c"}}, emitted: []string{"y"}, want: []string{"b"}, warn: `"y" is outside`, finish: "stop"},
		{name: "inside allowlist", choice: ToolChoice{Required: true, AllowedNames: []string{"b", "c"}}, emitted: []string{"c"}, want: []string{"c"}, finish: "stop"},
		{name: "parallel cap", choice: ToolChoice{ParallelDisabled: true}, emitted: []string{"a", "b"}, want: []string{"a"}, warn: "2 tool calls"},
		{name: "wire protocol wins over agent's", choice: ToolChoice{Required: true}, protocol: "anthropic-messages", want: []string{"agent_tool"}, warn: "synthesize"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.agent == nil {
				tc.agent = agent
			}
			fresh := func() *Response {
				r := &Response{Content: "text"}
				for _, n := range tc.emitted {
					r.ToolCalls = append(r.ToolCalls, types.ToolCallSpec{Name: n})
				}
				return r
			}
			strict := fresh()
			assert.Empty(t, applyStrictToolChoice(tc.choice, StrictEnforce, strict, tc.agent, tc.reqTools, tc.protocol))
			assert.Equal(t, tc.want, names(strict.ToolCalls))
			assert.Equal(t, tc.finish, strict.FinishReason)

			warned := fresh()
			got := applyStrictToolChoice(tc.choice, StrictWarn, warned, tc.agent, tc.reqTools, tc.protocol)
			assert.Equal(t, fresh(), warned, "warn mode must not change the response")
			if tc.warn == "" {
				assert.Empty(t, got)
			} else {
				require.Len(t, got, 1)
				assert.Contains(t, got[0], tc.warn)
			}
		})
	}

	resp := &Response{Content: "text"}
	got := applyStrictToolChoice(ToolChoice{Required: true}, StrictEnforce, resp, bare, nil, "")
	require.Len(t, got, 1, "nothing to synthesize from is reported even in strict mode")
	assert.Contains(t, got[0], "no tools are declared")
	assert.Equal(t, "text", resp.Content)
}

func TestValidateRoundTripIDs_Unanswered(t *testing.T) {
	msgs := []RequestMessage{
		{Role: "user", Content: "q"},
		{Role: "assistant", ToolCalls: []EchoedToolCall{{ID: "c1", Name: "f"}, {ID: "c2", Name: "g"}, {Name: "no-id"}}},
		{Role: "user", IsToolResult: true, ToolResultIDs: []string{"c1"}},
	}
	se := validateRoundTripIDs(msgs)
	require.NotNil(t, se)
	assert.Equal(t, "unanswered", se.Kind)
	assert.Equal(t, []string{"c2"}, se.UnansweredIDs)
	assert.Equal(t, "tool call ids without tool results: c2", se.Error())

	msgs[2].ToolResultIDs = []string{"c1", "c2"}
	assert.Nil(t, validateRoundTripIDs(msgs))
	assert.Nil(t, validateRoundTripIDs(msgs[:2]), "a trailing echo is answered by the next request")

	assert.False(t, StrictToolModes{IDs: StrictOff, ToolChoice: StrictOff, Schemas: StrictOff}.Any())
	assert.True(t, StrictToolModes{IDs: StrictOff, ToolChoice: StrictOff, Schemas: StrictWarn}.Any())
}

func TestSameToolCalls(t *testing.T) {
	raw := func(s string) []types.ToolCallSpec { return []types.ToolCallSpec{{Name: "f", RawArguments: s}} }
	args := func(m map[string]any) []types.ToolCallSpec { return []types.ToolCallSpec{{Name: "f", Arguments: m}} }
	for _, tc := range []struct {
		name string
		gen  []types.ToolCallSpec
		echo []EchoedToolCall
		want bool
	}{
		{"nothing echoed", args(nil), nil, false},
		{"different count", args(nil), []EchoedToolCall{{Name: "f"}, {Name: "f"}}, false},
		{"different name", args(nil), []EchoedToolCall{{Name: "g"}}, false},
		{"int vs float", args(map[string]any{"n": 1}), []EchoedToolCall{EchoToolCall("f", `{"n": 1.0}`)}, true},
		{"different value", args(map[string]any{"n": 1}), []EchoedToolCall{EchoToolCall("f", `{"n":2}`)}, false},
		{"nil vs empty", args(nil), []EchoedToolCall{EchoToolCall("f", `{}`)}, true},
		{"parseable raw ignores whitespace", raw(`{"n":1}`), []EchoedToolCall{EchoToolCall("f", `{ "n" : 1 }`)}, true},
		{"parseable raw, other value", raw(`{"n":1}`), []EchoedToolCall{EchoToolCall("f", `{"n":2}`)}, false},
		{"malformed raw verbatim", raw(`{"n":`), []EchoedToolCall{EchoToolCall("f", `{"n":`)}, true},
		{"malformed raw differs", raw(`{"n":`), []EchoedToolCall{EchoToolCall("f", `{"m":`)}, false},
	} {
		assert.Equal(t, tc.want, sameToolCalls(tc.gen, tc.echo), tc.name)
	}
}

func TestHistoryHelpers(t *testing.T) {
	assert.False(t, tailIsToolResult(nil))
	assert.False(t, tailIsToolResult([]RequestMessage{{Role: "system"}}))
	assert.True(t, tailIsToolResult([]RequestMessage{{Role: "tool", IsToolResult: true}, {Role: "system"}}))
	assert.Nil(t, lastEchoedToolCalls([]RequestMessage{{Role: "user"}}))
	assert.Equal(t, "abc...", truncate("abcdef", 3))
}

// Every way a request ends must leave a span that says how.
func TestProcessRequest_SpansDescribeOutcome(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	t.Setenv("MOCKAGENTS_OTEL_STDOUT", "1")
	prevTP, prevProp := otel.GetTracerProvider(), otel.GetTextMapPropagator()
	_, shutdown, err := observability.NewTracerProvider(context.Background(), "test", "0")
	require.NoError(t, err)
	rec := tracetest.NewSpanRecorder()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec)))
	t.Cleanup(func() {
		_ = shutdown(context.Background())
		otel.SetTracerProvider(prevTP)
		otel.SetTextMapPropagator(prevProp)
	})

	chaotic := edgeAgent("chaotic", types.ScenarioResponse{Content: "x"})
	chaotic.Spec.Behavior.Chaos = &types.ChaosConfig{Errors: &types.ChaosErrorConfig{Rate: 1, StatusCode: 503}}
	strict := edgeAgent("strict", types.ScenarioResponse{Content: "x"})
	strict.Spec.Behavior.StrictTools = &types.StrictToolsConfig{Level: "strict"}
	broken := edgeAgent("broken", types.ScenarioResponse{Content: `{{ index .Vars "a" "b" }}`})
	ok := edgeAgent("ok", types.ScenarioResponse{Content: "x", ToolCalls: []types.ToolCallSpec{{Name: "f"}}})
	eng := edgeEngine(chaotic, strict, broken, ok)

	orphan := ask("strict")
	orphan.Messages = append(orphan.Messages, RequestMessage{Role: "user", IsToolResult: true, ToolResultIDs: []string{"c9"}})
	for _, tc := range []struct {
		name string
		req  *InboundRequest
		fail bool
	}{
		{"unknown agent", ask("ghost"), true}, {"chaos", ask("chaotic"), true}, {"strict", orphan, true},
		{"template", ask("broken"), true}, {"empty", &InboundRequest{AgentName: "ok"}, true}, {"success", ask("ok"), false},
	} {
		before := len(rec.Ended())
		_, err := eng.ProcessRequest(tc.req)
		spans := rec.Ended()[before:]
		require.Len(t, spans, 1, tc.name)
		if !tc.fail {
			require.NoError(t, err)
			attrs := map[string]string{}
			for _, kv := range spans[0].Attributes() {
				attrs[string(kv.Key)] = kv.Value.Emit()
			}
			assert.Equal(t, "ok", attrs["agent.name"])
			assert.Equal(t, "default", attrs["agent.scenario"])
			assert.Equal(t, "1", attrs["agent.tool_calls"])
			continue
		}
		require.Error(t, err, tc.name)
		assert.Equal(t, codes.Error, spans[0].Status().Code, tc.name)
		assert.Equal(t, err.Error(), spans[0].Status().Description, tc.name)
	}
}

func TestChaosResetAgent_ClearsOnlyThatAgent(t *testing.T) {
	rate := 1.0
	c := NewChaosInjector()
	c.SetGlobalPolicy(1, &rate)
	mk := func(tenant string) *types.AgentDefinition {
		a := edgeAgent("a", types.ScenarioResponse{})
		a.Metadata.TenantID = tenant
		a.Spec.Behavior.Chaos = &types.ChaosConfig{Connection: &types.ChaosConnectionConfig{Mode: "reset"}}
		return a
	}
	one, two := mk("t1"), mk("t2")
	for _, a := range []*types.AgentDefinition{one, two} {
		ce := AsChaosError(c.Before(context.Background(), a))
		require.NotNil(t, ce)
		assert.Equal(t, "reset", ce.Connection)
	}
	require.Len(t, c.globalCounts, 2)
	c.ResetAgent("t1", "a")
	assert.Len(t, c.globalCounts, 1)
	assert.Contains(t, c.globalCounts, chaosKey(two)+"\x00connection")
}

func TestChaosDefaultsForHandBuiltConfigs(t *testing.T) {
	c := &ChaosInjector{Now: time.Now, RandSrc: NewChaosInjector().RandSrc} // no maps, no Sleep hook
	a := edgeAgent("a", types.ScenarioResponse{})
	a.Spec.Behavior.Chaos = &types.ChaosConfig{
		Connection: &types.ChaosConnectionConfig{FailFirst: 1},
		RateLimit:  &types.ChaosRateLimitConfig{Requests: 1}, // no window: never limits
	}
	ce := AsChaosError(c.Before(context.Background(), a))
	require.NotNil(t, ce)
	assert.Equal(t, "empty", ce.Connection, "a blank mode must still be a connection fault")
	for range 3 {
		assert.NoError(t, c.Before(context.Background(), a))
	}

	a.Spec.Behavior.Chaos = &types.ChaosConfig{Latency: &types.ChaosLatencyConfig{MinMs: 20}}
	start := time.Now()
	c.After(context.Background(), a)
	assert.GreaterOrEqual(t, time.Since(start), 20*time.Millisecond, "a lone min_ms is a fixed delay")

	assert.Equal(t, "chaos: timeout after 2s", (&ChaosError{Timeout: true, RetryAfter: 2 * time.Second}).Error())
}

func TestPipelineRun_RejectsUnusableDefinitions(t *testing.T) {
	p := NewPipelineExecutor(edgeEngine(edgeAgent("a", types.ScenarioResponse{Content: "x"})))
	_, err := p.Run(nil, "hi", "")
	assert.ErrorContains(t, err, "nil pipeline")
	def := &types.PipelineDefinition{}
	_, err = p.Run(def, "hi", "")
	assert.ErrorContains(t, err, "no agents")
	def.Spec.Agents = []types.PipelineAgent{{ID: "n", Ref: "a"}}
	def.Spec.Topology = "ring"
	_, err = p.Run(def, "hi", "")
	assert.ErrorIs(t, err, ErrUnknownTopology)
	assert.Nil(t, (&PipelineResult{Nodes: []*NodeResult{{NodeID: "n"}}}).FinalResponse())
}

func TestToolProcessor_ErrorDetails(t *testing.T) {
	assert.Equal(t, "one", formatValidationErrors([]string{"one"}))
	assert.Equal(t, "multiple validation errors:\n  - one\n  - two", formatValidationErrors([]string{"one", "two"}))
	assert.False(t, shouldInjectError(0))
	assert.True(t, shouldInjectError(1))
	hits := 0
	for range 2000 {
		if shouldInjectError(0.5) {
			hits++
		}
	}
	assert.InDelta(t, 1000, hits, 300)

	// A rule that can never match is skipped rather than matching everything.
	got, terr := resolveToolResponse([]types.ToolResponseRule{{Response: "never"}, {IsDefault: true, Response: "fallback"}}, nil)
	assert.Nil(t, terr)
	assert.Equal(t, "fallback", got)

	// Several calls run concurrently; an unknown tool is reported without
	// losing its siblings' results.
	tools := []types.ToolDefinition{{Name: "f", Responses: []types.ToolResponseRule{{IsDefault: true, Response: "ok"}}}}
	calls := make([]types.ToolCallSpec, 12)
	for i := range calls {
		calls[i].Name = "f"
	}
	calls[7].Name = "ghost"
	results, err := NewToolCallProcessor().ProcessToolCalls(calls, tools)
	assert.ErrorIs(t, err, ErrToolNotFound)
	require.Len(t, results, len(calls))
	for i, r := range results {
		assert.Equal(t, i == 7, r.IsError, "result %d", i)
	}
}

func TestTemplateHelpers_Edges(t *testing.T) {
	today := time.Now().UTC()
	assert.Contains(t, []string{today.Add(48 * time.Hour).Format("2006-01-02"), time.Now().UTC().Add(48 * time.Hour).Format("2006-01-02")}, dateOffset(48, "hours"))
	assert.Equal(t, dateOffset(2, "days"), dateOffset(2, "fortnights"), "unknown units count days")
	assert.Equal(t, dateOffset(1, "day"), dateOffset(24*60, "Minutes"))
	assert.Equal(t, 10, randomInt(10, 5))
	assert.Equal(t, 1.5, randomFloat(1.5, 1.5))
	assert.Equal(t, "", randomChoice())
	assert.Len(t, randomString(maxRandomStringLen+1), maxRandomStringLen)
	assert.True(t, strings.HasPrefix(toJSON(func() {}), "0x"), "unmarshalable values render instead of failing")
	_, err := time.Parse(time.RFC3339, TemplateContext{}.Timestamp())
	assert.NoError(t, err)
}

func TestRegistry_SameNameAcrossTenants(t *testing.T) {
	reg := NewAgentRegistry()
	for _, tenant := range []string{"t2", "", "t1"} {
		a := edgeAgent("dup", types.ScenarioResponse{})
		a.Metadata.TenantID = tenant
		reg.RegisterWithSource(a, tenant+"dup.yaml")
	}
	reg.Register(edgeAgent("in-memory", types.ScenarioResponse{}))

	var owners []string
	for _, d := range reg.List() {
		owners = append(owners, d.Metadata.Name+"@"+d.Metadata.TenantID)
	}
	assert.Equal(t, []string{"dup@", "dup@t1", "dup@t2", "in-memory@"}, owners, "stable order")
	assert.Len(t, reg.Sources(), 3, "agents without a file are omitted")

	require.NoError(t, reg.Remove("dup"))
	assert.Empty(t, reg.Sources())
	assert.Equal(t, []string{"in-memory"}, reg.ListNames())
	assert.Error(t, reg.Remove("dup"))
}

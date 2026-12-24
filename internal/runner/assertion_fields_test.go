package runner

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mockagents/mockagents/internal/config"
	"github.com/mockagents/mockagents/internal/engine"
	"github.com/mockagents/mockagents/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// schemaAssertionTypes returns the assertion types the published schema lists.
func schemaAssertionTypes(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "schema", "mockagents-v1-testsuite.json"))
	require.NoError(t, err)
	type object struct {
		Properties map[string]json.RawMessage `json:"properties"`
		Items      json.RawMessage            `json:"items"`
		Enum       []string                   `json:"enum"`
	}
	raw := json.RawMessage(data)
	for _, key := range []string{"spec", "cases", "[]", "assertions", "[]", "type"} {
		var o object
		require.NoError(t, json.Unmarshal(raw, &o))
		if key == "[]" {
			raw = o.Items
		} else {
			raw = o.Properties[key]
		}
	}
	var o object
	require.NoError(t, json.Unmarshal(raw, &o))
	require.NotEmpty(t, o.Enum)
	return o.Enum
}

// The validator accepts a field on an assertion type exactly when the runner
// reads it: from a passing assertion, a wrong value in an accepted field makes
// it fail, and the same value in a rejected field changes nothing.
func TestAssertionFields_ValidatorMatchesRunner(t *testing.T) {
	count := func(n int) *int { return &n }
	order := types.ToolCallSpec{Name: "get_order", Arguments: map[string]any{"id": "A-100"}}
	failed := engine.ToolCallResult{ToolName: "get_order", IsError: true, Error: &types.ToolError{Code: "NOT_FOUND", Message: "no order"}}
	newContext := func() *evalContext {
		return &evalContext{
			final:       &engine.Response{Content: "Checking order A-100.", ScenarioName: "order"},
			toolCalls:   []types.ToolCallSpec{order},
			toolResults: []engine.ToolCallResult{failed},
			nodeSeq:     []string{"main"},
			latency:     500 * time.Millisecond,
			// A node unlike the run as a whole, for assertions that honour node_id.
			pr: &engine.PipelineResult{Nodes: []*engine.NodeResult{{NodeID: "other", Response: &engine.Response{
				Content: "Something else.", ScenarioName: "other", ToolCalls: []types.ToolCallSpec{{Name: "a"}, {Name: "b"}},
			}}}},
		}
	}

	passing := map[string]types.TestAssertion{
		types.AssertToolCall:         {Tool: "get_order", Args: map[string]any{"id": "A-100"}},
		types.AssertToolCallArgs:     {Tool: "get_order", Args: map[string]any{"id": "A-100"}},
		types.AssertNoToolCall:       {},
		types.AssertToolError:        {Tool: "get_order", Value: "NOT_FOUND"},
		types.AssertHandlesToolError: {Value: "A-100"},
		types.AssertResponseContains: {Value: "A-100"},
		types.AssertResponseMatches:  {Value: `A-\d+`},
		types.AssertScenarioMatched:  {Value: "order"},
		types.AssertRefusal:          {Value: "policy"},
		types.AssertLatencyMsLT:      {MaxMs: 1000},
		types.AssertToolCallCount:    {Count: count(1)},
		types.AssertToolCallSequence: {Sequence: []string{"get_order"}},
		types.AssertNodeSequence:     {Sequence: []string{"main"}},
	}
	wrong := map[string]func(*types.TestAssertion){
		"tool":      func(a *types.TestAssertion) { a.Tool = "no_such_tool" },
		"arguments": func(a *types.TestAssertion) { a.Args = map[string]any{"id": "Z-999"} },
		"value":     func(a *types.TestAssertion) { a.Value = "no such text" },
		"max_ms":    func(a *types.TestAssertion) { a.MaxMs = 1 },
		"count":     func(a *types.TestAssertion) { a.Count = count(0) },
		"sequence":  func(a *types.TestAssertion) { a.Sequence = []string{"no_such_name"} },
		"node_id":   func(a *types.TestAssertion) { a.NodeID = "other" },
	}

	for _, typ := range schemaAssertionTypes(t) {
		t.Run(typ, func(t *testing.T) {
			base, ok := passing[typ]
			require.True(t, ok, "add a passing assertion for this type")
			base.Type = typ
			ec := newContext()
			switch typ {
			case types.AssertNoToolCall:
				ec.toolCalls = nil
			case types.AssertRefusal:
				ec.final.Refusal = "against policy"
			}
			require.Empty(t, evaluateAssertion(base, ec))

			for field, spoil := range wrong {
				a := base
				spoil(&a)
				suite := suiteFor(types.TestTarget{Pipeline: "p"}, types.TestCase{
					Name:       "c",
					Steps:      []types.TestStep{{Role: "user", Content: "hi"}},
					Assertions: []types.TestAssertion{a},
				})
				suite.APIVersion, suite.Kind = types.AgentAPIVersion, types.TestSuiteKind
				errs := config.ValidateTestSuite(suite, "", nil)
				read := evaluateAssertion(a, ec) != ""
				if typ == types.AssertToolCallCount && field == "tool" {
					// Accepted before the runner reads it: #245 adds the count per tool.
					assert.Nil(t, errs, field)
					continue
				}
				assert.Equal(t, read, errs == nil, "field %s: runner reads it = %v, validator errors = %v", field, read, errs)
			}
		})
	}
}

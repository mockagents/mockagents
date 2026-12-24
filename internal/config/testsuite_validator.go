package config

import (
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/mockagents/mockagents/internal/types"
	"gopkg.in/yaml.v3"
)

// ValidateTestSuite runs rule-based validation against a
// TestSuiteDefinition. Mirrors the shape of ValidatePipeline and the
// agent Validator.Validate so `mockagents validate` and the GUI
// editor can run every document kind through the same plumbing.
// Returns nil on success.
//
// Rules:
//   - apiVersion required and equal to mockagents/v1
//   - kind required and equal to TestSuite
//   - metadata.name required, kebab-case, ≤63 chars
//   - exactly one of spec.target.agent / spec.target.pipeline
//   - spec.cases non-empty
//   - every case has a name and at least one step
//   - every step has content; role is optional (empty = user) and, when
//     set, one of user | assistant | system
//   - every assertion has a known type, the right fields for that
//     type, no field that type ignores, and valid max_ms (> 0) when
//     type is latency_ms_lt
func ValidateTestSuite(def *types.TestSuiteDefinition, filePath string, node *yaml.Node) *ValidationErrorList {
	ctx := &validationContext{file: filePath, node: node}
	ctx.errors = append(ctx.errors, unknownFieldErrors(filePath, node, def)...)

	if def.APIVersion == "" {
		ctx.addError("apiVersion", "required field missing",
			fmt.Sprintf("Add apiVersion: %s", types.AgentAPIVersion))
	} else if def.APIVersion != types.AgentAPIVersion {
		ctx.addError("apiVersion",
			fmt.Sprintf("unsupported version %q", def.APIVersion),
			fmt.Sprintf("Use apiVersion: %s", types.AgentAPIVersion))
	}
	if def.Kind == "" {
		ctx.addError("kind", "required field missing",
			fmt.Sprintf("Add kind: %s", types.TestSuiteKind))
	} else if def.Kind != types.TestSuiteKind {
		ctx.addError("kind",
			fmt.Sprintf("unsupported kind %q", def.Kind),
			fmt.Sprintf("Use kind: %s", types.TestSuiteKind))
	}
	validateMetadataName(ctx, def.Metadata.Name, "metadata.name", "test-suite")
	validateTestSuiteTarget(ctx, def)
	validateTestSuiteCases(ctx, def)

	if len(ctx.errors) == 0 {
		return nil
	}
	return &ValidationErrorList{Errors: ctx.errors}
}

// validateMetadataName is shared across the Pipeline/TestSuite/
// MCPServer validators. The agent validator has its own copy that
// predates the shared helper and stays in place for zero-churn.
func validateMetadataName(ctx *validationContext, name, field, suggestionSuffix string) {
	if name == "" {
		ctx.addError(field, "required field missing",
			fmt.Sprintf("Add a kebab-case name, e.g. %s: my-%s", field, suggestionSuffix))
		return
	}
	if len(name) > 63 {
		ctx.addError(field,
			fmt.Sprintf("name exceeds 63 characters (got %d)", len(name)),
			"Shorten the name to 63 characters or fewer.")
	}
	if !metadataNameRe.MatchString(name) {
		ctx.addError(field,
			fmt.Sprintf("invalid name %q: must be lowercase kebab-case", name),
			"Use lowercase letters, numbers, and hyphens only.")
	}
}

func validateTestSuiteTarget(ctx *validationContext, def *types.TestSuiteDefinition) {
	agent := def.Spec.Target.Agent
	pipeline := def.Spec.Target.Pipeline
	if agent == "" && pipeline == "" {
		ctx.addError("spec.target", "test suite has no target",
			"Set exactly one of spec.target.agent or spec.target.pipeline.")
		return
	}
	if agent != "" && pipeline != "" {
		ctx.addError("spec.target",
			"test suite has both agent and pipeline target",
			"Remove one of spec.target.agent or spec.target.pipeline — exactly one is allowed.")
	}
}

func validateTestSuiteCases(ctx *validationContext, def *types.TestSuiteDefinition) {
	if len(def.Spec.Cases) == 0 {
		ctx.addError("spec.cases", "test suite declares no cases",
			"Add at least one entry under spec.cases with a name and at least one step.")
		return
	}
	seenNames := make(map[string]int, len(def.Spec.Cases))
	for i, c := range def.Spec.Cases {
		field := fmt.Sprintf("spec.cases[%d]", i)
		if c.Name == "" {
			ctx.addError(field+".name", "required field missing",
				"Every test case needs a name (unique within the suite).")
		} else if prev, dup := seenNames[c.Name]; dup {
			ctx.addError(field+".name",
				fmt.Sprintf("duplicate case name %q (first seen at spec.cases[%d])", c.Name, prev),
				"Each case name must be unique within a test suite.")
		} else {
			seenNames[c.Name] = i
		}
		if len(c.Steps) == 0 {
			ctx.addError(field+".steps", "case has no steps",
				"Add at least one step with content (and optionally a role).")
		} else {
			for j, s := range c.Steps {
				stepField := fmt.Sprintf("%s.steps[%d]", field, j)
				// role is optional (empty = user, as the runner replays it) but,
				// when set, must be one of the schema's enum values: the runner
				// silently skips any other role, dropping the step.
				switch s.Role {
				case "", "user", "assistant", "system":
				default:
					ctx.addError(stepField+".role",
						fmt.Sprintf("unknown step role %q", s.Role),
						"Set role to user, assistant, or system (or omit it for user).")
				}
				if s.Content == "" {
					ctx.addError(stepField+".content", "required field missing",
						"Give the step a non-empty content string.")
				}
			}
		}
		// A case with no assertions can only pass: the runner reports PASS
		// for any response, so a misplaced or misspelled assertions block
		// turned a test into a green no-op. Require at least one.
		if len(c.Assertions) == 0 {
			ctx.addError(field+".assertions", "case has no assertions",
				"Add at least one assertion (for example response_contains); a case without one passes no matter what the target returns.")
		}
		for j, a := range c.Assertions {
			validateTestAssertion(ctx, fmt.Sprintf("%s.assertions[%d]", field, j), &a)
		}
	}
}

func validateTestAssertion(ctx *validationContext, field string, a *types.TestAssertion) {
	if a.Type == "" {
		ctx.addError(field+".type", "required field missing",
			"Set type to one of: "+assertionTypeList+".")
		return
	}
	rejectIgnoredAssertionFields(ctx, field, a)
	switch a.Type {
	case types.AssertToolCall:
		if a.Tool == "" {
			ctx.addError(field+".tool", "tool_call assertion missing tool name",
				"Set assertions[].tool to the name of an expected tool call.")
		}
	case types.AssertToolCallArgs:
		if a.Tool == "" {
			ctx.addError(field+".tool", "tool_call_args assertion missing tool name",
				"Set assertions[].tool to the name of the tool whose arguments you assert.")
		}
		if len(a.Args) == 0 {
			ctx.addError(field+".arguments", "tool_call_args assertion missing arguments",
				"Set assertions[].arguments to the (possibly dotted-path) argument values to match.")
		}
	case types.AssertResponseContains:
		if a.Value == "" {
			ctx.addError(field+".value", "response_contains assertion missing value",
				"Set assertions[].value to the substring the response must contain.")
		}
	case types.AssertResponseMatches:
		if a.Value == "" {
			ctx.addError(field+".value", "response_matches assertion missing value",
				"Set assertions[].value to the regular expression the response must match.")
		} else if _, err := regexp.Compile(a.Value); err != nil {
			ctx.addError(field+".value",
				fmt.Sprintf("response_matches value is not a valid regular expression: %v", err),
				"Fix the regular expression in assertions[].value.")
		}
	case types.AssertScenarioMatched:
		if a.Value == "" {
			ctx.addError(field+".value", "scenario_matched assertion missing scenario name",
				"Set assertions[].value to the scenario name that must have fired.")
		}
	case types.AssertLatencyMsLT:
		if a.MaxMs <= 0 {
			ctx.addError(field+".max_ms", "latency_ms_lt assertion needs a positive max_ms",
				"Set assertions[].max_ms to the latency budget in milliseconds.")
		}
	case types.AssertToolCallCount:
		if a.Count == nil {
			ctx.addError(field+".count", "tool_call_count assertion missing count",
				"Set assertions[].count to the exact number of tool calls expected (0 for none); add tool to count only the calls to that tool.")
		} else if *a.Count < 0 {
			ctx.addError(field+".count", "tool_call_count count must not be negative",
				"Set assertions[].count to a non-negative integer.")
		}
	case types.AssertToolCallSequence, types.AssertNodeSequence:
		if len(a.Sequence) == 0 {
			ctx.addError(field+".sequence",
				fmt.Sprintf("%s assertion missing sequence", a.Type),
				"Set assertions[].sequence to the ordered list of expected names/ids.")
		}
	case types.AssertNoToolCall, types.AssertRefusal, types.AssertToolError, types.AssertHandlesToolError:
		// no required fields (tool_error's optional `tool`/`value` and refusal's /
		// handles_tool_error's optional `value` only narrow the match)
	default:
		ctx.addError(field+".type",
			fmt.Sprintf("unknown assertion type %q", a.Type),
			"Supported types: "+assertionTypeList+".")
	}
}

// assertionFields lists the fields each assertion type accepts, required or
// optional: those that evaluateAssertion (internal/runner) reads for it. A type
// that gains a field must gain it here and in the per-type rules of
// schema/mockagents-v1-testsuite.json. One entry is ahead of the runner: tool on
// tool_call_count, which #245 makes count the calls to that tool.
var assertionFields = map[string][]string{
	types.AssertToolCall:         {"tool", "arguments", "node_id"},
	types.AssertToolCallArgs:     {"tool", "arguments", "node_id"},
	types.AssertNoToolCall:       {"node_id"},
	types.AssertToolError:        {"tool", "value"},
	types.AssertHandlesToolError: {"value"},
	types.AssertResponseContains: {"value", "node_id"},
	types.AssertResponseMatches:  {"value", "node_id"},
	types.AssertScenarioMatched:  {"value", "node_id"},
	types.AssertRefusal:          {"value", "node_id"},
	types.AssertLatencyMsLT:      {"max_ms"},
	types.AssertToolCallCount:    {"tool", "count", "node_id"},
	types.AssertToolCallSequence: {"sequence", "node_id"},
	types.AssertNodeSequence:     {"sequence"},
}

// rejectIgnoredAssertionFields reports every field that is set on the assertion
// but not accepted by its type. The runner ignores such a field, so the assertion
// could pass without checking what its author wrote down.
//
// A field is set when its Go value is non-zero (which covers `count: 0` and
// `sequence: []`, a non-nil pointer and slice) or its key is written in the
// document (which covers `value: ""` and `max_ms: 0`).
func rejectIgnoredAssertionFields(ctx *validationContext, field string, a *types.TestAssertion) {
	reads, known := assertionFields[a.Type]
	if !known {
		return // the unknown type is reported on its own
	}
	v := reflect.ValueOf(a).Elem()
	for i := range v.NumField() {
		name, _, _ := strings.Cut(v.Type().Field(i).Tag.Get("yaml"), ",")
		if name == "type" || slices.Contains(reads, name) {
			continue
		}
		path := field + "." + name
		if v.Field(i).IsZero() && NodeAt(ctx.node, path) == nil {
			continue
		}
		suggestion := fmt.Sprintf("Remove %s; besides type, %s accepts only: %s.",
			name, a.Type, strings.Join(reads, ", "))
		if name == "node_id" {
			suggestion = "Remove node_id; this assertion reads the whole-run aggregate, not a single node."
		}
		ctx.addError(path, fmt.Sprintf("%s is not supported on %q", name, a.Type), suggestion)
	}
}

// assertionTypeList is the human-readable roster of supported assertion types,
// kept in one place so the "required"/"unknown" hints stay in sync.
const assertionTypeList = "tool_call, tool_call_args, no_tool_call, tool_error, " +
	"handles_tool_error, response_contains, response_matches, scenario_matched, " +
	"refusal, latency_ms_lt, tool_call_count, tool_call_sequence, node_sequence"

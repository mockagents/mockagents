package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mockagents/mockagents/internal/types"
	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

// assertionCases is written out by hand, not derived from assertionFields, so
// that an edit to that table has to be made here on purpose too. valid is the
// smallest valid assertion of the type; reads are the fields the type accepts.
var assertionCases = []struct {
	typ, valid string
	reads      []string
}{
	{"tool_call", "tool: t", []string{"tool", "arguments", "node_id"}},
	{"tool_call_args", "tool: t, arguments: {a: 1}", []string{"tool", "arguments", "node_id"}},
	{"no_tool_call", "", []string{"node_id"}},
	{"tool_error", "", []string{"tool", "value"}},
	{"handles_tool_error", "", []string{"value"}},
	{"response_contains", "value: v", []string{"value", "node_id"}},
	{"response_matches", "value: v", []string{"value", "node_id"}},
	{"scenario_matched", "value: v", []string{"value", "node_id"}},
	{"refusal", "", []string{"value", "node_id"}},
	{"latency_ms_lt", "max_ms: 5", []string{"max_ms"}},
	{"tool_call_count", "count: 1", []string{"tool", "count", "node_id"}},
	{"tool_call_sequence", "sequence: [t]", []string{"sequence", "node_id"}},
	{"node_sequence", "sequence: [n]", []string{"sequence"}},
}

// assertionFieldValues holds, for every field but type, a meaningful value and
// then the zero values an author can still write down on purpose.
var assertionFieldValues = map[string][]string{
	"tool":      {"t", `""`},
	"arguments": {"{a: 1}", "{}"},
	"value":     {"v", `""`},
	"max_ms":    {"5", "0"},
	"count":     {"1", "0"},
	"sequence":  {"[t]", "[]"},
	"node_id":   {"n", `""`},
}

func suiteWithAssertion(t *testing.T, assertion string) (*types.TestSuiteDefinition, *yaml.Node) {
	t.Helper()
	return decodeTestSuiteYAML(t, `apiVersion: mockagents/v1
kind: TestSuite
metadata: {name: x}
spec:
  target: {pipeline: p}
  cases:
    - name: c
      steps: [{role: user, content: hi}]
      assertions:
        - `+assertion+"\n")
}

func testSuiteSchema(t *testing.T) *jsonschema.Schema {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "schema", "mockagents-v1-testsuite.json"))
	require.NoError(t, err)
	var doc any
	require.NoError(t, json.Unmarshal(data, &doc))
	c := jsonschema.NewCompiler()
	require.NoError(t, c.AddResource("testsuite.json", doc))
	s, err := c.Compile("testsuite.json")
	require.NoError(t, err)
	return s
}

func schemaError(t *testing.T, s *jsonschema.Schema, node *yaml.Node) error {
	t.Helper()
	var v any
	require.NoError(t, node.Decode(&v))
	return s.Validate(v)
}

// Every assertion type rejects every field it does not read, in the validator
// and in the published schema alike. Before, only node_id was checked: a field
// of another type was dropped, and the assertion passed without checking it.
func TestValidateTestSuite_IgnoredAssertionFields(t *testing.T) {
	schema := testSuiteSchema(t)
	for _, tc := range assertionCases {
		t.Run(tc.typ, func(t *testing.T) {
			base := "{type: " + tc.typ
			if tc.valid != "" {
				base += ", " + tc.valid
			}
			def, node := suiteWithAssertion(t, base+"}")
			assert.Nil(t, ValidateTestSuite(def, "", node), base)
			assert.NoError(t, schemaError(t, schema, node), base)

			for name, values := range assertionFieldValues {
				if strings.Contains(tc.valid, name+": ") {
					continue // part of the valid assertion
				}
				for i, value := range values {
					doc := fmt.Sprintf("%s, %s: %s}", base, name, value)
					def, node := suiteWithAssertion(t, doc)
					errs := ValidateTestSuite(def, "f.yaml", node)
					schemaErr := schemaError(t, schema, node)
					if slices.Contains(tc.reads, name) {
						if i == 0 {
							assert.Nil(t, errs, doc)
							assert.NoError(t, schemaErr, doc)
						}
						continue
					}
					assert.Error(t, schemaErr, "schema accepts %s", doc)
					if !assert.NotNil(t, errs, "validator accepts %s", doc) {
						continue
					}
					require.Len(t, errs.Errors, 1, doc)
					e := errs.Errors[0]
					assert.Equal(t, "spec.cases[0].assertions[0]."+name, e.Field, doc)
					assert.Equal(t, fmt.Sprintf("%s is not supported on %q", name, tc.typ), e.Message)
					assert.Contains(t, e.Suggestion, "Remove "+name)
					assert.Equal(t, 10, e.Line, doc)
				}
			}
		})
	}
}

// The table, the schema enum and the hint shown for an unknown type name the
// same assertion types, so a new type cannot skip the check above.
func TestAssertionTypes_Agree(t *testing.T) {
	want := make([]string, 0, len(assertionCases))
	for _, tc := range assertionCases {
		want = append(want, tc.typ)
		assert.ElementsMatch(t, tc.reads, assertionFields[tc.typ], tc.typ)
	}
	assert.Len(t, assertionFields, len(want))
	assert.ElementsMatch(t, want, strings.Split(assertionTypeList, ", "))

	data, err := os.ReadFile(filepath.Join("..", "..", "schema", "mockagents-v1-testsuite.json"))
	require.NoError(t, err)
	var doc map[string]any
	require.NoError(t, json.Unmarshal(data, &doc))
	props := walk(t, doc, "properties", "spec", "properties", "cases", "items",
		"properties", "assertions", "items", "properties")
	assert.ElementsMatch(t, want, enumOf(t, walk(t, props, "type")))
	assert.Len(t, props, len(assertionFieldValues)+1, "assertionFieldValues misses a field")
}

// The assertions from the bug report, plus the forms that carry no source
// position: a field merged in through an anchor, and a definition without a node.
func TestValidateTestSuite_IgnoredAssertionFieldForms(t *testing.T) {
	for doc, message := range map[string]string{
		"{type: tool_call_count, tool: get_weather, arguments: {city: Paris}, count: 1}": `arguments is not supported on "tool_call_count"`,
		"{type: tool_call_sequence, tool: no_such_tool, sequence: [get_weather]}":        `tool is not supported on "tool_call_sequence"`,
		"{type: no_tool_call, <<: {count: 0}}":                                           `count is not supported on "no_tool_call"`,
	} {
		def, node := suiteWithAssertion(t, doc)
		errs := ValidateTestSuite(def, "", node)
		require.NotNil(t, errs, doc)
		require.Len(t, errs.Errors, 1, doc)
		assert.Equal(t, message, errs.Errors[0].Message)

		errs = ValidateTestSuite(def, "", nil)
		require.NotNil(t, errs, "without a node: %s", doc)
		require.Len(t, errs.Errors, 1, doc)
		assert.Equal(t, message, errs.Errors[0].Message)
	}

	// An unknown type has no field list to check against, so it is reported once.
	def, node := suiteWithAssertion(t, "{type: tool_cal, tool: t, count: 1}")
	errs := ValidateTestSuite(def, "", node)
	require.NotNil(t, errs)
	require.Len(t, errs.Errors, 1)
	assert.Contains(t, errs.Errors[0].Message, "unknown assertion type")
}

// Every suite in the repository that users copy from passes both checks.
func TestShippedTestSuitesAreValid(t *testing.T) {
	schema := testSuiteSchema(t)
	root := filepath.Join("..", "..")
	for _, pattern := range []string{
		"examples/*suite*.yaml",
		"internal/cli/templates/*/tests/*.yaml",
		"demo/agent-playground/mock-tests/*.yaml",
	} {
		files, err := filepath.Glob(filepath.Join(root, filepath.FromSlash(pattern)))
		require.NoError(t, err)
		require.NotEmpty(t, files, pattern)
		for _, file := range files {
			data, err := os.ReadFile(file)
			require.NoError(t, err)
			def, node := decodeTestSuiteYAML(t, string(data))
			require.Equal(t, types.TestSuiteKind, def.Kind, file)
			assert.Nil(t, ValidateTestSuite(def, file, node), file)
			assert.NoError(t, schemaError(t, schema, node), file)
		}
	}
}

package config

import (
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/mockagents/mockagents/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

// validDocs holds one minimal valid document of every kind. The mutation tests
// below break exactly one thing at a time, so an error proves that check works
// and not that the fixture was broken to begin with.
var validDocs = map[string]string{
	"Agent": `
apiVersion: mockagents/v1
kind: Agent
metadata: {name: an-agent}
spec:
  protocol: openai-chat-completions
  model: gpt-4o
  behavior: {scenarios: [{name: default, match: {}, response: {content: hi}}]}
`,
	"Pipeline": `
apiVersion: mockagents/v1
kind: Pipeline
metadata: {name: a-pipeline}
spec:
  topology: graph
  agents: [{id: a, ref: an-agent}, {id: b, ref: an-agent}, {id: c, ref: an-agent}]
  edges: [{from: a, to: b}, {from: b, to: c}]
`,
	"TestSuite": `
apiVersion: mockagents/v1
kind: TestSuite
metadata: {name: a-suite}
spec:
  target: {agent: an-agent}
  cases:
    - name: one
      steps: [{role: user, content: hi}]
      assertions: [{type: response_contains, value: hi}]
`,
	"MCPServer": `
apiVersion: mockagents/v1
kind: MCPServer
metadata: {name: an-mcp}
spec:
  faults: {rate: 0.5, operation_rates: {tools/call: 1}, fixture_rates: {echo: 1}, sequence_rates: {1: 1}}
  tools: [{name: echo, responses: [{default: true, content: [{type: text, text: ok}]}]}]
  prompts:
    - name: greet
      arguments: [{name: who}]
      messages: [{role: user, content: {type: text, text: hi}}]
`,
	"A2AServer": `
apiVersion: mockagents/v1
kind: A2AServer
metadata: {name: an-a2a}
spec:
  faults: {rate: 0.5, operation_rates: {message/send: 1}, fixture_rates: {f: 1}, sequence_rates: {1: 1}}
  card: {name: card, skills: [{id: s}]}
  responses: [{match: hi, state: completed}, {default: true}]
`,
	"VectorCollection": `
apiVersion: mockagents/v1
kind: VectorCollection
metadata: {name: a-vector}
spec:
  dimension: 2
  metric: cosine
  faults: {operation_rates: {/collections: 1}, partial_results: {max_results: 1}}
  points: [{id: 1, vector: [1, 0]}, {id: "1", vector: [0, 1]}]
`,
	"SearchService": `
apiVersion: mockagents/v1
kind: SearchService
metadata: {name: a-search}
spec:
  provider: tavily
  faults: {partial_results: {max_results: 1}}
  scenarios:
    - name: docs
      match: {query_contains: mock}
      response: {results: [{title: t, url: "https://example.com/a", content: c, score: 0.5, published_date: "2026-01-01"}]}
    - name: rest
      match: {default: true}
`,
}

type unset struct{}

// mutate returns the valid document of kind with the value at a dotted path
// replaced (or removed, for unset{}). Integer segments index into lists.
func mutate(t *testing.T, kind, path string, value any) []byte {
	t.Helper()
	var doc map[string]any
	require.NoError(t, yaml.Unmarshal([]byte(validDocs[kind]), &doc))
	segs := strings.Split(path, ".")
	var cur any = doc
	for i, seg := range segs {
		last := i == len(segs)-1
		switch node := cur.(type) {
		case map[string]any:
			if !last {
				require.Contains(t, node, seg, path)
				cur = node[seg]
			} else if _, drop := value.(unset); drop {
				delete(node, seg)
			} else {
				node[seg] = value
			}
		case []any:
			n, err := strconv.Atoi(seg)
			require.NoError(t, err, path)
			if last {
				node[n] = value
			}
			cur = node[n]
		default:
			t.Fatalf("%s: cannot descend into %T at %q", path, cur, seg)
		}
	}
	out, err := yaml.Marshal(doc)
	require.NoError(t, err)
	return out
}

func TestValidateBytes_BaselineDocumentsAreValid(t *testing.T) {
	for kind, src := range validDocs {
		r := ValidateBytes([]byte(src))
		assert.Equal(t, kind, r.Kind)
		assert.Empty(t, r.Errors, kind)
	}
}

func TestValidateBytes_SingleFieldMutations(t *testing.T) {
	type m = map[string]any
	type l = []any
	long := strings.Repeat("a", 64)
	for _, tc := range []struct {
		kind, path string
		value      any
		field      string // expected ValidationError.Field
		message    string // substring of its message
	}{
		{"Pipeline", "metadata.name", long, "metadata.name", "exceeds 63"},
		{"Pipeline", "metadata.name", "Bad_Name", "metadata.name", "kebab-case"},
		{"Pipeline", "spec.agents.1.id", unset{}, "spec.agents[1].id", "missing"},
		{"Pipeline", "spec.agents.1.ref", unset{}, "spec.agents[1].ref", "missing"},
		{"Pipeline", "spec.edges.0.from", unset{}, "spec.edges[0].from", "missing"},
		{"Pipeline", "spec.edges.0.from", "ghost", "spec.edges[0].from", "unknown node"},
		{"Pipeline", "spec.edges.0.to", unset{}, "spec.edges[0].to", "missing"},
		{"Pipeline", "spec.edges.0.to", "ghost", "spec.edges[0].to", "unknown node"},

		{"TestSuite", "metadata.name", unset{}, "metadata.name", "missing"},
		{"TestSuite", "metadata.name", long, "metadata.name", "exceeds 63"},
		{"TestSuite", "spec.cases.0.name", unset{}, "spec.cases[0].name", "missing"},
		{"TestSuite", "spec.cases.0.steps.0.content", unset{}, "spec.cases[0].steps[0].content", "missing"},
		{"TestSuite", "spec.cases.0.assertions.0", m{"value": "x"}, "spec.cases[0].assertions[0].type", "missing"},
		{"TestSuite", "spec.cases.0.assertions.0", m{"type": "response_matches"}, "spec.cases[0].assertions[0].value", "missing"},
		{"TestSuite", "spec.cases.0.assertions.0", m{"type": "response_matches", "value": "("}, "spec.cases[0].assertions[0].value", "regular expression"},
		{"TestSuite", "spec.cases.0.assertions.0", m{"type": "tool_call_count", "count": -1}, "spec.cases[0].assertions[0].count", "negative"},

		{"MCPServer", "spec.faults.operation_rates", m{"": 0.5}, "spec.faults.operation_rates", "non-empty"},
		{"MCPServer", "spec.faults.fixture_rates", m{"echo": 1.5}, "spec.faults.fixture_rates", "between 0 and 1"},
		{"MCPServer", "spec.faults.sequence_rates", map[int]any{0: 1}, "spec.faults.sequence_rates", "start at 1"},
		{"MCPServer", "spec.tools.0.name", unset{}, "spec.tools[0].name", "missing"},
		{"MCPServer", "spec.prompts.0.name", unset{}, "spec.prompts[0].name", "missing"},
		{"MCPServer", "spec.prompts.0.arguments.0", m{"required": true}, "spec.prompts[0].arguments[0].name", "missing"},
		{"MCPServer", "spec.prompts.0.messages.0.role", unset{}, "spec.prompts[0].messages[0].role", "missing"},
		{"MCPServer", "spec.prompts.0.messages.0.role", "system", "spec.prompts[0].messages[0].role", "invalid role"},
		{"MCPServer", "spec.prompts.0.messages.0.content", m{"text": "x"}, "spec.prompts[0].messages[0].content.type", "missing"},
		{"MCPServer", "spec.prompts.0.messages.0.content", m{"type": "resource", "text": "x"}, "spec.prompts[0].messages[0].content.uri", "no URI"},

		{"A2AServer", "spec.faults.operation_rates", m{"message/send": -0.1}, "spec.faults.operation_rates", "between 0 and 1"},
		{"A2AServer", "spec.faults.fixture_rates", m{"": 1}, "spec.faults.fixture_rates", "non-empty"},
		{"A2AServer", "spec.faults.sequence_rates", map[int]any{1: 2}, "spec.faults.sequence_rates", "between 0 and 1"},

		{"VectorCollection", "metadata.name", "Bad Name", "metadata.name", "kebab-case"},
		{"VectorCollection", "spec.dimension", 0, "spec.dimension", "dimension must be"},
		{"VectorCollection", "spec.metric", "manhattan", "spec.metric", "unsupported metric"},
		{"VectorCollection", "spec.points.0.id", "", "spec.points.0.id", "must not be empty"},
		{"VectorCollection", "spec.points.0.id", -1, "spec.points.0.id", "non-negative"},
		{"VectorCollection", "spec.points.0.id", 1.5, "spec.points.0.id", "non-negative integer"},
		{"VectorCollection", "spec.points.0.id", true, "spec.points.0.id", "string or"},
		{"VectorCollection", "spec.points.0.id", "1", "spec.points.1.id", "duplicate"},
		{"VectorCollection", "spec.points.0.vector", l{1}, "spec.points.0.vector", "dimension mismatch"},
		{"VectorCollection", "spec.points.0.vector", l{1, math.Inf(1)}, "spec.points.0.vector", "finite"},
		{"VectorCollection", "spec.faults.partial_results.max_results", -1, "spec.faults.partial_results.max_results", "between"},

		{"SearchService", "metadata.name", unset{}, "metadata.name", "kebab-case"},
		{"SearchService", "spec.provider", "bing", "spec.provider", "unsupported provider"},
		{"SearchService", "spec.provider", "cohere-rerank", "spec.scenarios", "only supported by"},
		{"SearchService", "spec.faults.partial_results.max_results", 21, "spec.faults.partial_results.max_results", "between"},
		{"SearchService", "spec.scenarios.0.name", " ", "spec.scenarios.0.name", "required"},
		{"SearchService", "spec.scenarios.0.match", m{}, "spec.scenarios.0.match", "exactly one"},
		{"SearchService", "spec.scenarios.0.match", m{"query_contains": "a", "query_regex": "b"}, "spec.scenarios.0.match", "exactly one"},
		{"SearchService", "spec.scenarios.0.match", m{"default": true}, "spec.scenarios", "at most one default"},
		{"SearchService", "spec.scenarios.0.response.results.0.title", " ", "spec.scenarios.0.response.results.0", "title and url"},
		{"SearchService", "spec.scenarios.0.response.results.0.url", "/relative", "spec.scenarios.0.response.results.0.url", "absolute"},
		{"SearchService", "spec.scenarios.0.response.results.0.url", "ftp://example.com/a", "spec.scenarios.0.response.results.0.url", "http or https"},
		{"SearchService", "spec.scenarios.0.response.results.0.score", 1.1, "spec.scenarios.0.response.results.0.score", "between 0 and 1"},
	} {
		r := ValidateBytes(mutate(t, tc.kind, tc.path, tc.value))
		assertFieldError(t, r.Errors, tc.field, tc.message, tc.kind+" "+tc.path)
	}
}

func assertFieldError(t *testing.T, errs []*ValidationError, field, message, label string) {
	t.Helper()
	for _, e := range errs {
		if e.Field == field && strings.Contains(e.Message, message) {
			return
		}
	}
	assert.Failf(t, "missing error", "%s: want %s: …%s…, got %v", label, field, message, errs)
}

func TestValidateBytes_HeaderFieldsForEveryKind(t *testing.T) {
	for kind := range validDocs {
		for _, v := range []any{unset{}, "mockagents/v99"} {
			r := ValidateBytes(mutate(t, kind, "apiVersion", v))
			assertFieldError(t, r.Errors, "apiVersion", "", kind)
		}
		// A value of the wrong shape is a decode error with a line, not a panic
		// and not a silently empty document.
		r := ValidateBytes(mutate(t, kind, "spec", "not a mapping"))
		require.Len(t, r.Errors, 1, kind)
		assert.Equal(t, "document", r.Errors[0].Field)
		assert.Positive(t, r.Errors[0].Line, kind)
	}
}

// The typed validators re-check the kind for callers that build definitions in
// code instead of going through the kind dispatch.
func TestValidators_RejectForeignKind(t *testing.T) {
	validate := map[string]func(kind string) *ValidationErrorList{
		"Pipeline": func(k string) *ValidationErrorList {
			return ValidatePipeline(&types.PipelineDefinition{Kind: k}, "f", nil)
		},
		"TestSuite": func(k string) *ValidationErrorList {
			return ValidateTestSuite(&types.TestSuiteDefinition{Kind: k}, "f", nil)
		},
		"MCPServer": func(k string) *ValidationErrorList {
			return ValidateMCPServer(&types.MCPServerDefinition{Kind: k}, "f", nil)
		},
		"A2AServer": func(k string) *ValidationErrorList {
			return ValidateA2AServer(&types.A2AServerDefinition{Kind: k}, "f", nil)
		},
		"VectorCollection": func(k string) *ValidationErrorList {
			return ValidateVectorCollection(&types.VectorCollectionDefinition{Kind: k}, "f", nil)
		},
		"SearchService": func(k string) *ValidationErrorList {
			return ValidateSearchService(&types.SearchServiceDefinition{Kind: k}, "f", nil)
		},
	}
	for kind, fn := range validate {
		assertFieldError(t, fn("Agent").Errors, "kind", "unsupported kind", kind)
		assertFieldError(t, fn("").Errors, "kind", "", kind)
		for _, e := range fn(kind).Errors {
			assert.NotEqual(t, "kind", e.Field, kind)
		}
	}
}

func TestVectorPointKey(t *testing.T) {
	for _, tc := range []struct {
		in   any
		want string
	}{
		{"1", "s:1"}, {1, "n:1"}, {int64(1), "n:1"}, {uint64(1), "n:1"}, {float64(1), "n:1"},
	} {
		got, err := VectorPointKey(tc.in)
		require.NoError(t, err)
		assert.Equal(t, tc.want, got, "%T", tc.in)
	}
	for _, in := range []any{"", -1, int64(-1), -1.0, 1.5, 1e300, nil, []any{}} {
		_, err := VectorPointKey(in)
		assert.Error(t, err, "%T %v", in, in)
	}
}

// --- loaders ---

func writeDoc(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	require.NoError(t, os.WriteFile(p, []byte(content), 0o600))
	return p
}

func TestTypedLoaders(t *testing.T) {
	loaders := map[string]func(string) (name, file string, err error){
		"Agent": func(p string) (string, string, error) {
			r, err := LoadFile(p)
			if err != nil {
				return "", "", err
			}
			return r.Definition.Metadata.Name, r.FilePath, nil
		},
		"Pipeline": func(p string) (string, string, error) {
			r, err := LoadPipelineFile(p)
			if err != nil {
				return "", "", err
			}
			return r.Definition.Metadata.Name, r.FilePath, nil
		},
		"TestSuite": func(p string) (string, string, error) {
			r, err := LoadTestSuiteFile(p)
			if err != nil {
				return "", "", err
			}
			return r.Definition.Metadata.Name, r.FilePath, nil
		},
		"MCPServer": func(p string) (string, string, error) {
			r, err := LoadMCPServerFile(p)
			if err != nil {
				return "", "", err
			}
			return r.Definition.Metadata.Name, r.FilePath, nil
		},
		"A2AServer": func(p string) (string, string, error) {
			r, err := LoadA2AServerFile(p)
			if err != nil {
				return "", "", err
			}
			return r.Definition.Metadata.Name, r.FilePath, nil
		},
		"VectorCollection": func(p string) (string, string, error) {
			r, err := LoadVectorCollectionFile(p)
			if err != nil {
				return "", "", err
			}
			return r.Definition.Metadata.Name, r.FilePath, nil
		},
		"SearchService": func(p string) (string, string, error) {
			r, err := LoadSearchServiceFile(p)
			if err != nil {
				return "", "", err
			}
			return r.Definition.Metadata.Name, r.FilePath, nil
		},
	}
	require.Len(t, loaders, len(documentKinds), "every document kind needs a loader")
	dir := t.TempDir()
	for kind, load := range loaders {
		good := writeDoc(t, dir, kind+".yaml", validDocs[kind])
		name, file, err := load(good)
		require.NoError(t, err, kind)
		assert.Contains(t, validDocs[kind], "name: "+name)
		assert.Equal(t, good, file)

		foreign := "Pipeline"
		if kind == foreign {
			foreign = "Agent"
		}
		_, _, err = load(writeDoc(t, dir, "foreign.yaml", validDocs[foreign]))
		assert.ErrorContains(t, err, `kind "`+foreign+`" is not`, kind)

		var pe *ParseError
		_, _, err = load(writeDoc(t, dir, "shape.yaml", "kind: "+kind+"\nspec: nope\n"))
		require.ErrorAs(t, err, &pe, kind)
		assert.Equal(t, filepath.Join(dir, "shape.yaml"), pe.File)

		_, _, err = load(filepath.Join(dir, "missing.yaml"))
		assert.ErrorIs(t, err, os.ErrNotExist, kind)
	}
}

func TestLoadAllDocuments_KeepsGoodFilesWhenOthersFail(t *testing.T) {
	dir := t.TempDir()
	for kind, src := range validDocs {
		writeDoc(t, dir, "good-"+kind+".yaml", src)
		writeDoc(t, dir, "bad-"+kind+".yaml", "apiVersion: mockagents/v1\nkind: "+kind+"\nspec: nope\n")
	}
	writeDoc(t, dir, "typo.yaml", "apiVersion: mockagents/v1\nkind: Agnet\n")
	writeDoc(t, dir, "alien.yaml", "apiVersion: mockagents/v1\nkind: Kubernetes\n")

	docs, errs := LoadAllDocuments(dir)
	assert.Equal(t, len(validDocs), docs.Count())
	require.Len(t, errs, len(validDocs)+2)
	var all strings.Builder
	for _, e := range errs {
		all.WriteString(e.Error() + "\n")
	}
	assert.Contains(t, all.String(), `unrecognized kind "Agnet" (did you mean "Agent"?)`)
	assert.Contains(t, all.String(), `unrecognized kind "Kubernetes"`+"\n")

	assert.Zero(t, (*Documents)(nil).Count())
	_, errs = LoadAllDocuments(filepath.Join(dir, "missing"))
	assert.Len(t, errs, 1)

	// LoadDir reads agents only and reports just the broken agent.
	agents, errs := LoadDir(dir)
	assert.Len(t, agents, 1)
	assert.Len(t, errs, 1)
}

func TestValidateDocuments_DuplicateServicesAndCollections(t *testing.T) {
	load := func(files map[string]string) []*ValidationError {
		dir := t.TempDir()
		for name, src := range files {
			writeDoc(t, dir, name, src)
		}
		docs, errs := LoadAllDocuments(dir)
		require.Empty(t, errs)
		list := ValidateDocuments(docs)
		if list == nil {
			return nil
		}
		return list.Errors
	}
	vec, search := validDocs["VectorCollection"], validDocs["SearchService"]
	otherTenant := strings.Replace(vec, "name: a-vector", "name: a-vector, tenant_id: ten_b", 1)
	otherProvider := strings.Replace(string(mutate(t, "SearchService", "spec.scenarios", unset{})), "tavily", "cohere-rerank", 1)

	assert.Empty(t, load(map[string]string{"a.yaml": vec, "b.yaml": otherTenant, "c.yaml": search, "d.yaml": otherProvider}))

	errs := load(map[string]string{"a.yaml": vec, "b.yaml": vec})
	require.Len(t, errs, 1)
	assert.Equal(t, "metadata.name", errs[0].Field)
	assert.Contains(t, errs[0].File, "b.yaml")
	assert.Contains(t, errs[0].Message, "a.yaml")

	errs = load(map[string]string{"a.yaml": search, "b.yaml": search})
	require.Len(t, errs, 1)
	assert.Equal(t, "spec.provider", errs[0].Field)
	assert.Contains(t, errs[0].Message, "a.yaml")

	// Half-loaded entries are skipped, not dereferenced.
	assert.Nil(t, ValidateDocuments(&Documents{
		Agents: []*LoadResult{nil, {}}, Pipelines: []*PipelineLoadResult{nil, {}}, TestSuites: []*TestSuiteLoadResult{nil, {}},
		MCPServers: []*MCPServerLoadResult{nil, {}}, A2AServers: []*A2AServerLoadResult{nil, {}},
		Vectors: []*VectorCollectionLoadResult{nil, {}}, SearchServices: []*SearchServiceLoadResult{nil, {}},
	}))
}

func TestUnknownFields_SeenThroughAliasesAndMergeKeys(t *testing.T) {
	src := `
apiVersion: mockagents/v1
kind: Pipeline
metadata: {name: p}
spec:
  topology: sequential
  agents:
    - &node {id: a, ref: x, reff: typo}
    - {<<: *node, id: b}
`
	errs := ValidateBytes([]byte(src)).Errors
	assertFieldError(t, errs, "spec.agents[0].reff", "unknown field", "anchor")
	assertFieldError(t, errs, "spec.agents[1].reff", "unknown field", "merge key")
}

func TestUnknownAgentFields_UnparseableBodiesAreLeftToTheDecoder(t *testing.T) {
	assert.Nil(t, UnknownAgentFields([]byte(`{"a":`)))
	assert.Nil(t, UnknownAgentFields([]byte("a: [")))
	errs := UnknownAgentFields([]byte("kind: Agent\n---\nkind: Agent\n"))
	require.Len(t, errs, 1)
	assert.Equal(t, 2, errs[0].Line)
}

func TestValidateBytes_ParseFailures(t *testing.T) {
	for _, src := range []string{`{"kind":`, "kind: [", "a: 1\n---\nb: [", "  \n"} {
		r := ValidateBytes([]byte(src))
		require.Len(t, r.Errors, 1, "%q", src)
		assert.Equal(t, "document", r.Errors[0].Field)
	}
	// A list of definitions has no kind and is rejected rather than ignored.
	assert.NotEmpty(t, ValidateBytes([]byte("- a\n- b\n")).Errors)
}

func TestEncodeForPath(t *testing.T) {
	src := []byte("name: x\nn: 1\n")
	out, err := EncodeForPath("a.yaml", src)
	require.NoError(t, err)
	assert.Equal(t, src, out)
	out, err = EncodeForPath("a.JSON", src)
	require.NoError(t, err)
	assert.JSONEq(t, `{"name":"x","n":1}`, string(out))
	_, err = EncodeForPath("a.json", []byte("a: ["))
	assert.Error(t, err)
	_, err = EncodeForPath("a.json", []byte("a: .nan")) // no JSON representation
	assert.Error(t, err)
}

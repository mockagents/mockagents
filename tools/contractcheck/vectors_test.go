package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/mockagents/mockagents/internal/adapter"
	"github.com/mockagents/mockagents/internal/engine"
	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

// Each write supplies the fixture for subsequent reads. Qdrant's base collection
// doubles as the Pinecone index, allowing the examples to exercise namespace
// separation without requiring a preloaded server.
func TestVectorOpenAPIContracts(t *testing.T) {
	t.Chdir("../..")
	compiler := jsonschema.NewCompiler()
	data, err := os.ReadFile("docs/api-vectors.json")
	require.NoError(t, err)
	vectors, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
	require.NoError(t, err)
	require.NoError(t, compiler.AddResource("docs/api-vectors.json", vectors))
	data, err = os.ReadFile("docs/api-spec.yaml")
	require.NoError(t, err)
	var spec map[string]any
	require.NoError(t, yaml.Unmarshal(data, &spec))
	require.NoError(t, compiler.AddResource("docs/api-spec.yaml", spec))
	paths := spec["paths"].(map[string]any)

	mux := http.NewServeMux()
	registered := map[string]bool{}
	for _, a := range adapter.DefaultRegistry(nil).Adapters() {
		switch a.Name() {
		case adapter.ProtocolQdrant, adapter.ProtocolPinecone, adapter.ProtocolChroma:
			for _, route := range a.Routes() {
				mux.HandleFunc(route.Pattern, route.Handler)
				registered[route.Pattern] = true
			}
		}
	}
	const q = "/collections/{collection}"
	const p = "/pinecone/{index}"
	const d = "/api/v2/tenants/{tenant}/databases/{database}/collections"
	const c = d + "/{collection}"

	invoke := func(method, path string, want int, raw, scope string) {
		t.Helper()
		name := method + " " + path
		methods, ok := paths[path].(map[string]any)
		require.True(t, ok, name)
		op, ok := methods[strings.ToLower(method)].(map[string]any)
		require.True(t, ok, name)
		require.Empty(t, op["security"], name)
		address := path
		query := url.Values{}
		params, _ := op["parameters"].([]any)
		for _, v := range params {
			param := v.(map[string]any)
			key := param["name"].(string)
			switch param["in"] {
			case "path":
				require.Equal(t, true, param["required"], name)
				address = strings.ReplaceAll(address, "{"+key+"}", url.PathEscape(param["example"].(string)))
			case "query":
				switch ex := param["example"].(type) {
				case string:
					query.Set(key, ex)
				case []any:
					for _, e := range ex {
						query.Add(key, e.(string))
					}
				}
			}
		}
		require.NotContains(t, address, "{", name)
		if len(query) > 0 {
			address += "?" + query.Encode()
		}
		pointer := "docs/api-spec.yaml#/paths/" + strings.ReplaceAll(path, "/", "~1") + "/" + strings.ToLower(method)
		var body []byte
		if raw != "" {
			body = []byte(raw)
		} else if rb, ok := op["requestBody"].(map[string]any); ok {
			media := rb["content"].(map[string]any)["application/json"].(map[string]any)
			example := media["examples"].(map[string]any)["fixture"].(map[string]any)["value"]
			schema, err := compiler.Compile(pointer + "/requestBody/content/application~1json/schema")
			require.NoError(t, err, name)
			require.NoError(t, schema.Validate(example), name)
			body, err = json.Marshal(example)
			require.NoError(t, err)
		}
		req := httptest.NewRequest(method, address, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req = req.WithContext(engine.WithTenantID(req.Context(), scope))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		require.Equal(t, want, w.Code, name+": "+w.Body.String())
		schema, err := compiler.Compile(pointer + "/responses/" + strconv.Itoa(want) + "/content/application~1json/schema")
		require.NoError(t, err, name)
		result, err := jsonschema.UnmarshalJSON(w.Body)
		require.NoError(t, err, name)
		require.NoError(t, schema.Validate(result), name)
		if want < 300 {
			delete(registered, name)
		}
	}
	for _, step := range []struct {
		method, path string
		status       int
	}{
		{"PUT", q, 200}, {"PUT", q, 409}, {"GET", q, 200},
		{"PUT", q + "/points", 200}, {"POST", q + "/points", 200}, {"POST", q + "/points/search", 200},
		{"POST", p + "/vectors/upsert", 200}, {"POST", p + "/query", 200}, {"GET", p + "/vectors/fetch", 200},
		{"POST", p + "/describe_index_stats", 200}, {"POST", p + "/vectors/delete", 200},
		{"POST", q + "/points/delete", 200}, {"DELETE", q, 200}, {"GET", q, 404},
		{"GET", "/api/v2/heartbeat", 200}, {"POST", d, 200}, {"GET", d, 200}, {"GET", d + "_count", 200}, {"GET", c, 200},
		{"POST", c + "/add", 201}, {"POST", c + "/add", 400}, {"POST", c + "/upsert", 200},
		{"POST", c + "/get", 200}, {"POST", c + "/query", 200}, {"GET", c + "/count", 200},
		{"POST", c + "/delete", 200}, {"DELETE", c, 200}, {"GET", c, 404},
	} {
		invoke(step.method, step.path, step.status, "", "")
	}
	require.Empty(t, registered, "Vector operation is missing a successful live contract check")
	// Decode failures use the shared Qdrant error shape. Semantic errors use
	// the provider's envelope, including Pinecone's code and Chroma's error.
	for _, path := range []string{q + "/points/search", p + "/query", c + "/query"} {
		invoke("POST", path, 400, "{", "")
	}
	invoke("POST", p+"/vectors/upsert", 400, "{}", "")
	// Deleting the Qdrant base does not delete a separate Pinecone namespace.
	invoke("POST", p+"/query", 200, "", "")
	invoke("POST", p+"/query", 404, `{"namespace":"missing","topK":2,"vector":[0,1]}`, "")
	invoke("POST", d, 200, "", "one")
	invoke("GET", c, 404, "", "two")
}

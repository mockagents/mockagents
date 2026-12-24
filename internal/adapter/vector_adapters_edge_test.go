package adapter

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mockagents/mockagents/internal/engine"
	"github.com/mockagents/mockagents/internal/retention"
	"github.com/mockagents/mockagents/internal/vector"
)

type vecCase struct {
	name, method, path, body string
	want                     int
}

func mountRoutes(routes []Route) *http.ServeMux {
	mux := http.NewServeMux()
	for _, r := range routes {
		mux.HandleFunc(r.Pattern, r.Handler)
	}
	return mux
}

// call issues a request as the given tenant ("" = anonymous).
func call(h http.Handler, tenant, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if tenant != "" {
		req = req.WithContext(engine.WithTenantID(req.Context(), tenant))
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func runVecCases(t *testing.T, h http.Handler, cases []vecCase) {
	t.Helper()
	for _, tc := range cases {
		rec := call(h, "", tc.method, tc.path, tc.body)
		assert.Equal(t, tc.want, rec.Code, "%s: %s", tc.name, rec.Body.String())
	}
}

func TestQdrant_CollectionLifecycleAndErrors(t *testing.T) {
	h := mountRoutes(NewQdrantHandler(nil).Routes())
	for wire, want := range map[string]string{"Cosine": "Cosine", "Dot": "Dot", "Euclid": "Euclid"} {
		path := "/collections/c-" + wire
		require.Equal(t, 200, call(h, "", "PUT", path, `{"vectors":{"size":2,"distance":"`+wire+`"}}`).Code)
		assert.Contains(t, call(h, "", "GET", path, "").Body.String(), `"distance":"`+want+`"`)
	}
	const c = "/collections/c-Dot"
	runVecCases(t, h, []vecCase{
		{"duplicate", "PUT", c, `{"vectors":{"size":2,"distance":"Dot"}}`, 409},
		{"bad distance", "PUT", "/collections/x", `{"vectors":{"size":2,"distance":"Manhattan"}}`, 400},
		{"malformed", "PUT", "/collections/x", `{`, 400},
		{"oversized", "PUT", "/collections/x", `"` + strings.Repeat("a", maxDecodeBodyBytes) + `"`, 413},
		{"missing collection", "GET", "/collections/nope", "", 404},
		{"empty id", "PUT", c + "/points", `{"points":[{"id":"","vector":[1,0]}]}`, 400},
		{"negative id", "PUT", c + "/points", `{"points":[{"id":-1,"vector":[1,0]}]}`, 400},
		{"fractional id", "PUT", c + "/points", `{"points":[{"id":1.5,"vector":[1,0]}]}`, 400},
		{"object id", "PUT", c + "/points", `{"points":[{"id":{},"vector":[1,0]}]}`, 400},
		{"wrong dimension", "PUT", c + "/points", `{"points":[{"id":1,"vector":[1]}]}`, 400},
		{"valid", "PUT", c + "/points", `{"points":[{"id":1,"vector":[1,0],"payload":{"team":"blue"}},{"id":"1","vector":[1,0]}]}`, 200},
		{"bad fetch id", "POST", c + "/points", `{"points":[true]}`, 400},
		{"filter without must", "POST", c + "/points/search", `{"vector":[1,0],"limit":5,"filter":{"should":[]}}`, 400},
		{"filter condition type", "POST", c + "/points/search", `{"vector":[1,0],"limit":5,"filter":{"must":["x"]}}`, 400},
		{"filter without value", "POST", c + "/points/search", `{"vector":[1,0],"limit":5,"filter":{"must":[{"key":"team"}]}}`, 400},
	})
	assert.Contains(t, call(h, "", "GET", c, "").Body.String(), `"points_count":2`, `numeric 1 and string "1" are distinct ids`)

	// Requiring one key to equal two values can never match.
	rec := call(h, "", "POST", c+"/points/search",
		`{"vector":[1,0],"limit":5,"filter":{"must":[{"key":"team","match":{"value":"blue"}},{"key":"team","match":{"value":"red"}}]}}`)
	require.Equal(t, 200, rec.Code)
	var res struct{ Result []any }
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &res))
	assert.Empty(t, res.Result)

	runVecCases(t, h, []vecCase{
		{"delete", "DELETE", c, "", 200},
		{"delete again", "DELETE", c, "", 404},
		{"get deleted", "GET", c, "", 404},
	})
}

func TestPinecone_NamespacesAndErrors(t *testing.T) {
	store := &vector.Store{}
	require.NoError(t, store.CreateCollection("docs", 2, vector.Cosine))
	h := mountRoutes(NewPineconeHandler(store).Routes())
	const v = "/pinecone/docs/vectors"
	runVecCases(t, h, []vecCase{
		{"no vectors", "POST", v + "/upsert", `{"vectors":[]}`, 400},
		{"blank id", "POST", v + "/upsert", `{"vectors":[{"id":" ","values":[1,0]}]}`, 400},
		{"wrong dimension", "POST", v + "/upsert", `{"vectors":[{"id":"a","values":[1]}]}`, 400},
		{"unknown index", "POST", "/pinecone/nope/vectors/upsert", `{"namespace":"n","vectors":[{"id":"a","values":[1,0]}]}`, 404},
		{"valid", "POST", v + "/upsert", `{"namespace":"n","vectors":[{"id":"a","values":[1,0]},{"id":"b","values":[0,1]}]}`, 200},
		{"query unknown namespace", "POST", "/pinecone/docs/query", `{"namespace":"zz","vector":[1,0],"topK":1}`, 404},
		{"query bad topK", "POST", "/pinecone/docs/query", `{"vector":[1,0],"topK":-1}`, 400},
		{"logical filter", "POST", "/pinecone/docs/query", `{"vector":[1,0],"topK":1,"filter":{"$and":[]}}`, 400},
		{"fetch unknown namespace", "GET", v + "/fetch?namespace=zz&ids=a", "", 404},
		{"delete unknown namespace", "POST", v + "/delete", `{"namespace":"zz","ids":["a"]}`, 404},
		{"stats unknown index", "POST", "/pinecone/nope/describe_index_stats", `{}`, 404},
		{"delete by id", "POST", v + "/delete", `{"namespace":"n","ids":["a"]}`, 200},
	})
	body := call(h, "", "GET", v+"/fetch?namespace=n&ids=a&ids=b", "").Body.String()
	assert.NotContains(t, body, `"a"`)
	assert.Contains(t, body, `"b"`)
}

func TestChroma_DatabasesTenantsAndErrors(t *testing.T) {
	h := mountRoutes(NewChromaHandler(nil).Routes())
	const def = "/api/v2/tenants/default_tenant/databases/default_database/collections"
	const custom = "/api/v2/tenants/t/databases/d/collections"
	const c = def + "/docs"
	runVecCases(t, h, []vecCase{
		{"heartbeat", "GET", "/api/v2/heartbeat", "", 200},
		{"blank name", "POST", def, `{"name":" "}`, 400},
		{"create", "POST", def, `{"name":"docs","metadata":{"hnsw:space":"ip"}}`, 200},
		{"duplicate", "POST", def, `{"name":"docs"}`, 400},
		{"get_or_create", "POST", def, `{"name":"docs","get_or_create":true}`, 200},
		{"length mismatch", "POST", c + "/add", `{"ids":["a","b"],"embeddings":[[1,0]]}`, 400},
		{"add to missing", "POST", def + "/nope/add", `{"ids":["a"],"embeddings":[[1,0]]}`, 404},
		{"add", "POST", c + "/add", `{"ids":["a","b"],"embeddings":[[1,0],[0,1]],"metadatas":[{"team":"blue"},{"team":"red"}],"documents":["A","B"]}`, 201},
		{"add existing id", "POST", c + "/add", `{"ids":["a"],"embeddings":[[1,0]]}`, 400},
		{"upsert wrong dimension", "POST", c + "/upsert", `{"ids":["a"],"embeddings":[[1]]}`, 400},
		{"get bad filter", "POST", c + "/get", `{"where":{"$or":[]}}`, 400},
		{"get missing", "POST", def + "/nope/get", `{}`, 404},
		{"query bad filter", "POST", c + "/query", `{"query_embeddings":[[1,0]],"where":{"$or":[]}}`, 400},
		{"query wrong dimension", "POST", c + "/query", `{"query_embeddings":[[1]]}`, 400},
		{"query missing", "POST", def + "/nope/query", `{}`, 404},
		{"delete without ids", "POST", c + "/delete", `{}`, 400},
		{"delete from missing", "POST", def + "/nope/delete", `{"ids":["a"]}`, 404},
		{"count missing", "GET", def + "/nope/count", "", 404},
	})
	assert.Contains(t, call(h, "", "GET", c, "").Body.String(), `"space":"ip"`)

	// where-filtered get, by-id get, and query defaults (all rows, no embeddings).
	ids := func(rec *httptest.ResponseRecorder) string {
		var out struct{ IDs any }
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out), rec.Body.String())
		return fmt.Sprint(out.IDs)
	}
	assert.Equal(t, "[b]", ids(call(h, "", "POST", c+"/get", `{"where":{"team":"red"},"limit":10}`)))
	assert.Equal(t, "[a]", ids(call(h, "", "POST", c+"/get", `{"ids":["a"]}`)))
	q := call(h, "", "POST", c+"/query", `{"query_embeddings":[[1,0]]}`)
	assert.Equal(t, "[[a b]]", ids(q))
	assert.Contains(t, q.Body.String(), `"embeddings":null`)
	assert.Contains(t, call(h, "", "POST", c+"/query", `{"query_embeddings":[[1,0]],"n_results":1,"include":["embeddings"]}`).Body.String(), `"embeddings":[[[1,0]]]`)

	// The same collection name is independent per database and per
	// authenticated tenant.
	require.Equal(t, 200, call(h, "", "POST", custom, `{"name":"docs"}`).Code)
	require.Equal(t, 200, call(h, "ten_a", "POST", def, `{"name":"mine"}`).Code)
	names := func(tenant, path string) []string {
		var out []struct{ Name string }
		require.NoError(t, json.Unmarshal(call(h, tenant, "GET", path, "").Body.Bytes(), &out))
		got := []string{}
		for _, c := range out {
			got = append(got, c.Name)
		}
		return got
	}
	assert.Equal(t, []string{"docs"}, names("", def))
	assert.Equal(t, []string{"docs"}, names("", custom))
	assert.Equal(t, []string{"mine"}, names("ten_a", def))
	assert.Empty(t, names("ten_b", def))
	assert.Equal(t, 404, call(h, "ten_b", "GET", def+"/mine", "").Code)
	assert.JSONEq(t, `0`, call(h, "", "GET", custom+"/docs/count", "").Body.String())
	assert.JSONEq(t, `2`, call(h, "", "GET", c+"/count", "").Body.String())

	runVecCases(t, h, []vecCase{
		{"delete record", "POST", c + "/delete", `{"ids":["a"]}`, 200},
		{"delete collection", "DELETE", c, "", 200},
		{"delete again", "DELETE", c, "", 404},
	})
}

// Exhausting the shared memory budget is reported as 507, distinguishable
// from a client mistake, on every vector API.
func TestVectorAdapters_BudgetExhaustionIs507(t *testing.T) {
	limits := retention.DefaultLimits()
	limits.Collections = 1
	newStore := func() *vector.Store {
		s := &vector.Store{}
		s.SetRetentionBudget(retention.NewBudget(limits))
		require.NoError(t, s.CreateCollection("docs", 2, vector.Cosine))
		return s
	}
	for _, tc := range []struct {
		name, method, path, body string
		routes                   []Route
	}{
		{"qdrant", "PUT", "/collections/b", `{"vectors":{"size":2,"distance":"Dot"}}`, NewQdrantHandler(newStore()).Routes()},
		{"chroma", "POST", "/api/v2/tenants/t/databases/d/collections", `{"name":"b"}`, NewChromaHandler(newStore()).Routes()},
		{"pinecone namespace", "POST", "/pinecone/docs/vectors/upsert", `{"namespace":"n","vectors":[{"id":"a","values":[1,0]}]}`, NewPineconeHandler(newStore()).Routes()},
	} {
		rec := call(mountRoutes(tc.routes), "", tc.method, tc.path, tc.body)
		assert.Equal(t, http.StatusInsufficientStorage, rec.Code, "%s: %s", tc.name, rec.Body.String())
	}
}

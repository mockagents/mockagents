package adapter

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// routePatterns flattens a registry's adapters into the set of route
// patterns they mount, for order-independent assertions.
func routePatterns(reg *Registry) map[string]bool {
	patterns := map[string]bool{}
	for _, a := range reg.Adapters() {
		for _, route := range a.Routes() {
			patterns[route.Pattern] = true
		}
	}
	return patterns
}

func TestDefaultRegistry(t *testing.T) {
	reg := DefaultRegistry(testEngine())

	names := make([]string, 0, len(reg.Adapters()))
	for _, a := range reg.Adapters() {
		names = append(names, a.Name())
	}
	assert.Equal(t, []string{"openai", "openai-responses", "openai-embeddings", "openai-moderations", "anthropic", "gemini", "ollama", "bedrock", "azure-openai", "openai-files", "openai-batches", "anthropic-batches", "openai-conversations", "openai-realtime", "qdrant", "pinecone", "chroma", "cohere-rerank", "tavily"}, names, "default adapters mount in order")

	got := routePatterns(reg)
	for _, want := range []string{
		"POST /v1/chat/completions",
		"GET /v1/models",
		"POST /v1/responses",
		"POST /v1/embeddings",
		"POST /v1/moderations",
		"POST /pinecone/{index}/query",
		"POST /pinecone/{index}/vectors/upsert",
		"POST /api/v2/tenants/{tenant}/databases/{database}/collections/{collection}/query",
		"POST /v2/rerank",
		"POST /search",
		"POST /v1/messages",
		"POST /v1/models/{modelmethod}",
		"POST /v1beta/models/{modelmethod}",
		"POST /api/chat",
		"POST /model/{modelId}/converse",
		"POST /model/{modelId}/converse-stream",
		"POST /openai/deployments/{deployment}/chat/completions",
		"POST /openai/deployments/{deployment}/embeddings",
		"POST /openai/v1/chat/completions",
		"POST /openai/v1/embeddings",
		"POST /v1/files",
		"GET /v1/files/{id}",
		"GET /v1/files/{id}/content",
		"DELETE /v1/files/{id}",
		"POST /v1/batches",
		"GET /v1/batches",
		"GET /v1/batches/{id}",
		"POST /v1/batches/{id}/cancel",
		"POST /v1/messages/batches",
		"GET /v1/messages/batches",
		"GET /v1/messages/batches/{id}",
		"POST /v1/messages/batches/{id}/cancel",
		"DELETE /v1/messages/batches/{id}",
		"GET /v1/messages/batches/{id}/results",
		"POST /v1/conversations",
		"GET /v1/conversations/{id}",
		"DELETE /v1/conversations/{id}",
		"GET /v1/conversations/{id}/items",
		"POST /v1/conversations/{id}/items",
		"GET /v1/conversations/{id}/items/{item_id}",
		"DELETE /v1/conversations/{id}/items/{item_id}",
		"GET /v1/realtime",
		"POST /v1/realtime/client_secrets",
		"POST /v1/realtime/sessions",
		"PUT /collections/{collection}",
		"PUT /collections/{collection}/points",
		"POST /collections/{collection}/points/search",
	} {
		assert.Truef(t, got[want], "default registry should serve %q", want)
	}

	// Every route must carry a non-nil handler — a nil here would panic
	// at mux.HandleFunc mount time.
	for _, a := range reg.Adapters() {
		for _, route := range a.Routes() {
			assert.NotNilf(t, route.Handler, "%s route %q has a nil handler", a.Name(), route.Pattern)
		}
	}
}

func TestDefaultRegistrySharesProcessRetentionBudget(t *testing.T) {
	reg := DefaultRegistry(testEngine())
	var files *FilesHandler
	var conversations *ConversationsHandler
	var responses *ResponsesHandler
	var anthropicBatches *AnthropicBatchesHandler
	var batches *BatchesHandler
	var qdrant *QdrantHandler
	for _, candidate := range reg.Adapters() {
		switch adapter := candidate.(type) {
		case *FilesHandler:
			files = adapter
		case *ConversationsHandler:
			conversations = adapter
		case *ResponsesHandler:
			responses = adapter
		case *AnthropicBatchesHandler:
			anthropicBatches = adapter
		case *BatchesHandler:
			batches = adapter
		case *QdrantHandler:
			qdrant = adapter
		}
	}
	require.NotNil(t, files)
	require.NotNil(t, conversations)
	require.NotNil(t, responses)
	require.NotNil(t, anthropicBatches)
	require.NotNil(t, batches)
	require.NotNil(t, qdrant)
	assert.Same(t, files.store.budget, conversations.store.budget)
	assert.Same(t, files.store.budget, responses.store.budget)
	assert.Same(t, files.store.budget, anthropicBatches.store.budget)
	assert.Same(t, files.store.budget, batches.store.budget)
	assert.Same(t, files.store.budget, qdrant.Store.RetentionBudget())
}

// fakeAdapter stands in for a future third provider, proving a new
// adapter mounts through the registry boundary with no changes to the
// server's route wiring (REF-05).
type fakeAdapter struct{ hit *bool }

func (f *fakeAdapter) Name() string { return "fake" }
func (f *fakeAdapter) Routes() []Route {
	return []Route{{Pattern: "POST /v1/fake", Handler: func(w http.ResponseWriter, r *http.Request) {
		*f.hit = true
		w.WriteHeader(http.StatusTeapot)
	}}}
}

func TestRegistry_RegisterAndMountCustomAdapter(t *testing.T) {
	var hit bool
	reg := NewRegistry()
	reg.Register(&fakeAdapter{hit: &hit})

	require.Len(t, reg.Adapters(), 1)
	assert.Equal(t, "fake", reg.Adapters()[0].Name())

	// Mount exactly the way the server does and confirm the route is live.
	mux := http.NewServeMux()
	for _, a := range reg.Adapters() {
		for _, route := range a.Routes() {
			mux.HandleFunc(route.Pattern, route.Handler)
		}
	}

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("POST", "/v1/fake", nil))
	assert.True(t, hit, "custom adapter route was not invoked")
	assert.Equal(t, http.StatusTeapot, rec.Code)
}

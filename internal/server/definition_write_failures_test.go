package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mockagents/mockagents/internal/audit"
	"github.com/mockagents/mockagents/internal/engine"
	"github.com/mockagents/mockagents/internal/types"
)

// pipelineWriteMux registers defs in memory only (no source file), the state a
// pipeline is in when it was not loaded from disk.
func pipelineWriteMux(t *testing.T, defs ...*types.PipelineDefinition) (*http.ServeMux, *PipelineHandlers) {
	t.Helper()
	h := &PipelineHandlers{Registry: engine.NewPipelineRegistry(), AgentsDir: t.TempDir(), Logger: testLogger()}
	for _, d := range defs {
		h.Registry.Register(d)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/pipelines/{name}", h.GetPipeline)
	mux.HandleFunc("PUT /api/v1/pipelines/{name}", h.UpdatePipeline)
	mux.HandleFunc("POST /api/v1/pipelines/{name}/run", h.RunPipeline)
	return mux, h
}

func putWithETag(h http.Handler, path, etag, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("PUT", path, strings.NewReader(body))
	req.Header.Set("If-Match", etag)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// getThenEdit fetches the definition and returns its ETag and an edited body.
func getThenEdit(t *testing.T, mux http.Handler, name string) (etag, body string) {
	t.Helper()
	rec := serveJSON(mux, "GET", "/api/v1/pipelines/"+name, "")
	require.Equal(t, 200, rec.Code, rec.Body.String())
	var def types.PipelineDefinition
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &def))
	def.Metadata.Description = "edited"
	b, err := json.Marshal(def)
	require.NoError(t, err)
	return rec.Header().Get("ETag"), string(b)
}

// A pipeline with no source file is persisted to a synthesized path on first
// save, and the save is audited.
func TestUpdatePipeline_InMemoryDefinitionIsPersistedAndAudited(t *testing.T) {
	mux, h := pipelineWriteMux(t, samplePipeline("alpha", "sequential", 2))
	events := newAuditStoreEmpty(t)
	h.Recorder = audit.NewRecorder(events, principalToActor)

	etag, body := getThenEdit(t, mux, "alpha")
	require.NotEmpty(t, etag)
	rec := putWithETag(mux, "/api/v1/pipelines/alpha", etag, body)
	require.Equal(t, 200, rec.Code, rec.Body.String())

	data, err := os.ReadFile(filepath.Join(h.AgentsDir, "alpha.yaml"))
	require.NoError(t, err)
	assert.Contains(t, string(data), "description: edited")
	assert.Equal(t, `"`+hashHex(data)+`"`, rec.Header().Get("ETag"))
	assert.Equal(t, 412, putWithETag(mux, "/api/v1/pipelines/alpha", etag, body).Code, "the pre-save ETag is now stale")

	got, err := events.List(t.Context(), audit.Query{})
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, audit.EventPipelineSaved, got[0].Kind)
	assert.Equal(t, "alpha", got[0].Target)
	assert.JSONEq(t, `{"file":"alpha.yaml"}`, got[0].Details)
}

func newAuditStoreEmpty(t *testing.T) *audit.SQLiteStore {
	t.Helper()
	s, err := audit.NewSQLiteStore(filepath.Join(t.TempDir(), "audit.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestUpdatePipeline_RejectsBadBodies(t *testing.T) {
	unsafe := samplePipeline("a..b", "sequential", 1)
	mux, h := pipelineWriteMux(t, samplePipeline("alpha", "sequential", 1), unsafe)
	unsafeBody, err := json.Marshal(unsafe)
	require.NoError(t, err)
	for _, tc := range []struct {
		name, path, body string
		want             int
	}{
		{"malformed", "/api/v1/pipelines/alpha", `{"metadata":`, 400},
		{"too large", "/api/v1/pipelines/alpha", `"` + strings.Repeat("a", maxPipelineBodyBytes+1) + `"`, 413},
		{"unknown", "/api/v1/pipelines/nope", `{}`, 404},
		{"unsafe name", "/api/v1/pipelines/a..b", string(unsafeBody), 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, putWithETag(mux, tc.path, `"x"`, tc.body).Code)
		})
	}
	left, err := os.ReadDir(h.AgentsDir)
	require.NoError(t, err)
	assert.Empty(t, left, "a rejected save must not touch disk")
}

// If the target cannot be read or written the live registry must keep serving
// the previous definition.
func TestUpdatePipeline_DiskFailureKeepsOldDefinition(t *testing.T) {
	t.Run("unreadable target", func(t *testing.T) {
		mux, h := pipelineWriteMux(t, samplePipeline("alpha", "sequential", 1))
		etag, body := getThenEdit(t, mux, "alpha")
		require.NoError(t, os.Mkdir(filepath.Join(h.AgentsDir, "alpha.yaml"), 0o755))
		assert.Equal(t, 500, putWithETag(mux, "/api/v1/pipelines/alpha", etag, body).Code)
		assert.NotEqual(t, "edited", h.Registry.GetPipeline("alpha").Metadata.Description)
	})
	t.Run("directory gone", func(t *testing.T) {
		mux, h := pipelineWriteMux(t, samplePipeline("alpha", "sequential", 1))
		etag, body := getThenEdit(t, mux, "alpha")
		require.NoError(t, os.RemoveAll(h.AgentsDir))
		rec := putWithETag(mux, "/api/v1/pipelines/alpha", etag, body)
		assert.Equal(t, 500, rec.Code)
		assert.NotContains(t, rec.Body.String(), h.AgentsDir, "server paths must not leak")
		assert.NotEqual(t, "edited", h.Registry.GetPipeline("alpha").Metadata.Description)
	})
	t.Run("no agents dir", func(t *testing.T) {
		mux, h := pipelineWriteMux(t, samplePipeline("alpha", "sequential", 1))
		etag, body := getThenEdit(t, mux, "alpha")
		h.AgentsDir = ""
		assert.Equal(t, 500, putWithETag(mux, "/api/v1/pipelines/alpha", etag, body).Code)
	})
}

func TestPipelineHandlers_NotConfigured(t *testing.T) {
	h := &PipelineHandlers{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /p/{name}", h.GetPipeline)
	mux.HandleFunc("PUT /p/{name}", h.UpdatePipeline)
	mux.HandleFunc("POST /p/{name}/run", h.RunPipeline)
	assert.Equal(t, 404, serveJSON(mux, "GET", "/p/a", "").Code)
	assert.Equal(t, 404, serveJSON(mux, "PUT", "/p/a", "{}").Code)
	assert.Equal(t, 503, serveJSON(mux, "POST", "/p/a/run", "{}").Code)
}

func agentMux(h *Handlers) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/agents", h.CreateAgent)
	mux.HandleFunc("DELETE /api/v1/agents/{name}", h.DeleteAgent)
	mux.HandleFunc("POST /api/v1/agents/{name}/reload", h.ReloadAgent)
	return mux
}

// "deleted" must never be reported while the definition file survives, or the
// agent would come back on restart.
func TestDeleteAgent_FileRemovalFailureKeepsAgent(t *testing.T) {
	dir := t.TempDir()
	_, h := newAgentWriteServer(t, dir)
	mux := agentMux(h)
	require.Equal(t, 201, serveJSON(mux, "POST", "/api/v1/agents", agentYAML("alpha", "m")).Code)
	source := h.Engine.Registry.Source("alpha", "")
	require.NotEmpty(t, source)
	// A non-empty directory cannot be os.Remove'd on any platform.
	require.NoError(t, os.Remove(source))
	require.NoError(t, os.MkdirAll(filepath.Join(source, "child"), 0o755))

	assert.Equal(t, 500, serveJSON(mux, "DELETE", "/api/v1/agents/alpha", "").Code)
	assert.NotNil(t, h.Engine.Registry.GetOwnedForTenant("alpha", ""), "agent must stay registered")
	assert.Equal(t, 400, serveJSON(mux, "DELETE", "/api/v1/agents/a..b", "").Code)
}

func TestCreateAgent_RejectsBadNames(t *testing.T) {
	dir := t.TempDir()
	_, h := newAgentWriteServer(t, dir)
	mux := agentMux(h)
	for _, name := range []string{`""`, `"../evil"`, `"Not Kebab"`} {
		rec := serveJSON(mux, "POST", "/api/v1/agents", agentYAML(name, "m"))
		assert.Equal(t, 400, rec.Code, "%s: %s", name, rec.Body.String())
	}
	left, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Empty(t, left)
}

// A reload that finds a broken file must report why and leave the definition
// that is currently serving untouched.
func TestReloadAgent_BrokenFileKeepsServing(t *testing.T) {
	for _, tc := range []struct {
		name, content, wantError string
		want                     int
	}{
		{"syntax error", "metadata: [", "could not read the agent definition file", 400},
		{"fails validation", strings.Replace(agentYAML("alpha", "m"), "openai-chat-completions", "nonsense", 1), "validation failed", 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, h := newAgentWriteServer(t, t.TempDir())
			mux := agentMux(h)
			require.Equal(t, 201, serveJSON(mux, "POST", "/api/v1/agents", agentYAML("alpha", "m")).Code)
			require.NoError(t, os.WriteFile(h.Engine.Registry.Source("alpha", ""), []byte(tc.content), 0o600))
			rec := serveJSON(mux, "POST", "/api/v1/agents/alpha/reload", "")
			assert.Equal(t, tc.want, rec.Code)
			assert.Contains(t, rec.Body.String(), tc.wantError)
			assert.Equal(t, "openai-chat-completions", h.Engine.Registry.GetOwnedForTenant("alpha", "").Spec.Protocol)
		})
	}
	t.Run("no file on disk", func(t *testing.T) {
		_, h := newAgentWriteServer(t, "")
		mux := agentMux(h)
		require.Equal(t, 201, serveJSON(mux, "POST", "/api/v1/agents", agentYAML("alpha", "m")).Code)
		h.AgentsDir = t.TempDir()
		assert.Equal(t, 404, serveJSON(mux, "POST", "/api/v1/agents/alpha/reload", "").Code)
	})
}

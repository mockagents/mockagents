package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/mockagents/mockagents/internal/engine"
	"github.com/mockagents/mockagents/internal/engine/state"
	"github.com/mockagents/mockagents/internal/tenancy"
	"github.com/mockagents/mockagents/internal/types"
)

// TestPipelineWrite_RequiresPlatformInMultiTenant keeps persisted pipeline
// configuration limited to platform operators even though registry selection
// and updates are also tenant-scoped.
func TestPipelineWrite_RequiresPlatformInMultiTenant(t *testing.T) {
	const pattern = "PUT /api/v1/pipelines/{name}"
	const path = "/api/v1/pipelines/alpha"

	for _, role := range []tenancy.Role{tenancy.RoleEditor, tenancy.RoleAdmin} {
		p := &tenancy.Principal{TenantID: "t1", KeyID: "k", Role: role}
		if code := mountAndServe(t, true, pattern, http.MethodPut, path, p); code == http.StatusOK {
			t.Errorf("%s reached the platform-only pipeline write route", role)
		}
	}
	platform := &tenancy.Principal{TenantID: "t1", KeyID: "k", Role: tenancy.RolePlatform}
	if code := mountAndServe(t, true, pattern, http.MethodPut, path, platform); code != http.StatusOK {
		t.Errorf("platform blocked from the pipeline write route: status %d", code)
	}

	// Single-tenant mode is an unauthenticated local-dev tool: still open.
	if code := mountAndServe(t, false, pattern, http.MethodPut, path, nil); code != http.StatusOK {
		t.Errorf("single-tenant pipeline write blocked: status %d", code)
	}
}

// TestPipelineRun_StaysViewer: a run resolves each ref in the caller's own
// tenant scope, so tightening the write floor must not tighten execution.
func TestPipelineRun_StaysViewer(t *testing.T) {
	viewer := &tenancy.Principal{TenantID: "t1", KeyID: "k", Role: tenancy.RoleViewer}
	code := mountAndServe(t, true, "POST /api/v1/pipelines/{name}/run", http.MethodPost, "/api/v1/pipelines/alpha/run", viewer)
	if code != http.StatusOK {
		t.Errorf("viewer blocked from running a pipeline: status %d", code)
	}
}

// tenantScoped wraps h so every request carries the given tenant id, the way
// the auth middleware does for an authenticated principal.
func tenantScoped(h http.Handler, tenantID string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeHTTP(w, r.WithContext(engine.WithTenantID(r.Context(), tenantID)))
	})
}

func TestPipelineReadsAreTenantScoped(t *testing.T) {
	defs := []*types.PipelineDefinition{
		{Metadata: types.Metadata{Name: "global", Description: "global"}},
		{Metadata: types.Metadata{Name: "shared", TenantID: "acme", Description: "acme"}},
		{Metadata: types.Metadata{Name: "shared", TenantID: "globex", Description: "globex"}},
		{Metadata: types.Metadata{Name: "acme-only", TenantID: "acme"}},
		{Metadata: types.Metadata{Name: "globex-only", TenantID: "globex"}},
	}

	for _, tc := range []struct {
		tenant      string
		wantShared  string
		wantNames   []string
		foreignName string
	}{
		{tenant: "acme", wantShared: "acme", wantNames: []string{"acme-only", "global", "shared"}, foreignName: "globex-only"},
		{tenant: "globex", wantShared: "globex", wantNames: []string{"global", "globex-only", "shared"}, foreignName: "acme-only"},
	} {
		t.Run(tc.tenant, func(t *testing.T) {
			reg := engine.NewPipelineRegistry()
			for _, def := range defs {
				reg.Register(def)
			}
			h := &PipelineHandlers{Registry: reg}
			mux := http.NewServeMux()
			mux.HandleFunc("GET /api/v1/pipelines", h.ListPipelines)
			mux.HandleFunc("GET /api/v1/pipelines/{name}", h.GetPipeline)
			srv := httptest.NewServer(tenantScoped(mux, tc.tenant))
			defer srv.Close()

			resp, err := http.Get(srv.URL + "/api/v1/pipelines")
			if err != nil {
				t.Fatal(err)
			}
			var summaries []PipelineSummary
			if err := json.NewDecoder(resp.Body).Decode(&summaries); err != nil {
				resp.Body.Close()
				t.Fatal(err)
			}
			resp.Body.Close()
			var names []string
			for _, summary := range summaries {
				names = append(names, summary.Name)
			}
			if !slices.Equal(names, tc.wantNames) {
				t.Fatalf("visible pipelines = %v, want %v", names, tc.wantNames)
			}

			resp, err = http.Get(srv.URL + "/api/v1/pipelines/shared")
			if err != nil {
				t.Fatal(err)
			}
			var shared types.PipelineDefinition
			if err := json.NewDecoder(resp.Body).Decode(&shared); err != nil {
				resp.Body.Close()
				t.Fatal(err)
			}
			resp.Body.Close()
			if shared.Metadata.TenantID != tc.tenant || shared.Metadata.Description != tc.wantShared {
				t.Fatalf("shared pipeline = %+v, want tenant %q", shared.Metadata, tc.tenant)
			}

			resp, err = http.Get(srv.URL + "/api/v1/pipelines/" + tc.foreignName)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusNotFound {
				t.Fatalf("foreign pipeline status = %d, want 404", resp.StatusCode)
			}
		})
	}
}

func TestPipelineOwnerSelector_UsesAuthenticatedPlatformAndExactOwner(t *testing.T) {
	ctx := context.Background()
	store, err := tenancy.NewSQLiteStore(filepath.Join(t.TempDir(), "tenancy.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	ops, err := store.CreateTenant(ctx, "pipeline-operators")
	if err != nil {
		t.Fatal(err)
	}
	acme, err := store.CreateTenant(ctx, "pipeline-acme")
	if err != nil {
		t.Fatal(err)
	}
	globex, err := store.CreateTenant(ctx, "pipeline-globex")
	if err != nil {
		t.Fatal(err)
	}
	const (
		platformKey = "mak_11111111_abcdefghijklmnopqrstuvwxyz012345"
		viewerKey   = "mak_22222222_abcdefghijklmnopqrstuvwxyz012345"
	)
	if _, err := store.CreateAPIKeyWithPlaintext(ctx, ops.ID, "platform", tenancy.RolePlatform, platformKey); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateAPIKeyWithPlaintext(ctx, acme.ID, "viewer", tenancy.RoleViewer, viewerKey); err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	pipelines := engine.NewPipelineRegistry()
	agents := engine.NewAgentRegistry()
	defs := []*types.PipelineDefinition{
		ownedSingleRefPipeline("shared", "global-only", "", "global definition"),
		ownedSingleRefPipeline("shared", "acme-only", acme.ID, "acme definition"),
		ownedSingleRefPipeline("shared", "globex-only", globex.ID, "globex definition"),
		ownedSingleRefPipeline("shared", "ops-only", ops.ID, "operator definition"),
	}
	sources := map[string]string{}
	for i, def := range defs {
		source := filepath.Join(dir, fmt.Sprintf("pipeline-%d.yaml", i))
		data, err := yaml.Marshal(def)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(source, data, 0o644); err != nil {
			t.Fatal(err)
		}
		pipelines.RegisterWithSource(def, source)
		sources[def.Metadata.TenantID] = source
		agents.Register(&types.AgentDefinition{
			APIVersion: types.AgentAPIVersion,
			Kind:       types.AgentKind,
			Metadata:   types.Metadata{Name: def.Spec.Agents[0].Ref, TenantID: def.Metadata.TenantID},
			Spec:       types.AgentSpec{Protocol: "openai-chat-completions", Model: def.Spec.Agents[0].Ref + "-model"},
		})
	}

	h := &PipelineHandlers{Registry: pipelines, AgentRegistry: agents, AgentsDir: dir}
	var server Server
	server.tenancyH = &TenancyHandlers{}
	mux := http.NewServeMux()
	server.mountManaged(mux, "GET /api/v1/pipelines/{name}", http.HandlerFunc(h.GetPipeline))
	server.mountManaged(mux, "PUT /api/v1/pipelines/{name}", http.HandlerFunc(h.UpdatePipeline))
	authenticated := tenancy.AuthMiddleware(store, nil)(WithPrincipalTenantScope(mux))
	srv := httptest.NewServer(authenticated)
	defer srv.Close()

	do := func(method, path, key, etag string, body any) *http.Response {
		t.Helper()
		var reader io.Reader
		if body != nil {
			data, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			reader = bytes.NewReader(data)
		}
		req, err := http.NewRequest(method, srv.URL+path, reader)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+key)
		if etag != "" {
			req.Header.Set("If-Match", etag)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	get := func(path, key string) (string, types.PipelineDefinition, int) {
		t.Helper()
		resp := do(http.MethodGet, path, key, "", nil)
		defer resp.Body.Close()
		var def types.PipelineDefinition
		if resp.StatusCode == http.StatusOK {
			if err := json.NewDecoder(resp.Body).Decode(&def); err != nil {
				t.Fatal(err)
			}
		}
		return resp.Header.Get("ETag"), def, resp.StatusCode
	}

	// Ordinary viewer behavior stays tenant-first and requires no selector.
	_, visible, status := get("/api/v1/pipelines/shared", viewerKey)
	if status != http.StatusOK || visible.Metadata.TenantID != acme.ID {
		t.Fatalf("viewer selection status=%d owner=%q, want acme", status, visible.Metadata.TenantID)
	}
	_, _, status = get("/api/v1/pipelines/shared?owner="+globex.ID, viewerKey)
	if status != http.StatusForbidden {
		t.Fatalf("viewer explicit-owner status=%d, want 403", status)
	}

	// The platform principal's own definition shadows global ordinarily, while
	// an explicitly empty owner selects the exact global definition.
	_, visible, status = get("/api/v1/pipelines/shared", platformKey)
	if status != http.StatusOK || visible.Metadata.TenantID != ops.ID {
		t.Fatalf("platform ordinary selection status=%d owner=%q, want operator owner", status, visible.Metadata.TenantID)
	}
	globalETag, global, status := get("/api/v1/pipelines/shared?owner=", platformKey)
	if status != http.StatusOK || global.Metadata.TenantID != "" {
		t.Fatalf("explicit global selection status=%d owner=%q", status, global.Metadata.TenantID)
	}
	globalBytes, err := os.ReadFile(sources[""])
	if err != nil {
		t.Fatal(err)
	}
	if globalETag != `"`+hashHex(globalBytes)+`"` {
		t.Fatalf("global ETag %q does not match global source", globalETag)
	}

	// Exact foreign-owner GET supplies that owner's ETag, and PUT validates the
	// selected owner's agents before changing only that owner.
	globexETag, selected, status := get("/api/v1/pipelines/shared?owner="+globex.ID, platformKey)
	if status != http.StatusOK || selected.Metadata.TenantID != globex.ID {
		t.Fatalf("globex selection status=%d owner=%q", status, selected.Metadata.TenantID)
	}
	globexBytes, err := os.ReadFile(sources[globex.ID])
	if err != nil {
		t.Fatal(err)
	}
	if globexETag != `"`+hashHex(globexBytes)+`"` {
		t.Fatalf("globex ETag %q does not match selected source", globexETag)
	}
	selected.Metadata.Description = "edited globex definition"
	resp := do(http.MethodPut, "/api/v1/pipelines/shared?owner="+globex.ID, platformKey, globexETag, selected)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := readBody(resp)
		t.Fatalf("exact-owner PUT status=%d body=%s", resp.StatusCode, body)
	}
	if got := pipelines.GetOwnedForTenant("shared", globex.ID); got.Metadata.Description != "edited globex definition" {
		t.Fatalf("selected owner was not updated: %+v", got.Metadata)
	}
	for _, owner := range []string{"", acme.ID, ops.ID} {
		if got := pipelines.GetOwnedForTenant("shared", owner); got.Metadata.Description == "edited globex definition" {
			t.Fatalf("PUT changed unselected owner %q", owner)
		}
	}
}

func TestPipelineRunSelectsCallerTenantDefinition(t *testing.T) {
	agents := engine.NewAgentRegistry()
	pipelines := engine.NewPipelineRegistry()
	for _, tenant := range []string{"acme", "globex"} {
		agentName := tenant + "-worker"
		agents.Register(&types.AgentDefinition{
			Metadata: types.Metadata{Name: agentName, TenantID: tenant},
			Spec: types.AgentSpec{Model: agentName, Behavior: types.BehaviorConfig{Scenarios: []types.Scenario{{
				Name: "default", Response: types.ScenarioResponse{Content: tenant + " response"},
			}}}},
		})
		pipelines.Register(&types.PipelineDefinition{
			Metadata: types.Metadata{Name: "shared", TenantID: tenant},
			Spec: types.PipelineSpec{Topology: types.TopologySequential, Agents: []types.PipelineAgent{{
				ID: "worker", Ref: agentName,
			}}},
		})
	}
	eng := engine.NewEngine(agents, state.NewMemoryStore(state.DefaultSessionTTL), slog.New(slog.NewTextHandler(io.Discard, nil)))
	h := &PipelineHandlers{Registry: pipelines, Executor: engine.NewPipelineExecutor(eng)}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/pipelines/{name}/run", h.RunPipeline)

	for _, tenant := range []string{"acme", "globex"} {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/pipelines/shared/run", bytes.NewBufferString(`{"input":"hello"}`))
		req = req.WithContext(engine.WithTenantID(req.Context(), tenant))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s run status = %d, body = %s", tenant, rec.Code, rec.Body.String())
		}
		var result engine.PipelineResult
		if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if result.FinalResponse() == nil || result.FinalResponse().Content != tenant+" response" {
			t.Fatalf("%s final response = %+v", tenant, result.FinalResponse())
		}
	}
}

func TestUpdatePipelineRejectsOwnershipChange(t *testing.T) {
	def := singleRefPipeline("alpha", "support")
	def.Metadata.TenantID = "acme"
	srv := newTenantPipelineServer(t, "support", "acme", "acme", def)

	etag, edited := getPipelineETag(t, srv, "alpha")
	edited.Metadata.TenantID = "globex"
	resp := putPipeline(t, srv, "alpha", etag, edited)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("PUT status = %d, want 400 for ownership change", resp.StatusCode)
	}
}

// newTenantPipelineServer builds the pipeline write surface with one agent
// owned by ownerTenant, and scopes every request to callerTenant.
func newTenantPipelineServer(t *testing.T, agentName, ownerTenant, callerTenant string, defs ...*types.PipelineDefinition) *httptest.Server {
	t.Helper()
	dir := t.TempDir()
	preg := engine.NewPipelineRegistry()
	for _, d := range defs {
		p := filepath.Join(dir, d.Metadata.Name+".yaml")
		b, err := yaml.Marshal(d)
		if err != nil {
			t.Fatalf("marshal %s: %v", d.Metadata.Name, err)
		}
		if err := os.WriteFile(p, b, 0o644); err != nil {
			t.Fatalf("seed %s: %v", p, err)
		}
		preg.RegisterWithSource(d, p)
	}
	areg := engine.NewAgentRegistry()
	areg.Register(&types.AgentDefinition{
		APIVersion: "mockagents/v1",
		Kind:       "Agent",
		Metadata:   types.Metadata{Name: agentName, TenantID: ownerTenant},
		Spec:       types.AgentSpec{Model: agentName + "-model", Protocol: "openai-chat-completions"},
	})

	h := &PipelineHandlers{Registry: preg, AgentRegistry: areg, AgentsDir: dir}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/pipelines/{name}", h.GetPipeline)
	mux.HandleFunc("PUT /api/v1/pipelines/{name}", h.UpdatePipeline)
	out := httptest.NewServer(tenantScoped(mux, callerTenant))
	t.Cleanup(out.Close)
	return out
}

// TestValidateAgentRefs_ResolvesTenantOwnedAgent is the second half of M-04:
// ref validation must use the selected pipeline owner, so an owned pipeline
// can reference an agent owned by the same tenant.
func TestValidateAgentRefs_ResolvesTenantOwnedAgent(t *testing.T) {
	def := singleRefPipeline("alpha", "support")
	def.Metadata.TenantID = "acme"
	srv := newTenantPipelineServer(t, "support", "acme", "acme", def)

	etag, got := getPipelineETag(t, srv, "alpha")
	got.Metadata.Description = "edited by the owning tenant"
	resp := putPipeline(t, srv, "alpha", etag, got)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := readBody(resp)
		t.Fatalf("PUT status = %d, want 200; a ref to the selected owner's agent must validate. body = %s", resp.StatusCode, body)
	}
}

// TestValidateAgentRefs_RejectsOtherTenantsAgent: visibility still stops at
// the tenant boundary — the selected owner cannot resolve another tenant's
// private agent.
func TestValidateAgentRefs_RejectsOtherTenantsAgent(t *testing.T) {
	def := singleRefPipeline("alpha", "support")
	def.Metadata.TenantID = "globex"
	srv := newTenantPipelineServer(t, "support", "acme", "globex", def)

	etag, got := getPipelineETag(t, srv, "alpha")
	got.Metadata.Description = "invalid foreign dependency"
	resp := putPipeline(t, srv, "alpha", etag, got)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("PUT status = %d, want 422 for a ref the selected owner cannot see", resp.StatusCode)
	}
	var report ValidateResponse
	if err := json.NewDecoder(resp.Body).Decode(&report); err != nil {
		t.Fatal(err)
	}
	if len(report.Errors) == 0 {
		t.Fatal("422 carried no validation errors")
	}
	found := false
	for _, e := range report.Errors {
		if e.Field == "spec.agents[0].ref" {
			found = true
		}
	}
	if !found {
		t.Errorf("expected an error on spec.agents[0].ref, got %+v", report.Errors)
	}
}

// singleRefPipeline builds a one-node sequential pipeline pointing at ref.
func singleRefPipeline(name, ref string) *types.PipelineDefinition {
	return &types.PipelineDefinition{
		APIVersion: "mockagents/v1",
		Kind:       "Pipeline",
		Metadata:   types.Metadata{Name: name},
		Spec: types.PipelineSpec{
			Topology: types.TopologySequential,
			Agents:   []types.PipelineAgent{{ID: "a", Ref: ref}},
		},
	}
}

func ownedSingleRefPipeline(name, ref, owner, description string) *types.PipelineDefinition {
	def := singleRefPipeline(name, ref)
	def.Metadata.TenantID = owner
	def.Metadata.Description = description
	return def
}

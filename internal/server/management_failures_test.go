package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mockagents/mockagents/internal/audit"
	"github.com/mockagents/mockagents/internal/quota"
	"github.com/mockagents/mockagents/internal/tenancy"
)

// tenancyMux mounts every tenancy management route the way server.New does,
// without the auth chain, so handler behaviour can be asserted in isolation.
func tenancyMux(h *TenancyHandlers) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/tenants", h.ListTenants)
	mux.HandleFunc("POST /api/v1/tenants", h.CreateTenant)
	mux.HandleFunc("DELETE /api/v1/tenants/{id}", h.DeleteTenant)
	mux.HandleFunc("GET /api/v1/tenants/{id}/keys", h.ListAPIKeys)
	mux.HandleFunc("POST /api/v1/tenants/{id}/keys", h.CreateAPIKey)
	mux.HandleFunc("POST /api/v1/tenants/{id}/keys/rotate", h.BulkRotateTenantKeys)
	mux.HandleFunc("PUT /api/v1/keys/{id}/role", h.UpdateAPIKeyRole)
	mux.HandleFunc("POST /api/v1/keys/{id}/rotate", h.RotateAPIKey)
	mux.HandleFunc("DELETE /api/v1/keys/{id}", h.DeleteAPIKey)
	mux.HandleFunc("POST /api/v1/me/rotate", h.RotateMyAPIKey)
	mux.HandleFunc("POST /api/v1/me/burn", h.BurnMyAPIKey)
	return mux
}

func serveJSON(h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
	return rec
}

// auditedTenancy returns handlers whose recorder writes to a real audit store.
func auditedTenancy(t *testing.T) (*TenancyHandlers, *tenancy.SQLiteStore, *audit.SQLiteStore) {
	t.Helper()
	store := newRotateTestStore(t)
	events, err := audit.NewSQLiteStore(filepath.Join(t.TempDir(), "audit.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = events.Close() })
	return &TenancyHandlers{Store: store, Recorder: audit.NewRecorder(events, principalToActor)}, store, events
}

func TestTenancyHandlers_TenantLifecycleIsAudited(t *testing.T) {
	h, store, events := auditedTenancy(t)
	platform := &tenancy.Principal{TenantID: "ten_ops", KeyID: "key_ops", Role: tenancy.RolePlatform}
	srv := servePrincipal(platform, tenancyMux(h))

	rec := serveJSON(srv, "POST", "/api/v1/tenants", `{"name":"acme"}`)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	var tenant tenancy.Tenant
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &tenant))
	assert.Equal(t, "acme", tenant.Name)

	key, err := store.CreateAPIKey(t.Context(), tenant.ID, "ci", tenancy.RoleViewer)
	require.NoError(t, err)

	rec = serveJSON(srv, "DELETE", "/api/v1/tenants/"+tenant.ID, "")
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	_, err = store.Resolve(t.Context(), key.Plaintext)
	assert.Error(t, err, "a deleted tenant's credential must stop working")

	rec = serveJSON(srv, "DELETE", "/api/v1/tenants/"+tenant.ID, "")
	assert.Equal(t, http.StatusNotFound, rec.Code)

	got, err := events.List(t.Context(), audit.Query{})
	require.NoError(t, err)
	require.Len(t, got, 2, "one event per successful mutation; the 404 records nothing")
	kinds := []audit.EventKind{got[0].Kind, got[1].Kind}
	assert.ElementsMatch(t, []audit.EventKind{audit.EventTenantCreated, audit.EventTenantDeleted}, kinds)
	for _, e := range got {
		assert.Equal(t, tenant.ID, e.Target)
		assert.Equal(t, audit.Actor{Name: "key_ops", KeyID: "key_ops", TenantID: "ten_ops", Role: "platform", RemoteIP: "192.0.2.1"}, e.Actor)
	}
}

// A store failure must surface as a generic 500 on every route: the driver
// error text is server-side detail and must not reach the client.
func TestTenancyHandlers_StoreFailureIsGeneric500(t *testing.T) {
	h, store, events := auditedTenancy(t)
	tenant, err := store.CreateTenant(t.Context(), "acme")
	require.NoError(t, err)
	require.NoError(t, store.Close())
	admin := &tenancy.Principal{TenantID: tenant.ID, KeyID: "key_self", Role: tenancy.RoleAdmin}
	platform := &tenancy.Principal{TenantID: "ten_ops", KeyID: "key_ops", Role: tenancy.RolePlatform}
	base := "/api/v1/tenants/" + tenant.ID

	for _, tc := range []struct {
		name, method, path, body string
		p                        *tenancy.Principal
	}{
		{"list tenants", "GET", "/api/v1/tenants", "", admin},
		{"create tenant", "POST", "/api/v1/tenants", `{"name":"x"}`, admin},
		{"delete tenant", "DELETE", base, "", admin},
		{"list keys", "GET", base + "/keys", "", admin},
		{"platform tenant lookup", "GET", base + "/keys", "", platform},
		{"create key", "POST", base + "/keys", `{"name":"k","role":"viewer"}`, admin},
		{"bulk rotate", "POST", base + "/keys/rotate", "", admin},
		{"update role", "PUT", "/api/v1/keys/key_x/role", `{"role":"viewer"}`, admin},
		{"rotate", "POST", "/api/v1/keys/key_x/rotate", "", admin},
		{"delete key", "DELETE", "/api/v1/keys/key_x", "", admin},
		{"rotate self", "POST", "/api/v1/me/rotate", "", admin},
		{"burn self", "POST", "/api/v1/me/burn", "", admin},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := serveJSON(servePrincipal(tc.p, tenancyMux(h)), tc.method, tc.path, tc.body)
			assert.Equal(t, http.StatusInternalServerError, rec.Code)
			assert.Contains(t, rec.Body.String(), "internal error")
			assert.NotContains(t, rec.Body.String(), "database", "driver detail leaked")
		})
	}
	got, err := events.List(t.Context(), audit.Query{})
	require.NoError(t, err)
	assert.Empty(t, got, "a failed mutation must not be audited as having happened")
}

// Handlers are gated by RequireRole; if that wiring ever regresses they must
// still refuse a request that carries no principal.
func TestTenancyHandlers_MissingPrincipalIs401(t *testing.T) {
	h, store, _ := auditedTenancy(t)
	tenant, err := store.CreateTenant(t.Context(), "acme")
	require.NoError(t, err)
	key, err := store.CreateAPIKey(t.Context(), tenant.ID, "ci", tenancy.RoleViewer)
	require.NoError(t, err)
	mux := tenancyMux(h)
	for _, tc := range [][3]string{
		{"GET", "/api/v1/tenants/" + tenant.ID + "/keys", ""},
		{"POST", "/api/v1/tenants/" + tenant.ID + "/keys", `{"name":"k","role":"viewer"}`},
		{"POST", "/api/v1/tenants/" + tenant.ID + "/keys/rotate", ""},
		{"PUT", "/api/v1/keys/" + key.Key.ID + "/role", `{"role":"admin"}`},
		{"POST", "/api/v1/keys/" + key.Key.ID + "/rotate", ""},
		{"DELETE", "/api/v1/keys/" + key.Key.ID, ""},
		{"POST", "/api/v1/me/rotate", ""},
		{"POST", "/api/v1/me/burn", ""},
	} {
		rec := serveJSON(mux, tc[0], tc[1], tc[2])
		assert.Equal(t, http.StatusUnauthorized, rec.Code, "%s %s", tc[0], tc[1])
	}
	p, err := store.Resolve(t.Context(), key.Plaintext)
	require.NoError(t, err, "credential must be untouched")
	assert.Equal(t, tenancy.RoleViewer, p.Role)
}

func TestTenancyHandlers_RejectsBadInput(t *testing.T) {
	h, store, _ := auditedTenancy(t)
	tenant, err := store.CreateTenant(t.Context(), "acme")
	require.NoError(t, err)
	admin := &tenancy.Principal{TenantID: tenant.ID, KeyID: "key_admin", Role: tenancy.RoleAdmin}
	srv := servePrincipal(admin, tenancyMux(h))
	for _, tc := range []struct {
		name, method, path, body string
		want                     int
	}{
		{"malformed json", "POST", "/api/v1/tenants", `{"name":`, http.StatusBadRequest},
		{"empty name", "POST", "/api/v1/tenants", `{}`, http.StatusBadRequest},
		{"oversized", "POST", "/api/v1/tenants", `{"name":"` + strings.Repeat("a", maxJSONBodyBytes) + `"}`, http.StatusRequestEntityTooLarge},
		{"platform role on create", "POST", "/api/v1/tenants/" + tenant.ID + "/keys", `{"name":"k","role":"platform"}`, http.StatusBadRequest},
		{"platform role on update", "PUT", "/api/v1/keys/key_x/role", `{"role":"platform"}`, http.StatusBadRequest},
		{"unknown role", "PUT", "/api/v1/keys/key_x/role", `{"role":"root"}`, http.StatusBadRequest},
		{"unknown key", "PUT", "/api/v1/keys/key_x/role", `{"role":"viewer"}`, http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, serveJSON(srv, tc.method, tc.path, tc.body).Code)
		})
	}
}

// raceStore reproduces outcomes that only occur when another request wins a
// race between the handler's scope check and the store mutation.
type raceStore struct {
	tenancy.Store
	err error
}

func (s raceStore) CreateAPIKey(context.Context, string, string, tenancy.Role) (*tenancy.NewAPIKeyResult, error) {
	return nil, s.err
}
func (s raceStore) RotateAPIKey(context.Context, string, string) (*tenancy.NewAPIKeyResult, string, error) {
	return nil, "", s.err
}
func (s raceStore) BulkRotateTenantKeys(context.Context, string, ...string) ([]*tenancy.NewAPIKeyResult, []string, error) {
	return nil, nil, s.err
}

func TestTenancyHandlers_LostRacesMapToClientErrors(t *testing.T) {
	admin := &tenancy.Principal{TenantID: "ten_a", KeyID: "key_self", Role: tenancy.RoleAdmin}
	for _, tc := range []struct {
		name, path, body string
		err              error
		want             int
	}{
		{"tenant deleted before key create", "/api/v1/tenants/ten_a/keys", `{"name":"k","role":"viewer"}`, tenancy.ErrNotFound, 404},
		{"tenant deleted before bulk rotate", "/api/v1/tenants/ten_a/keys/rotate", "", tenancy.ErrNotFound, 404},
		{"concurrent rotate", "/api/v1/keys/key_x/rotate", "", tenancy.ErrConflict, 409},
		{"key deleted before self rotate", "/api/v1/me/rotate", "", tenancy.ErrNotFound, 404},
		{"concurrent self rotate", "/api/v1/me/rotate", "", tenancy.ErrConflict, 409},
		{"key deleted before burn", "/api/v1/me/burn", "", tenancy.ErrNotFound, 404},
		{"concurrent burn", "/api/v1/me/burn", "", tenancy.ErrConflict, 409},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &TenancyHandlers{Store: raceStore{err: tc.err}, Recorder: newTestRecorder()}
			rec := serveJSON(servePrincipal(admin, tenancyMux(h)), "POST", tc.path, tc.body)
			assert.Equal(t, tc.want, rec.Code, rec.Body.String())
		})
	}
}

func TestQuotaHandlers_FailurePaths(t *testing.T) {
	mount := func(h *QuotaHandlers) http.Handler {
		mux := http.NewServeMux()
		mux.HandleFunc("GET /api/v1/quota", h.GetQuota)
		mux.HandleFunc("PUT /api/v1/tenants/{id}/quota", h.SetTenantQuota)
		return mux
	}
	disabled := mount(&QuotaHandlers{})
	assert.Equal(t, 503, serveJSON(disabled, "GET", "/api/v1/quota", "").Code)
	assert.Equal(t, 503, serveJSON(disabled, "PUT", "/api/v1/tenants/ten_a/quota", `{}`).Code)

	// When persistence fails the live enforcer must keep the old limits,
	// otherwise the running process and the next restart would disagree.
	store := newRotateTestStore(t)
	tenant, err := store.CreateTenant(t.Context(), "acme")
	require.NoError(t, err)
	enf := quota.NewEnforcer(quota.Config{RatePerSec: 7, RateBurst: 7})
	h := mount(&QuotaHandlers{Enforcer: enf, Store: store})
	assert.Equal(t, 404, serveJSON(h, "PUT", "/api/v1/tenants/ten_missing/quota", `{"rate_per_sec":1}`).Code)
	assert.Equal(t, 7.0, enf.Effective("ten_missing").RatePerSec)
	require.NoError(t, store.Close())
	rec := serveJSON(h, "PUT", "/api/v1/tenants/"+tenant.ID+"/quota", `{"rate_per_sec":1}`)
	assert.Equal(t, 500, rec.Code)
	assert.NotContains(t, rec.Body.String(), "database")
	assert.Equal(t, 7.0, enf.Effective(tenant.ID).RatePerSec)
}

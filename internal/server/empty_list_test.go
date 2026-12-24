package server

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mockagents/mockagents/internal/audit"
	"github.com/mockagents/mockagents/internal/tenancy"
)

// rawBody returns the response body as text. The tests below compare text on
// purpose: decoding `null` into a slice succeeds and yields a nil slice, so a
// decoded comparison cannot see the difference they exist to catch.
func rawBody(t *testing.T, resp *http.Response) string {
	t.Helper()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(b))
}

// TestListAPIKeys_TenantWithoutKeysIsEmptyArray: a new tenant has no keys, and
// the console read the `null` this used to return as "not authorized", which
// hid the form that mints the tenant's first key.
func TestListAPIKeys_TenantWithoutKeysIsEmptyArray(t *testing.T) {
	callers := map[string]func(bootstrap, acme *tenancy.Tenant) *tenancy.Principal{
		"platform operator": func(bootstrap, _ *tenancy.Tenant) *tenancy.Principal {
			return &tenancy.Principal{TenantID: bootstrap.ID, KeyID: "k_platform", Role: tenancy.RolePlatform}
		},
		// An SSO session can be a tenant's admin before any key exists.
		"own tenant admin": func(_, acme *tenancy.Tenant) *tenancy.Principal {
			return &tenancy.Principal{TenantID: acme.ID, Role: tenancy.RoleAdmin}
		},
	}
	for name, caller := range callers {
		t.Run(name, func(t *testing.T) {
			srv, acme, _ := platformScopeFixture(t, caller)
			resp := do(t, http.MethodGet, srv.URL+"/api/v1/tenants/"+acme.ID+"/keys", "")
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("status = %d, want 200", resp.StatusCode)
			}
			if got := rawBody(t, resp); got != "[]" {
				t.Fatalf("body = %s, want []", got)
			}
		})
	}
}

// TestListAPIKeys_EmptyArrayOnlyWhenAuthorized holds the other side of the
// contract: `[]` says "this tenant exists, you may read it, and it has no
// keys", so it must not be the answer when any of those is untrue.
func TestListAPIKeys_EmptyArrayOnlyWhenAuthorized(t *testing.T) {
	platform := func(bootstrap, _ *tenancy.Tenant) *tenancy.Principal {
		return &tenancy.Principal{TenantID: bootstrap.ID, KeyID: "k_platform", Role: tenancy.RolePlatform}
	}

	t.Run("another tenant's admin gets 404", func(t *testing.T) {
		srv, acme, _ := platformScopeFixture(t, func(bootstrap, _ *tenancy.Tenant) *tenancy.Principal {
			return &tenancy.Principal{TenantID: bootstrap.ID, KeyID: "k_admin", Role: tenancy.RoleAdmin}
		})
		foreign := do(t, http.MethodGet, srv.URL+"/api/v1/tenants/"+acme.ID+"/keys", "")
		unknown := do(t, http.MethodGet, srv.URL+"/api/v1/tenants/ten_missing/keys", "")
		if foreign.StatusCode != http.StatusNotFound || unknown.StatusCode != http.StatusNotFound {
			t.Fatalf("status = %d (foreign), %d (unknown), want 404 for both", foreign.StatusCode, unknown.StatusCode)
		}
		// Identical answers, or the difference reveals that the tenant exists.
		if f, u := rawBody(t, foreign), rawBody(t, unknown); f != u {
			t.Errorf("foreign tenant body %s differs from unknown tenant body %s", f, u)
		}
	})

	t.Run("unknown tenant is 404 for the platform", func(t *testing.T) {
		srv, _, _ := platformScopeFixture(t, platform)
		resp := do(t, http.MethodGet, srv.URL+"/api/v1/tenants/ten_missing/keys", "")
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("status = %d, want 404; body=%s", resp.StatusCode, rawBody(t, resp))
		}
	})

	t.Run("store failure is 500", func(t *testing.T) {
		store := newRotateTestStore(t)
		_ = store.Close()
		h := &TenancyHandlers{Store: store, Recorder: newTestRecorder()}
		mux := http.NewServeMux()
		mux.HandleFunc("GET /api/v1/tenants/{id}/keys", h.ListAPIKeys)
		// Own tenant, so the request reaches ListAPIKeys without a prior lookup.
		admin := &tenancy.Principal{TenantID: "ten_x", KeyID: "k_admin", Role: tenancy.RoleAdmin}
		rec := httptest.NewRecorder()
		servePrincipal(admin, mux).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/tenants/ten_x/keys", nil))
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d, want 500; body=%s", rec.Code, rec.Body.String())
		}
	})
}

// TestBulkRotate_NothingToRotateIsEmptyArray: sparing the caller's own key when
// it is the tenant's only one rotates nothing. The console maps over `results`,
// so `null` there crashed the page.
func TestBulkRotate_NothingToRotateIsEmptyArray(t *testing.T) {
	store := newRotateTestStore(t)
	tenant, err := store.CreateTenant(context.Background(), "acme")
	if err != nil {
		t.Fatal(err)
	}
	own, err := store.CreateAPIKey(context.Background(), tenant.ID, "admin", tenancy.RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	h := &TenancyHandlers{Store: store, Recorder: newTestRecorder()}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/tenants/{id}/keys/rotate", h.BulkRotateTenantKeys)
	caller := &tenancy.Principal{TenantID: tenant.ID, KeyID: own.Key.ID, Role: tenancy.RoleAdmin}
	srv := httptest.NewServer(servePrincipal(caller, mux))
	defer srv.Close()

	resp := do(t, http.MethodPost, srv.URL+"/api/v1/tenants/"+tenant.ID+"/keys/rotate?except=self", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if got, want := rawBody(t, resp), `{"count":0,"results":[]}`; got != want {
		t.Fatalf("body = %s, want %s", got, want)
	}
	if _, err := store.Resolve(context.Background(), own.Plaintext); err != nil {
		t.Errorf("the spared key no longer resolves: %v", err)
	}
}

// TestListEndpoints_NoRowsIsEmptyArray covers the remaining handlers that
// encode a store's slice directly.
func TestListEndpoints_NoRowsIsEmptyArray(t *testing.T) {
	tenants := &TenancyHandlers{Store: newRotateTestStore(t), Recorder: newTestRecorder()}
	events := &AuditHandlers{Store: newAuditTestStore(t)}
	cases := []struct {
		name, target string
		handler      http.HandlerFunc
	}{
		{"tenants", "/api/v1/tenants", tenants.ListTenants},
		{"audit events", "/api/v1/audit?kind=" + string(audit.EventPipelineSaved), events.ListEvents},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			tc.handler(rec, httptest.NewRequest(http.MethodGet, tc.target, nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
			}
			if got := strings.TrimSpace(rec.Body.String()); got != "[]" {
				t.Fatalf("body = %s, want []", got)
			}
		})
	}
}

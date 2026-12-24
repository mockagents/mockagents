package tenancy

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/mockagents/mockagents/internal/quota"
)

type presetStore interface {
	CreateAPIKeyWithPlaintext(ctx context.Context, tenantID, name string, role Role, plaintext string) (*APIKey, error)
}

const failureTestKey = "mak_abcd1234_abcdefghijklmnopqrstuvwxyzABCDEF"

// conformInvalidInput: bad input is refused by the store itself, so a caller
// that forgets to validate cannot persist an unusable or over-privileged row.
func conformInvalidInput(t *testing.T, s Store) {
	ctx := context.Background()
	tenant, err := s.CreateTenant(ctx, "acme")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateTenant(ctx, ""); err == nil {
		t.Error("empty tenant name accepted")
	}
	if _, err := s.CreateUser(ctx, "", tenant.ID, RoleViewer); err == nil {
		t.Error("empty email accepted")
	}
	if _, err := s.CreateAPIKey(ctx, tenant.ID, "k", Role("root")); err == nil {
		t.Error("CreateAPIKey accepted an unknown role")
	}
	if _, err := s.CreateUser(ctx, "a@example.com", tenant.ID, Role("root")); err == nil {
		t.Error("CreateUser accepted an unknown role")
	}
	if _, _, err := s.UpdateAPIKeyRole(ctx, tenant.ID, "k", Role("root")); err == nil {
		t.Error("UpdateAPIKeyRole accepted an unknown role")
	}
	// Every create is tied to an existing tenant.
	if _, err := s.CreateAPIKey(ctx, "ten_ghost", "k", RoleViewer); !errors.Is(err, ErrNotFound) {
		t.Errorf("CreateAPIKey for a missing tenant: %v", err)
	}
	if _, err := s.CreateUser(ctx, "a@example.com", "ten_ghost", RoleViewer); !errors.Is(err, ErrNotFound) {
		t.Errorf("CreateUser for a missing tenant: %v", err)
	}
	preset := s.(presetStore)
	if _, err := preset.CreateAPIKeyWithPlaintext(ctx, "ten_ghost", "k", RoleViewer, failureTestKey); !errors.Is(err, ErrNotFound) {
		t.Errorf("preset key for a missing tenant: %v", err)
	}
	if _, err := preset.CreateAPIKeyWithPlaintext(ctx, tenant.ID, "k", Role("root"), failureTestKey); err == nil {
		t.Error("preset key accepted an unknown role")
	}
	keys, err := s.ListAPIKeys(ctx, tenant.ID)
	if err != nil || len(keys) != 0 {
		t.Errorf("rejected input left keys behind: %v %v", keys, err)
	}
	if _, err := s.GetUserByEmail(ctx, "a@example.com"); !errors.Is(err, ErrNotFound) {
		t.Errorf("rejected input left a user behind: %v", err)
	}
}

// conformOutage: when the database is unavailable every method must say so.
// Reporting ErrNotFound or ErrInvalidKey instead would turn an outage into 401s
// and 404s, and would charge the caller's failed-login budget.
func conformOutage(t *testing.T, s Store) {
	ctx := context.Background()
	tenant, err := s.CreateTenant(ctx, "acme")
	if err != nil {
		t.Fatal(err)
	}
	cached, err := s.CreateAPIKey(ctx, tenant.ID, "cached", RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	cold, err := s.CreateAPIKey(ctx, tenant.ID, "cold", RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	user, err := s.CreateUser(ctx, "a@example.com", tenant.ID, RoleViewer)
	if errors.Is(err, ErrConflict) { // the shared Postgres keeps users between cases
		user, err = s.GetUserByEmail(ctx, "a@example.com")
	}
	if err != nil {
		t.Fatal(err)
	}
	token, _, err := s.CreateSession(ctx, user.ID, tenant.ID, RoleViewer, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Resolve(ctx, cached.Plaintext); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	for name, call := range map[string]func() error{
		"CreateTenant":  func() error { _, err := s.CreateTenant(ctx, "other"); return err },
		"GetTenant":     func() error { _, err := s.GetTenant(ctx, tenant.ID); return err },
		"ListTenants":   func() error { _, err := s.ListTenants(ctx); return err },
		"DeleteTenant":  func() error { return s.DeleteTenant(ctx, tenant.ID) },
		"CreateAPIKey":  func() error { _, err := s.CreateAPIKey(ctx, tenant.ID, "k", RoleViewer); return err },
		"ListAPIKeys":   func() error { _, err := s.ListAPIKeys(ctx, tenant.ID); return err },
		"DeleteAPIKey":  func() error { return s.DeleteAPIKey(ctx, tenant.ID, cold.Key.ID) },
		"RotateAPIKey":  func() error { _, _, err := s.RotateAPIKey(ctx, tenant.ID, cold.Key.ID); return err },
		"BulkRotate":    func() error { _, _, err := s.BulkRotateTenantKeys(ctx, tenant.ID, "a", "b"); return err },
		"UpdateRole":    func() error { _, _, err := s.UpdateAPIKeyRole(ctx, tenant.ID, cold.Key.ID, RoleViewer); return err },
		"ResolveCached": func() error { _, err := s.Resolve(ctx, cached.Plaintext); return err },
		"ResolveCold":   func() error { _, err := s.Resolve(ctx, cold.Plaintext); return err },
		"GetUser":       func() error { _, err := s.GetUserByEmail(ctx, user.Email); return err },
		"CreateUser":    func() error { _, err := s.CreateUser(ctx, "b@example.com", tenant.ID, RoleViewer); return err },
		"CreateSession": func() error {
			_, _, err := s.CreateSession(ctx, user.ID, tenant.ID, RoleViewer, time.Hour)
			return err
		},
		"ResolveSession": func() error { _, err := s.ResolveSession(ctx, token); return err },
		"DeleteSession":  func() error { return s.DeleteSession(ctx, token) },
		"GetQuota":       func() error { _, err := s.GetTenantQuota(ctx, tenant.ID); return err },
		"SetQuota":       func() error { return s.SetTenantQuota(ctx, tenant.ID, quota.Config{}) },
		"AddSpend":       func() error { _, err := s.AddSpend(ctx, tenant.ID, "2026-01", 1); return err },
		"GetSpend":       func() error { _, err := s.GetSpend(ctx, tenant.ID, "2026-01"); return err },
		"CreatePreset": func() error {
			_, err := s.(presetStore).CreateAPIKeyWithPlaintext(ctx, tenant.ID, "k", RoleViewer, failureTestKey)
			return err
		},
	} {
		err := call()
		if err == nil {
			t.Errorf("%s: succeeded against a closed database", name)
			continue
		}
		for _, wrong := range []error{ErrNotFound, ErrInvalidKey, ErrInvalidSession, ErrConflict} {
			if errors.Is(err, wrong) {
				t.Errorf("%s: outage reported as %v", name, wrong)
			}
		}
	}

	// End to end: the middleware answers 500, never 401 and never "allowed".
	h := AuthMiddleware(s, nil)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("request admitted during an outage")
	}))
	for name, set := range map[string]func(*http.Request){
		"cached key": func(r *http.Request) { r.Header.Set("X-Api-Key", cached.Plaintext) },
		"cold key":   func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+cold.Plaintext) },
		"cookie":     func(r *http.Request) { r.AddCookie(&http.Cookie{Name: SessionCookieName, Value: token}) },
	} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/tenants", nil)
		set(req)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusInternalServerError {
			t.Errorf("%s: status %d, want 500", name, rec.Code)
		}
	}
}

func TestSQLiteStore_UpgradesDatabaseWithoutCredentialVersion(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "old.db")
	s, err := NewSQLiteStore(path)
	if err != nil {
		t.Fatal(err)
	}
	tenant, _ := s.CreateTenant(ctx, "acme")
	key, err := s.CreateAPIKey(ctx, tenant.ID, "k", RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`ALTER TABLE api_keys DROP COLUMN credential_version`); err != nil {
		t.Fatal(err)
	}
	s.Close()

	s, err = NewSQLiteStore(path)
	if err != nil {
		t.Fatalf("reopen old database: %v", err)
	}
	defer s.Close()
	p, err := s.Resolve(ctx, key.Plaintext)
	if err != nil || p.CredentialVersion != 1 || p.Role != RoleAdmin {
		t.Fatalf("existing key after upgrade: %+v, %v", p, err)
	}
	if _, _, err := s.RotateAPIKey(ctx, tenant.ID, key.Key.ID); err != nil {
		t.Fatalf("rotate after upgrade: %v", err)
	}
	if _, err := s.Resolve(ctx, key.Plaintext); !errors.Is(err, ErrInvalidKey) {
		t.Errorf("rotated-away key still resolves: %v", err)
	}
}

func TestStoreConstructors_ReportUnusableDatabases(t *testing.T) {
	if s, err := NewSQLiteStore(filepath.Join(t.TempDir(), "missing-dir", "t.db")); err == nil {
		s.Close()
		t.Error("NewSQLiteStore succeeded for an unopenable path")
	}
	if s, err := NewPostgresStore("postgres://nobody@127.0.0.1:1/none?connect_timeout=1"); err == nil {
		s.Close()
		t.Error("NewPostgresStore succeeded without a server")
	}
}

func TestAuthCache_NegativeEntriesAreBounded(t *testing.T) {
	var off *authCache
	off.SetNegative("x")
	if off.NegativeLen() != 0 || off.IsNegative("x") {
		t.Error("a disabled cache must remember nothing")
	}
	c := newAuthCache(0, 0)
	if c.maxSize != 1024 || c.ttl != 5*time.Minute {
		t.Errorf("defaults = %d, %v", c.maxSize, c.ttl)
	}
	c = newAuthCache(time.Minute, 2)
	c.SetNegative("a")
	c.SetNegative("b")
	c.negatives[c.hashKey("a")] = time.Now().Add(-time.Second)
	if c.IsNegative("a") {
		t.Error("expired failure still denies")
	}
	c.SetNegative("c")
	if !c.IsNegative("b") || !c.IsNegative("c") {
		t.Error("the expired entry must be the one evicted")
	}
	c.SetNegative("d")
	if c.NegativeLen() != 2 || !c.IsNegative("d") {
		t.Errorf("len = %d; the newest failure must be kept within the cap", c.NegativeLen())
	}
}

func TestFailureLimiter_ReclaimsRecoveredSources(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	l := newFailureLimiter(10)
	l.now = func() time.Time { return now }
	for i := range maxTrackedSources {
		l.buckets[string(rune(i))+"-src"] = &failBucket{tokens: 0, last: now.Add(-time.Hour)}
	}
	l.fail("192.0.2.1")
	if len(l.buckets) != 1 {
		t.Errorf("tracked sources = %d, want only the new one", len(l.buckets))
	}
}

func TestMiddleware_SkipRouteUsesSessionCookie(t *testing.T) {
	ctx := context.Background()
	s, err := NewSQLiteStore(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	tenant, _ := s.CreateTenant(ctx, "acme")
	user, err := s.CreateUser(ctx, "a@example.com", tenant.ID, RoleViewer)
	if err != nil {
		t.Fatal(err)
	}
	token, _, err := s.CreateSession(ctx, user.ID, tenant.ID, RoleViewer, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	var got *Principal
	h := AuthMiddleware(s, func(*http.Request) bool { return true })(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		got = PrincipalFrom(r.Context())
	}))
	for value, want := range map[string]string{token: tenant.ID, "forged": ""} {
		got = nil
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.AddCookie(&http.Cookie{Name: SessionCookieName, Value: value})
		h.ServeHTTP(httptest.NewRecorder(), req)
		if id := tenantOf(got); id != want {
			t.Errorf("tenant = %q, want %q", id, want)
		}
	}

	rec := httptest.NewRecorder()
	RequireRole(RoleViewer, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("admitted") })).
		ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("no principal: %d, want 401", rec.Code)
	}
}

func tenantOf(p *Principal) string {
	if p == nil {
		return ""
	}
	return p.TenantID
}

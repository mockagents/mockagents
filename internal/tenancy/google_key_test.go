package tenancy

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestExtractAPIKey pins every header the tenant key may arrive in and the
// order they are consulted in. The first non-empty source decides: a later one
// is not a fallback for an earlier key that turns out to be wrong.
func TestExtractAPIKey(t *testing.T) {
	cases := []struct {
		name    string
		target  string
		headers map[string]string
		want    string
	}{
		{"none", "/", nil, ""},
		{"bearer", "/", map[string]string{"Authorization": "Bearer a"}, "a"},
		{"x-api-key", "/", map[string]string{"X-Api-Key": "b"}, "b"},
		{"azure api-key", "/", map[string]string{"api-key": "c"}, "c"},
		{"google x-goog-api-key", "/", map[string]string{"x-goog-api-key": "d"}, "d"},
		{"google key is trimmed", "/", map[string]string{"x-goog-api-key": "  d\t"}, "d"},
		{"blank google key", "/", map[string]string{"x-goog-api-key": "   "}, ""},

		{"bearer wins over all", "/", map[string]string{
			"Authorization": "Bearer a", "X-Api-Key": "b", "api-key": "c", "x-goog-api-key": "d"}, "a"},
		{"x-api-key wins over azure and google", "/", map[string]string{
			"X-Api-Key": "b", "api-key": "c", "x-goog-api-key": "d"}, "b"},
		{"azure wins over google", "/", map[string]string{
			"api-key": "c", "x-goog-api-key": "d"}, "c"},
		{"blank earlier headers fall through to google", "/", map[string]string{
			"X-Api-Key": " ", "api-key": " ", "x-goog-api-key": "d"}, "d"},
		{"non-bearer Authorization falls through to google", "/", map[string]string{
			"Authorization": "Basic a", "x-goog-api-key": "d"}, "d"},

		// Keys in URLs reach access logs, so ?key= is never a credential.
		{"query key is ignored", "/v1beta/models/m:generateContent?key=q", nil, ""},
		{"query key does not displace a header", "/v1beta/models/m:generateContent?key=q",
			map[string]string{"x-goog-api-key": "d"}, "d"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, tc.target, nil)
			for k, v := range tc.headers {
				r.Header.Set(k, v)
			}
			if got := ExtractAPIKey(r); got != tc.want {
				t.Fatalf("ExtractAPIKey = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestAuthMiddleware_GoogleKey covers the middleware on both kinds of route:
// one that requires a credential and one that only attaches a principal when
// the credential is good.
func TestAuthMiddleware_GoogleKey(t *testing.T) {
	store := newTestStore(t)
	viewer := mustCreateKey(t, store, RoleViewer)
	editor := mustCreateKey(t, store, RoleEditor)
	const unknown = "mak_00000000_not-a-key-this-store-ever-issued"

	const open, gated = "/v1beta/models/m:generateContent", "/api/v1/agents"
	var got *Principal
	h := AuthMiddleware(store, func(r *http.Request) bool { return r.URL.Path == open })(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got = PrincipalFrom(r.Context()) }))

	cases := []struct {
		name     string
		target   string
		headers  map[string]string
		wantCode int
		wantRole Role // "" means no principal
	}{
		{"gated, valid key", gated, map[string]string{"x-goog-api-key": viewer}, 200, RoleViewer},
		{"gated, unknown key", gated, map[string]string{"x-goog-api-key": unknown}, 401, ""},
		{"gated, real Google key", gated, map[string]string{"x-goog-api-key": "AIzaSyExample"}, 401, ""},
		{"gated, query key only", gated + "?key=" + viewer, nil, 401, ""},

		{"open, valid key", open, map[string]string{"x-goog-api-key": viewer}, 200, RoleViewer},
		{"open, unknown key is anonymous", open, map[string]string{"x-goog-api-key": unknown}, 200, ""},
		{"open, real Google key is anonymous", open, map[string]string{"x-goog-api-key": "AIzaSyExample"}, 200, ""},
		{"open, query key is anonymous", open + "?key=" + viewer, nil, 200, ""},

		// Two valid keys: the principal is the earlier header's.
		{"bearer beats google", gated, map[string]string{
			"Authorization": "Bearer " + editor, "x-goog-api-key": viewer}, 200, RoleEditor},
		{"x-api-key beats google", gated, map[string]string{
			"X-Api-Key": editor, "x-goog-api-key": viewer}, 200, RoleEditor},
		{"azure beats google", gated, map[string]string{
			"api-key": editor, "x-goog-api-key": viewer}, 200, RoleEditor},
		// A wrong earlier key is an answer, not a reason to try the next one.
		{"gated, wrong bearer is not rescued", gated, map[string]string{
			"Authorization": "Bearer " + unknown, "x-goog-api-key": viewer}, 401, ""},
		{"open, wrong bearer is not rescued", open, map[string]string{
			"Authorization": "Bearer " + unknown, "x-goog-api-key": viewer}, 200, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got = nil
			r := httptest.NewRequest(http.MethodPost, tc.target, nil)
			for k, v := range tc.headers {
				r.Header.Set(k, v)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, r)
			if rec.Code != tc.wantCode {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tc.wantCode, rec.Body.String())
			}
			var role Role
			if got != nil {
				role = got.Role
			}
			if role != tc.wantRole {
				t.Fatalf("principal role = %q, want %q", role, tc.wantRole)
			}
		})
	}
}

// TestGoogleKey_FailureLimiter: wrong keys in x-goog-api-key spend the same
// per-address budget as any other wrong key on a gated route, and the open
// model endpoints neither spend it nor are blocked by it.
func TestGoogleKey_FailureLimiter(t *testing.T) {
	SetAuthFailureLimit(2)
	t.Cleanup(func() { SetAuthFailureLimit(DefaultAuthFailuresPerMinute) })

	store := &countingStore{}
	const open = "/v1beta/models/m:generateContent"
	h := AuthMiddleware(store, func(r *http.Request) bool { return r.URL.Path == open })(
		http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	call := func(path string) int {
		r := httptest.NewRequest(http.MethodPost, path, nil)
		r.RemoteAddr = "203.0.113.77:1000"
		r.Header.Set("x-goog-api-key", "mak_bad")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		return rec.Code
	}

	for i := 0; i < 5; i++ {
		if code := call(open); code != http.StatusOK {
			t.Fatalf("open route call %d = %d, want 200", i, code)
		}
	}
	for i := 0; i < 2; i++ {
		if code := call("/api/v1/agents"); code != http.StatusUnauthorized {
			t.Fatalf("gated attempt %d = %d, want 401 (open-route calls must not spend the budget)", i, code)
		}
	}
	before := store.calls.Load()
	if code := call("/api/v1/agents"); code != http.StatusTooManyRequests {
		t.Fatalf("gated attempt over budget = %d, want 429", code)
	}
	if after := store.calls.Load(); after != before {
		t.Fatalf("store consulted after the budget was spent (%d calls)", after-before)
	}
	if code := call(open); code != http.StatusOK {
		t.Fatalf("open route over budget = %d, want 200", code)
	}
}

// TestGoogleKey_ProviderKeySkipsBcrypt: every Gemini SDK call now offers its
// key to the store, so a real Google key must be turned away on shape alone.
// A bcrypt compare per request would make the open route a CPU sink.
func TestGoogleKey_ProviderKeySkipsBcrypt(t *testing.T) {
	store := newTestStore(t)
	h := AuthMiddleware(store, func(*http.Request) bool { return true })(
		http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	before := bcryptCompares.Load()
	for _, key := range []string{"AIzaSyA-0123456789abcdefghijklmnopqrstuv", "auth_tokens/abc", "mock"} {
		r := httptest.NewRequest(http.MethodPost, "/v1beta/models/m:generateContent", nil)
		r.Header.Set("x-goog-api-key", key)
		h.ServeHTTP(httptest.NewRecorder(), r)
	}
	if n := bcryptCompares.Load() - before; n != 0 {
		t.Fatalf("provider keys cost %d bcrypt compares, want 0", n)
	}
}

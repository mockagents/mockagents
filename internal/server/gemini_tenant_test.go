package server

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/mockagents/mockagents/internal/quota"
	"github.com/mockagents/mockagents/internal/tenancy"
	"github.com/mockagents/mockagents/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func geminiAgent(name, model, tenantID, reply string) *types.AgentDefinition {
	a := testFullAgent(name, model)
	a.Metadata.TenantID = tenantID
	a.Spec.Protocol = "google-gemini"
	a.Spec.Behavior.Scenarios = []types.Scenario{
		{Name: "default", Response: types.ScenarioResponse{Content: reply}},
	}
	return a
}

// geminiCall posts one turn to a Gemini route the way Google's SDKs do and
// returns the status and raw body. target may carry a query string.
func geminiCall(t *testing.T, base, target string, headers map[string]string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, base+"/v1beta/models/"+target,
		strings.NewReader(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, string(body)
}

func newTenantKey(t *testing.T, store tenancy.Store, name string) (tenantID, key string) {
	t.Helper()
	tenant, err := store.CreateTenant(t.Context(), name)
	require.NoError(t, err)
	created, err := store.CreateAPIKey(t.Context(), tenant.ID, "sdk", tenancy.RoleViewer)
	require.NoError(t, err)
	return tenant.ID, created.Plaintext
}

// TestGeminiTenantIsolation drives the full middleware chain with the key
// where Google's Gen AI SDKs put it. Before x-goog-api-key was read, every
// caller below got the shared agent.
func TestGeminiTenantIsolation(t *testing.T) {
	store := newRotateTestStore(t)
	acmeID, acmeKey := newTenantKey(t, store, "acme")
	globexID, globexKey := newTenantKey(t, store, "globex")
	ts, _ := obsTestServer(t, func(c *Config) { c.TenancyStore = store },
		geminiAgent("shared", "gemini-2.0-flash", "", "from shared"),
		// A second shared agent turns off the engine's "only one agent is
		// visible, use it" convenience, so an invisible model really is a 404.
		geminiAgent("shared-2", "gemini-other", "", "from shared-2"),
		geminiAgent("acme-bot", "gemini-2.0-flash", acmeID, "from acme"),
		geminiAgent("globex-bot", "gemini-2.0-flash", globexID, "from globex"),
		geminiAgent("acme-private", "gemini-acme-only", acmeID, "acme secret"),
	)
	goog := func(key string) map[string]string { return map[string]string{"x-goog-api-key": key} }
	const unknown = "mak_00000000_not-a-key-this-store-ever-issued"

	for _, tc := range []struct {
		name    string
		query   string
		headers map[string]string
		want    string
	}{
		{"acme key", "", goog(acmeKey), "from acme"},
		{"globex key", "", goog(globexKey), "from globex"},
		{"unknown key", "", goog(unknown), "from shared"},
		{"provider key", "", goog("AIzaSyExample"), "from shared"},
		{"no key", "", nil, "from shared"},
		{"query key is not a credential", "key=" + acmeKey, nil, "from shared"},
		{"bearer beats google", "", map[string]string{
			"Authorization": "Bearer " + globexKey, "x-goog-api-key": acmeKey}, "from globex"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target := "gemini-2.0-flash:generateContent?" + tc.query
			status, body := geminiCall(t, ts.URL, target, tc.headers)
			require.Equal(t, http.StatusOK, status, body)
			assert.Contains(t, body, tc.want)

			target = "gemini-2.0-flash:streamGenerateContent?alt=sse&" + tc.query
			status, body = geminiCall(t, ts.URL, target, tc.headers)
			require.Equal(t, http.StatusOK, status, body)
			assert.Contains(t, body, tc.want)
		})
	}

	// A model only acme owns does not exist for anyone else.
	status, body := geminiCall(t, ts.URL, "gemini-acme-only:generateContent", goog(acmeKey))
	require.Equal(t, http.StatusOK, status, body)
	assert.Contains(t, body, "acme secret")
	for name, headers := range map[string]map[string]string{
		"globex": goog(globexKey), "unknown": goog(unknown), "anonymous": nil,
	} {
		status, body := geminiCall(t, ts.URL, "gemini-acme-only:generateContent", headers)
		assert.Equal(t, http.StatusNotFound, status, name)
		assert.NotContains(t, body, "acme secret", name)
	}
}

// TestGeminiTenantQuota: a tenant's request-rate cap applies to Gemini calls
// that carry the key in x-goog-api-key, and only to that tenant.
func TestGeminiTenantQuota(t *testing.T) {
	store := newRotateTestStore(t)
	_, acmeKey := newTenantKey(t, store, "acme")
	_, globexKey := newTenantKey(t, store, "globex")
	ts, _ := obsTestServer(t, func(c *Config) {
		c.TenancyStore = store
		// Slow enough that no token comes back while the test runs.
		c.QuotaEnforcer = quota.NewEnforcer(quota.Config{RatePerSec: 0.001, RateBurst: 1})
	}, geminiAgent("shared", "gemini-2.0-flash", "", "ok"))
	call := func(key string) int {
		status, _ := geminiCall(t, ts.URL, "gemini-2.0-flash:generateContent",
			map[string]string{"x-goog-api-key": key})
		return status
	}

	assert.Equal(t, http.StatusOK, call(acmeKey))
	assert.Equal(t, http.StatusTooManyRequests, call(acmeKey), "acme spent its burst")
	assert.Equal(t, http.StatusOK, call(globexKey), "globex has its own bucket")
}

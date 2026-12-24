package server

import (
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mockagents/mockagents/internal/adapter"
	"github.com/mockagents/mockagents/internal/metrics"
	"github.com/mockagents/mockagents/internal/pricing"
	"github.com/mockagents/mockagents/internal/quota"
	"github.com/mockagents/mockagents/internal/storage"
)

// Google's Gen AI SDKs call /v1 by default from 3.0 and /v1beta before it. The
// tests here hold every layer that keys on the path (routing, auth exemption,
// quota, metering, logging) to the same behaviour under both.
var geminiVersions = []string{"/v1", "/v1beta"}

const geminiHello = `{"contents":[{"role":"user","parts":[{"text":"hello"}]}]}`

type geminiReply struct {
	status int
	header http.Header
	body   string
}

func geminiRequest(t *testing.T, method, url, body string, headers ...string) geminiReply {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return geminiReply{resp.StatusCode, resp.Header, string(b)}
}

func TestGeminiVersions_SameResponse(t *testing.T) {
	_, addr := setupTestServer(t, geminiAgent("g", "gemini-2.0-flash", "", "Hello from the mock."))
	for _, c := range []struct {
		name, path, body, contentType, contains string
		status                                  int
	}{
		{"generate", "/models/gemini-2.0-flash:generateContent", geminiHello, "application/json", `"text":"Hello from the mock."`, 200},
		{"stream sse", "/models/gemini-2.0-flash:streamGenerateContent?alt=sse", geminiHello, "text/event-stream", `"finishReason":"STOP"`, 200},
		{"stream json", "/models/gemini-2.0-flash:streamGenerateContent", geminiHello, "application/json", `[{"candidates"`, 200},
		{"countTokens", "/models/gemini-2.0-flash:countTokens", geminiHello, "application/json", `"totalTokens":`, 200},
		{"empty contents", "/models/gemini-2.0-flash:generateContent", `{"contents":[]}`, "application/json", "INVALID_ARGUMENT", 400},
		{"no method", "/models/gemini-2.0-flash", geminiHello, "application/json", "INVALID_ARGUMENT", 400},
		{"unsupported method", "/models/gemini-2.0-flash:embedContent", geminiHello, "application/json", "NOT_FOUND", 404},
	} {
		t.Run(c.name, func(t *testing.T) {
			bodies := make([]string, 0, len(geminiVersions))
			for _, v := range geminiVersions {
				got := geminiRequest(t, http.MethodPost, addr+v+c.path, c.body)
				require.Equal(t, c.status, got.status, "%s: %s", v, got.body)
				assert.Contains(t, got.header.Get("Content-Type"), c.contentType, v)
				assert.Contains(t, got.body, c.contains, v)
				bodies = append(bodies, got.body)
			}
			assert.Equal(t, bodies[0], bodies[1], "/v1 and /v1beta must answer alike")
		})
	}
}

// OpenAI's model listing shares the /v1/models prefix.
func TestGeminiV1_LeavesModelListingAlone(t *testing.T) {
	_, addr := setupTestServer(t, geminiAgent("g", "gemini-2.0-flash", "", "hi"))
	resp, err := http.Get(addr + "/v1/models")
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assertModelIDs(t, resp, []string{"gemini-2.0-flash"})

	assert.Equal(t, http.StatusMethodNotAllowed, geminiRequest(t, http.MethodPost, addr+"/v1/models", geminiHello).status)
}

// TestGeminiRoutes_Classified walks the routes the adapter mounts, so a new API
// version cannot be served without also being metered and logged.
func TestGeminiRoutes_Classified(t *testing.T) {
	routes := (&adapter.GeminiHandler{}).Routes()
	require.Len(t, routes, len(geminiVersions))
	for _, r := range routes {
		prefix := strings.TrimSuffix(strings.TrimPrefix(r.Pattern, "POST "), "{modelmethod}")
		for method, billable := range map[string]bool{
			"m:generateContent": true, "m:streamGenerateContent": true,
			"m:countTokens": false, "m:embedContent": false, "m": false, "": false,
		} {
			assert.Equal(t, billable, isLLMProviderPath(prefix+method), "isLLMProviderPath(%q)", prefix+method)
			assert.Equal(t, billable, isLoggablePath(prefix+method), "isLoggablePath(%q)", prefix+method)
		}
	}
	for _, p := range []string{"/v1/models", "/v1/models/gpt-4o", "/v1/models-internal/m:generateContent", "/v2/models/m:generateContent"} {
		assert.False(t, isLLMProviderPath(p), p)
	}
}

type geminiTenantEnv struct {
	addr string
	keyA string
	keyB string
	tidA string
	enf  *quota.Enforcer
	logs *storage.SQLiteStore
	reg  *metrics.Registry
}

// newGeminiTenantEnv serves two shared agents plus two owned by tenant A: one
// that overrides a shared model and one for a model only A has.
func newGeminiTenantEnv(t *testing.T, limits quota.Config) *geminiTenantEnv {
	t.Helper()
	tenants := newRotateTestStore(t)
	e := &geminiTenantEnv{enf: quota.NewEnforcer(limits)}
	e.tidA, e.keyA = newTenantKey(t, tenants, "a")
	_, e.keyB = newTenantKey(t, tenants, "b")

	logs, err := storage.NewSQLiteStore(filepath.Join(t.TempDir(), "logs.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = logs.Close() })
	e.logs = logs

	ts, reg := obsTestServer(t, func(c *Config) {
		c.TenancyStore, c.LogStore = tenants, logs
		c.QuotaEnforcer, c.Prices = e.enf, pricing.NewDefaultTable()
	}, geminiAgent("shared", "gemini-2.0-flash", "", "from shared"),
		// A second shared agent, so an unknown model is a 404 rather than the
		// single-agent fallback.
		geminiAgent("shared-other", "gemini-1.5-pro", "", "from shared"),
		geminiAgent("owned", "gemini-2.0-flash", e.tidA, "from tenant A"),
		geminiAgent("private", "gemini-2.5-pro", e.tidA, "private to tenant A"))
	e.addr, e.reg = ts.URL, reg
	return e
}

// post sends the key where Google's SDKs put it.
func (e *geminiTenantEnv) post(t *testing.T, path, key string) geminiReply {
	t.Helper()
	if key == "" {
		return geminiRequest(t, http.MethodPost, e.addr+path, geminiHello)
	}
	return geminiRequest(t, http.MethodPost, e.addr+path, geminiHello, "X-Goog-Api-Key", key)
}

func TestGeminiVersions_TenantScope(t *testing.T) {
	e := newGeminiTenantEnv(t, quota.Config{})
	for _, v := range geminiVersions {
		t.Run(v, func(t *testing.T) {
			for _, method := range []string{":generateContent", ":streamGenerateContent"} {
				// A caller without a tenant key is served, as shared traffic.
				for name, key := range map[string]string{"anonymous": "", "unknown key": "not-a-mockagents-key", "tenant B": e.keyB} {
					got := e.post(t, v+"/models/gemini-2.0-flash"+method, key)
					require.Equal(t, 200, got.status, "%s: %s", name, got.body)
					assert.Contains(t, got.body, "from shared", name)
					assert.Equal(t, 404, e.post(t, v+"/models/gemini-2.5-pro"+method, key).status, "%s must not reach tenant A's agent", name)
				}
				assert.Contains(t, e.post(t, v+"/models/gemini-2.0-flash"+method, e.keyA).body, "from tenant A")
				assert.Contains(t, e.post(t, v+"/models/gemini-2.5-pro"+method, e.keyA).body, "private to tenant A")
			}
			assert.Equal(t, 200, e.post(t, v+"/models/gemini-2.0-flash:countTokens", "").status)

			// Only a key selects a tenant: neither a claimed ID nor a key in the
			// URL, which would reach access logs, does.
			got := geminiRequest(t, http.MethodPost, e.addr+v+"/models/gemini-2.0-flash:generateContent?key="+e.keyA, geminiHello,
				"X-Mockagents-Tenant", e.tidA)
			assert.Contains(t, got.body, "from shared")
			got = geminiRequest(t, http.MethodPost, e.addr+v+"/models/gemini-2.0-flash:generateContent", geminiHello,
				"Authorization", "Bearer "+e.keyA)
			assert.Contains(t, got.body, "from tenant A")
		})
	}
}

// openRoutes drops the method, so /v1/models/{x} skips auth for every verb.
// Only POST has a handler: the others must end at the router's 405, and nothing
// beyond that one path segment may become exempt.
func TestGeminiVersions_AuthExemptionIsNarrow(t *testing.T) {
	e := newGeminiTenantEnv(t, quota.Config{})
	for _, v := range geminiVersions {
		for _, path := range []string{v + "/models/gemini-2.0-flash:generateContent", v + "/models/gemini-2.0-flash"} {
			for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPut, http.MethodPatch, http.MethodDelete} {
				got := geminiRequest(t, method, e.addr+path, "")
				assert.Equal(t, http.StatusMethodNotAllowed, got.status, "%s %s", method, path)
				assert.Equal(t, http.MethodPost, got.header.Get("Allow"), "%s %s", method, path)
			}
		}
		for _, path := range []string{"/models/", "/models/a/b:generateContent", "/models-internal/m:generateContent", "/tunedModels/m:generateContent"} {
			for _, method := range []string{http.MethodGet, http.MethodPost} {
				assert.Equal(t, http.StatusUnauthorized, geminiRequest(t, method, e.addr+v+path, "").status, "%s %s", method, v+path)
			}
		}
	}
}

func TestGeminiVersions_Quota(t *testing.T) {
	const model = "/models/gemini-2.0-flash"
	for _, v := range geminiVersions {
		t.Run(v+"/rate", func(t *testing.T) {
			e := newGeminiTenantEnv(t, quota.Config{RatePerSec: 0.0001, RateBurst: 1})
			// countTokens is free: it neither spends the one request nor is refused.
			require.Equal(t, 200, e.post(t, v+model+":countTokens", e.keyA).status)
			require.Equal(t, 200, e.post(t, v+model+":generateContent", e.keyA).status)
			for _, method := range []string{":generateContent", ":streamGenerateContent", ":streamGenerateContent?alt=sse"} {
				got := e.post(t, v+model+method, e.keyA)
				assert.Equal(t, http.StatusTooManyRequests, got.status, method)
				assert.NotEmpty(t, got.header.Get("Retry-After"), method)
			}
			assert.Equal(t, 200, e.post(t, v+model+":countTokens", e.keyA).status)
			assert.Equal(t, 200, e.post(t, v+model+":generateContent", e.keyB).status, "another tenant has its own budget")
			assert.Equal(t, 200, e.post(t, v+model+":generateContent", "").status, "anonymous traffic has no quota")
		})
		t.Run(v+"/spend", func(t *testing.T) {
			e := newGeminiTenantEnv(t, quota.Config{MonthlySpendUSD: 1e-9})
			require.Equal(t, 200, e.post(t, v+model+":countTokens", e.keyA).status)
			require.Zero(t, e.enf.Usage(e.tidA).SpendUSD, "countTokens is free")
			require.Equal(t, 200, e.post(t, v+model+":generateContent", e.keyA).status)
			require.Positive(t, e.enf.Usage(e.tidA).SpendUSD)
			assert.Equal(t, http.StatusPaymentRequired, e.post(t, v+model+":generateContent", e.keyA).status)
			assert.Equal(t, 200, e.post(t, v+model+":countTokens", e.keyA).status)
		})
	}
}

func TestGeminiVersions_LogsAndMetrics(t *testing.T) {
	const model = "/models/gemini-2.0-flash"
	for _, v := range geminiVersions {
		t.Run(v, func(t *testing.T) {
			e := newGeminiTenantEnv(t, quota.Config{})
			// countTokens first: the log is written in order, so once the two
			// later rows are there a row for it would be too.
			for _, method := range []string{":countTokens", ":generateContent", ":streamGenerateContent?alt=sse"} {
				require.Equal(t, 200, e.post(t, v+model+method, e.keyA).status, method)
			}
			require.True(t, waitForLog(t, e.logs, 2, 2*time.Second))
			rows, err := e.logs.Query(t.Context(), storage.InteractionFilter{Limit: 10})
			require.NoError(t, err)
			require.Len(t, rows, 2, "countTokens must not be logged")
			paths := map[string]bool{}
			for _, row := range rows {
				paths[row.RequestPath] = row.Streaming
				assert.Equal(t, e.tidA, row.TenantID)
				assert.Equal(t, adapter.ProtocolGoogleGemini, row.Protocol)
				assert.Equal(t, "owned", row.AgentName)
			}
			assert.Equal(t, map[string]bool{v + model + ":generateContent": false, v + model + ":streamGenerateContent": true}, paths)

			var scrape strings.Builder
			_, err = e.reg.WriteTo(&scrape)
			require.NoError(t, err)
			assert.Contains(t, scrape.String(), `mockagents_requests_total{protocol="google-gemini",agent="owned",status="200"} 2`+"\n")
			assert.Equal(t, 1, strings.Count(scrape.String(), "mockagents_requests_total{"), "countTokens must not be metered")
		})
	}
}

package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mockagents/mockagents/internal/adapter"
	"github.com/mockagents/mockagents/internal/engine"
	"github.com/mockagents/mockagents/internal/oidcauth"
	"github.com/mockagents/mockagents/internal/pricing"
	"github.com/mockagents/mockagents/internal/quota"
	"github.com/mockagents/mockagents/internal/storage"
	"github.com/mockagents/mockagents/internal/types"
)

// A realtime generation bypasses the HTTP middleware that meters every other
// provider, so OnResponse is the only thing that charges the tenant and writes
// the interaction row the costs dashboard reads.
func TestRealtimeResponseIsChargedAndLogged(t *testing.T) {
	prices := pricing.NewDefaultTable()
	enf := quota.NewEnforcer(quota.Config{MonthlySpendUSD: 0.0001})
	store := newWorkerStore(t)
	worker := NewLogWorker(store, testLogger(), LogWorkerConfig{Workers: 1})
	s := &Server{config: Config{QuotaEnforcer: enf, Prices: prices}, logWorker: worker}
	rt := &adapter.RealtimeHandler{}
	s.wireRealtime(rt)

	require.NoError(t, rt.CheckQuota("ten_a"))
	want := prices.Estimate("gpt-4o", 1000, 500)
	require.Positive(t, want)
	rt.OnResponse("ten_a", "gpt-4o", 1000, 500, &engine.Response{
		AgentName: "voice", ScenarioName: "greet", ToolCalls: []types.ToolCallSpec{{}},
	})
	// Anonymous sockets are logged but have nobody to bill.
	rt.OnResponse("", "gpt-4o", 1000, 500, &engine.Response{AgentName: "voice"})
	worker.Shutdown(5 * time.Second)

	assert.InDelta(t, want, enf.Usage("ten_a").SpendUSD, 1e-9)
	assert.ErrorContains(t, rt.CheckQuota("ten_a"), "monthly spend", "the accrued spend must now block the tenant")

	rows, err := store.Query(t.Context(), storage.InteractionFilter{TenantID: "ten_a", FilterTenantID: true, Limit: 5})
	require.NoError(t, err)
	require.Len(t, rows, 1)
	row := rows[0]
	assert.Equal(t, []any{"voice", "greet", "openai-realtime", 1, true},
		[]any{row.AgentName, row.ScenarioName, row.Protocol, row.ToolCallsCount, row.Streaming})
	assert.InDelta(t, want, annotate(row, prices).CostUSD, 1e-9, "stored usage must price the same as the charge")
	assert.Equal(t, 2, mustCount(t, store))
}

func TestSSO_CallbackRefusals(t *testing.T) {
	callback := func(t *testing.T, auth oidcauth.Authenticator, query url.Values, breakStore bool) *httptest.ResponseRecorder {
		h, store, _ := newSSO(t, auth)
		cookies, state := doLogin(t, h)
		query.Set("state", state)
		if breakStore {
			require.NoError(t, store.Close())
		}
		req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/auth/callback?"+query.Encode(), nil)
		for _, c := range cookies {
			req.AddCookie(c)
		}
		rec := httptest.NewRecorder()
		h.Callback(rec, req)
		return rec
	}
	noSession := func(t *testing.T, rec *httptest.ResponseRecorder) {
		for _, c := range rec.Result().Cookies() {
			if c.Name != oidcStateCookie && c.Name != oidcVerifierCookie {
				t.Errorf("refused callback issued cookie %q", c.Name)
			} else if c.MaxAge >= 0 {
				t.Errorf("one-time cookie %q was not expired", c.Name)
			}
		}
	}
	alice := &oidcauth.Claims{Email: "alice@acme.com"}
	for _, tc := range []struct {
		name       string
		claims     *oidcauth.Claims
		query      url.Values
		breakStore bool
		want       int
	}{
		{"missing code", alice, url.Values{}, false, 400},
		{"no email", &oidcauth.Claims{Email: "  "}, url.Values{"code": {"c"}}, false, 401},
		{"email without domain", &oidcauth.Claims{Email: "alice"}, url.Values{"code": {"c"}}, false, 403},
		{"store down", alice, url.Values{"code": {"c"}}, true, 500},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := callback(t, &fakeAuth{claims: tc.claims}, tc.query, tc.breakStore)
			assert.Equal(t, tc.want, rec.Code, rec.Body.String())
			noSession(t, rec)
		})
	}
}

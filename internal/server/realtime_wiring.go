// Cross-cutting server concerns for the Realtime WebSocket surface (round-7
// R7-20/R7-21). Realtime responses are generated in-process on an established
// socket, so the HTTP middleware that meters the request/response protocols
// (QuotaEnforce, InteractionCapture) never sees them; the adapter exposes
// per-response hooks the server wires here. Tenant scoping for browser-style
// credentials is handled by lifting the WebSocket subprotocol token into the
// Authorization header before the tenancy middleware runs.
package server

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/mockagents/mockagents/internal/adapter"
	"github.com/mockagents/mockagents/internal/engine"
	"github.com/mockagents/mockagents/internal/storage"
	"github.com/mockagents/mockagents/internal/tenancy"
)

// wireRealtime attaches quota enforcement, interaction logging and the
// origin policy to the Realtime adapter.
func (s *Server) wireRealtime(rt *adapter.RealtimeHandler) {
	// The socket honours the same origin allowlist as CORS (an explicit list
	// locks the handshake down; the wildcard default stays permissive), and
	// in every configuration a cookie-derived tenant principal is dropped on
	// a cross-origin handshake (audit H-04).
	s.realtime = rt
	rt.AllowedOrigins = s.config.CORSAllowedOrigins
	allowed := s.config.CORSAllowedOrigins
	rt.TenantForConnection = func(r *http.Request) string {
		return realtimeTenantFor(r, allowed)
	}
	rt.AuthenticatedForConnection = func(r *http.Request) bool {
		return realtimeAuthenticatedFor(r, allowed)
	}
	if enf := s.config.QuotaEnforcer; enf != nil {
		rt.CheckQuota = func(tenantID string) error {
			quotaID := tenantID
			if quotaID == "" {
				// Quota.Enforcer intentionally exempts the empty tenant id for
				// ordinary single-tenant HTTP traffic. Realtime already has a
				// built-in anonymous event limiter; use a stable internal bucket
				// here so configured request-rate quotas also admit generations.
				quotaID = "__anonymous_realtime__"
			}
			if ok, _ := enf.AllowRequest(quotaID); !ok {
				return errors.New("tenant request-rate quota exceeded")
			}
			if tenantID != "" && !enf.CheckSpend(tenantID) {
				return errors.New("tenant monthly spend quota exceeded")
			}
			return nil
		}
	}

	worker, prices, enf := s.logWorker, s.config.Prices, s.config.QuotaEnforcer
	rt.OnResponse = func(tenantID, model string, inputTokens, outputTokens int, resp *engine.Response) {
		if enf != nil && prices != nil && tenantID != "" {
			if cost := prices.Estimate(model, inputTokens, outputTokens); cost > 0 {
				enf.AddSpend(tenantID, cost)
			}
		}
		if worker == nil {
			return
		}
		// The stored body is a synthetic usage record (no conversation
		// content — safe under every LOG_BODIES mode) shaped so
		// pricing.ExtractUsage and the costs dashboard read it like any other
		// provider row.
		body := fmt.Sprintf(`{"model":%q,"usage":{"prompt_tokens":%d,"completion_tokens":%d}}`,
			model, inputTokens, outputTokens)
		worker.Submit(&storage.InteractionLog{
			Timestamp:      time.Now().UTC().Format(time.RFC3339),
			TenantID:       tenantID,
			AgentName:      resp.AgentName,
			Protocol:       "openai-realtime",
			RequestMethod:  "WS",
			RequestPath:    "/v1/realtime",
			ResponseStatus: http.StatusOK,
			ResponseBody:   body,
			ScenarioName:   resp.ScenarioName,
			ToolCallsCount: len(resp.ToolCalls),
			Streaming:      true,
		})
	}
}

// RealtimeBrowserAuth lifts a browser WebSocket credential — the
// "openai-insecure-api-key.<key>" Sec-WebSocket-Protocol offer — into the
// Authorization header on /v1/realtime when none is present, so the tenancy
// middleware's best-effort principal resolution can scope the socket to a
// tenant (round-7 R7-20). Ephemeral ek_ tokens are NOT tenant credentials
// (the adapter resolves them against the mint store) and are left alone.
func RealtimeBrowserAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/realtime" && r.Header.Get("Authorization") == "" {
		lift:
			for _, header := range r.Header.Values("Sec-WebSocket-Protocol") {
				for _, p := range strings.Split(header, ",") {
					token, ok := strings.CutPrefix(strings.TrimSpace(p), "openai-insecure-api-key.")
					if ok && token != "" && !strings.HasPrefix(token, "ek_") {
						r.Header.Set("Authorization", "Bearer "+token)
						break lift
					}
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

// realtimeTenantFor returns the tenant a realtime socket should be scoped to.
// A principal resolved from an API key (header or lifted subprotocol token)
// is always honoured: a foreign page cannot attach one. A principal that can
// only have come from the SSO session cookie is honoured only when the
// handshake is same-origin or from an allow-listed origin, because browsers
// send cookies on cross-site WebSocket upgrades and the mock accepts any
// Origin by default (audit H-04). Requests without an Origin header are not
// browsers and keep their principal.
func realtimeTenantFor(r *http.Request, allowedOrigins []string) string {
	tenant := engine.TenantIDFromContext(r.Context())
	if tenant == "" {
		return ""
	}
	if tenancy.ExtractAPIKey(r) != "" {
		return tenant // key-derived principal
	}
	if _, err := r.Cookie(tenancy.SessionCookieName); err != nil {
		return tenant // no cookie either: principal came from somewhere explicit
	}
	origin := r.Header.Get("Origin")
	if origin == "" || originAllowedForSocket(origin, r.Host, allowedOrigins) {
		return tenant
	}
	return ""
}

// realtimeAuthenticatedFor reports whether the server's authentication
// middleware established the tenant identity that survived the socket origin
// policy. Raw credential headers and engine context alone are insufficient:
// only a resolved Principal can consume the authenticated session reserve.
func realtimeAuthenticatedFor(r *http.Request, allowedOrigins []string) bool {
	tenant := realtimeTenantFor(r, allowedOrigins)
	p := tenancy.PrincipalFrom(r.Context())
	return tenant != "" && p != nil && p.TenantID == tenant
}

// originAllowedForSocket reports whether origin is the server's own origin
// (host[:port] match, scheme-agnostic) or one of the explicitly allow-listed
// origins. A "*" entry does NOT count here: it decides whether a cookie-only
// principal survives a cross-origin handshake, and browsers never let a
// wildcard CORS policy carry credentials either. Honouring "*" re-opened the
// cross-site WebSocket hijack audit H-04 closed for any deployment run with
// --cors-origins '*' and SSO (2026-10-06 review S-05).
func originAllowedForSocket(origin, host string, allowed []string) bool {
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	if strings.EqualFold(u.Host, host) {
		return true
	}
	for _, a := range allowed {
		a = strings.TrimSpace(a)
		if a != "*" && strings.EqualFold(a, origin) {
			return true
		}
	}
	return false
}

package tenancy

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/mockagents/mockagents/internal/clientip"
)

// contextKey is unexported so other packages can't accidentally collide
// on context keys. They go through ContextPrincipal() instead.
type contextKey string

const principalContextKey contextKey = "mockagents.tenancy.principal"

// WithPrincipal returns a new context that carries the given Principal.
// Exposed so tests and alternative transports (like the gRPC layer that
// may land in a future slice) can plug the principal in directly.
func WithPrincipal(ctx context.Context, p *Principal) context.Context {
	return context.WithValue(ctx, principalContextKey, p)
}

// PrincipalFrom retrieves the authenticated caller from the request
// context, or nil for unauthenticated requests, including auth-exempt provider
// traffic in multi-tenant mode.
func PrincipalFrom(ctx context.Context) *Principal {
	p, _ := ctx.Value(principalContextKey).(*Principal)
	return p
}

// denialFn is the denial-callback signature. The hook is invoked
// synchronously by AuthMiddleware and RequireRole whenever a request is
// rejected with 401 or 403; the server wiring installs one that forwards the
// event into the audit log. Hooks must not block — they run on the hot
// request path before the 401/403 response is written (the reference
// implementation records asynchronously via audit.Recorder).
type denialFn = func(r *http.Request, status int, reason string)

// denialHook holds the package-wide denial callback, accessed atomically so
// SetDenialHook (called at server construction) cannot data-race the reads on
// the hot request path in fireDenial (F-SV-007). This matters because the
// supported Linux release gate runs go test -race with a C compiler.
// A nil pointer is a cheap no-op.
//
// Semantics are last-writer-wins: there is a single process-wide hook.
// Constructing two Servers in one process is race-free, but the second New()
// replaces the first's hook, so denials from both route to the most recently
// installed audit recorder. Single-server-per-process is the normal
// deployment, and the hook only forwards 401/403 events to an audit log, so
// the shared-global trade-off is intentional.
var denialHook atomic.Pointer[denialFn]

// SetDenialHook installs h as the package-wide denial callback. Pass nil to
// disable. The store is atomic, so this is safe to call concurrently with
// request handling; in practice it is called once at server construction.
func SetDenialHook(h denialFn) {
	if h == nil {
		denialHook.Store(nil)
		return
	}
	denialHook.Store(&h)
}

func fireDenial(r *http.Request, status int, reason string) {
	if fn := denialHook.Load(); fn != nil {
		(*fn)(r, status, reason)
	}
}

// ParseBearerToken extracts the credential from an Authorization header
// value. It matches the "Bearer" scheme case-insensitively and tolerates
// surrounding whitespace (F-MW-002), so `bearer x`, `  Bearer  x  `, etc. are
// all accepted, while a header that is not a well-formed bearer credential
// returns ok=false — a deliberate reject rather than a silent fall-through to
// anonymous on a near-miss like `Bearertoken`.
func ParseBearerToken(authHeader string) (string, bool) {
	authHeader = strings.TrimSpace(authHeader)
	const scheme = "bearer"
	if len(authHeader) <= len(scheme) || !strings.EqualFold(authHeader[:len(scheme)], scheme) {
		return "", false
	}
	// The scheme must be delimited by whitespace so "Bearertoken" is not a
	// match.
	rest := authHeader[len(scheme):]
	if rest[0] != ' ' && rest[0] != '\t' {
		return "", false
	}
	token := strings.TrimSpace(rest)
	// A real credential has no internal whitespace; reject `Bearer ab cd`
	// rather than forwarding a multi-token string to the store (F-MW-001).
	if token == "" || strings.ContainsAny(token, " \t\r\n") {
		return "", false
	}
	return token, true
}

// ExtractAPIKey pulls the caller's key from the Authorization header (bearer
// token), the X-Api-Key header, the Azure `api-key` header, or Google's
// `x-goog-api-key` header, in that order. Empty on miss.
//
// The first source that carries a value decides, even if the key turns out to
// be wrong. New headers go last, so a request that already carries a key in an
// earlier one keeps resolving to the same principal.
//
// Google's `?key=` query parameter is deliberately not read: URLs end up in
// proxy and access logs, browser history and Referer headers, and a tenant key
// also works on the management API. Google's SDKs send the header.
func ExtractAPIKey(r *http.Request) string {
	if token, ok := ParseBearerToken(r.Header.Get("Authorization")); ok {
		return token
	}
	if v := strings.TrimSpace(r.Header.Get("X-Api-Key")); v != "" {
		return v
	}
	// Azure OpenAI SDKs (AzureOpenAI(api_key=...)) send the key as `api-key`.
	if v := strings.TrimSpace(r.Header.Get("api-key")); v != "" {
		return v
	}
	// Google Gen AI SDKs (genai.Client(api_key=...)) send it as `x-goog-api-key`.
	return strings.TrimSpace(r.Header.Get("x-goog-api-key"))
}

// SessionCookieName is the browser cookie carrying an opaque SSO session token
// (REF-08 slice D). Defined here (not in the server package) so the auth
// middleware and the SSO handlers — which live in different packages — agree
// without a server→tenancy import cycle.
const SessionCookieName = "mockagents_session"

// extractSessionToken returns the SSO session token from the request cookie, or
// "" when absent.
func extractSessionToken(r *http.Request) string {
	if c, err := r.Cookie(SessionCookieName); err == nil {
		return c.Value
	}
	return ""
}

// resolveBearer resolves a bearer credential to a Principal, routing by prefix:
// an SSO session token (mas_) goes through ResolveSession, anything else through
// the API-key path (Resolve). This lets a session token authenticate as a
// bearer — the GUI forwards its session cookie as a bearer, so the SSO and
// API-key credential models share one resolution path (REF-08 slice D, GUI).
func resolveBearer(store Store, r *http.Request, token string) (*Principal, error) {
	if IsSessionToken(token) {
		return store.ResolveSession(r.Context(), token)
	}
	return store.Resolve(r.Context(), token)
}

// bestEffortPrincipal resolves a principal from a bearer credential (API key or
// session token) or a session cookie without failing the request — used on skip
// routes so a present credential still attaches a principal but a bad/absent one
// proceeds anonymously.
func bestEffortPrincipal(store Store, r *http.Request) *Principal {
	if key := ExtractAPIKey(r); key != "" {
		if p, err := resolveBearer(store, r, key); err == nil {
			return p
		}
	}
	if token := extractSessionToken(r); token != "" {
		if p, err := store.ResolveSession(r.Context(), token); err == nil {
			return p
		}
	}
	return nil
}

// AuthMiddleware builds an HTTP middleware that requires a valid API
// key for every request. The skip predicate lets callers exempt routes
// that must remain unauthenticated (e.g. /api/v1/health probes used by
// load balancers).
func AuthMiddleware(store Store, skip func(*http.Request) bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if skip != nil && skip(r) {
				// Best-effort: a valid key or session still attaches the principal
				// so a skip route can self-check it, but a bad/absent credential
				// proceeds anonymously — skip routes (health probes, the LLM
				// endpoints) must never fail closed (F-MW-003).
				if p := bestEffortPrincipal(store, r); p != nil {
					r = r.WithContext(WithPrincipal(r.Context(), p))
				}
				next.ServeHTTP(w, r)
				return
			}
			// Per-source failure budget (audit M-09): a client that has burned
			// through its failed attempts is answered before the store — and
			// before bcrypt — is touched. The IP is trusted-proxy aware.
			ip := clientip.FromRequest(r)
			if ok, retry := authFailureAllowed(ip); !ok {
				fireDenial(r, http.StatusTooManyRequests, "too many failed authentications")
				w.Header().Set("Retry-After", strconv.Itoa(int(retry.Seconds())+1))
				writeAuthError(w, http.StatusTooManyRequests, "too many failed authentication attempts from this address; retry later")
				return
			}
			// Credential precedence: an API key (programmatic) first, then an SSO
			// session cookie (browser). Either resolves to the same Principal so
			// every downstream authz check is unchanged (REF-08 slice D).
			if key := ExtractAPIKey(r); key != "" {
				principal, err := resolveBearer(store, r, key)
				if err != nil {
					// A missing/wrong key or session is a 401; a store outage is a
					// 500 — fail closed. ErrNotFound is matched too for label
					// accuracy (F-MW-002).
					if errors.Is(err, ErrInvalidKey) || errors.Is(err, ErrInvalidSession) || errors.Is(err, ErrNotFound) {
						recordAuthFailure(ip)
						fireDenial(r, http.StatusUnauthorized, "invalid credential")
						writeAuthError(w, http.StatusUnauthorized, "invalid api key or session token")
						return
					}
					fireDenial(r, http.StatusInternalServerError, "auth store error")
					writeAuthError(w, http.StatusInternalServerError, "auth store error")
					return
				}
				next.ServeHTTP(w, r.WithContext(WithPrincipal(r.Context(), principal)))
				return
			}
			if token := extractSessionToken(r); token != "" {
				principal, err := store.ResolveSession(r.Context(), token)
				if err != nil {
					if errors.Is(err, ErrInvalidSession) || errors.Is(err, ErrNotFound) {
						recordAuthFailure(ip)
						fireDenial(r, http.StatusUnauthorized, "invalid session")
						writeAuthError(w, http.StatusUnauthorized, "invalid or expired session")
						return
					}
					fireDenial(r, http.StatusInternalServerError, "auth store error")
					writeAuthError(w, http.StatusInternalServerError, "auth store error")
					return
				}
				next.ServeHTTP(w, r.WithContext(WithPrincipal(r.Context(), principal)))
				return
			}
			recordAuthFailure(ip)
			fireDenial(r, http.StatusUnauthorized, "missing credentials")
			writeAuthError(w, http.StatusUnauthorized, "missing Authorization bearer token, X-Api-Key header, or session cookie")
		})
	}
}

// RequireRole wraps a handler so that only principals at or above the
// given role can execute it. 401 if the request is unauthenticated,
// 403 if the role is insufficient.
//
// It checks privilege LEVEL only — it does NOT verify that the caller owns the
// resource the request targets. Tenant-ownership scoping (e.g. that a path's
// {id} belongs to the caller's tenant) is the handler's responsibility
// (F-MW-007).
func RequireRole(required Role, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := PrincipalFrom(r.Context())
		if p == nil {
			fireDenial(r, http.StatusUnauthorized, "authentication required")
			writeAuthError(w, http.StatusUnauthorized, "authentication required")
			return
		}
		if !p.Role.AtLeast(required) {
			fireDenial(r, http.StatusForbidden,
				"role "+string(p.Role)+" insufficient; "+string(required)+" required")
			writeAuthError(w, http.StatusForbidden,
				"role "+string(p.Role)+" is insufficient; "+string(required)+" required")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeAuthError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("WWW-Authenticate", `Bearer realm="mockagents"`)
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]any{
			"type":    "authentication_error",
			"message": message,
		},
	})
}

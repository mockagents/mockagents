package server

import (
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/mockagents/mockagents/internal/engine"
	"github.com/mockagents/mockagents/internal/quota"
)

// isLLMProviderPath reports whether a request path is a model-provider LLM
// endpoint: OpenAI (/v1/chat/completions, /v1/responses, /v1/embeddings),
// Anthropic (/v1/messages), Gemini ({/v1,/v1beta}/models/{model}:generateContent
// and :streamGenerateContent), Ollama /api/chat, Bedrock Converse/ConverseStream,
// or the Azure OpenAI surface (the
// /openai/deployments/{id}/{chat/completions,embeddings} classic paths and the
// /openai/v1/... unified paths). It is the single source of truth for "this is
// quota-able/billable LLM traffic", shared by the quota and interaction-logging
// middleware so the two can never disagree about which routes count. The Gemini
// match is the two generate methods only: :countTokens is free on the real API,
// and /v1/models is also OpenAI's model listing.
func isLLMProviderPath(path string) bool {
	switch path {
	case "/v1/chat/completions", "/v1/responses", "/v1/embeddings", "/v1/messages", "/api/chat":
		return true
	case "/openai/v1/chat/completions", "/openai/v1/embeddings":
		return true
	}
	if model, ok := strings.CutPrefix(path, "/model/"); ok {
		cut := strings.LastIndexByte(model, '/')
		if cut < 0 {
			return false
		}
		id, action := model[:cut], model[cut+1:]
		return id != "" && (action == "converse" || action == "converse-stream")
	}
	if strings.HasPrefix(path, "/v1/models/") || strings.HasPrefix(path, "/v1beta/models/") {
		return strings.HasSuffix(path, ":generateContent") ||
			strings.HasSuffix(path, ":streamGenerateContent")
	}
	if strings.HasPrefix(path, "/openai/deployments/") {
		return strings.HasSuffix(path, "/chat/completions") ||
			strings.HasSuffix(path, "/embeddings")
	}
	return false
}

// isQuotaPath reports whether a request path is an LLM endpoint subject to
// per-tenant quotas. Management/health routes are never quota-limited.
func isQuotaPath(path string) bool { return isLLMProviderPath(path) }

// QuotaEnforce rejects requests that exceed a tenant's request-rate (429) or
// monthly-spend (402) cap (REF-08 slice C). It must run after the principal's
// tenant is on the context (inner of WithPrincipalTenantScope) and only acts on
// the LLM endpoints. A nil enforcer, a non-LLM path, or an empty tenant
// (single-tenant / anonymous traffic) passes through untouched.
func QuotaEnforce(enf *quota.Enforcer) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if enf == nil || !isQuotaPath(r.URL.Path) {
				next.ServeHTTP(w, r)
				return
			}
			tenantID := engine.TenantIDFromContext(r.Context())
			if tenantID == "" {
				next.ServeHTTP(w, r)
				return
			}
			if ok, retry := enf.AllowRequest(tenantID); !ok {
				// Ceil, not truncate: 1.9s as "1" makes a compliant client retry
				// early and collect a second 429 (audit L-27).
				secs := retryAfterSeconds(retry)
				if secs < 1 {
					secs = 1
				}
				w.Header().Set("Retry-After", strconv.Itoa(secs))
				writeJSON(w, http.StatusTooManyRequests, ProviderQuotaError{
					Error: providerError{
						Type:    "rate_limit_exceeded",
						Message: "tenant request-rate quota exceeded",
					},
				})
				return
			}
			if !enf.CheckSpend(tenantID) {
				writeJSON(w, http.StatusPaymentRequired, ProviderQuotaError{
					Error: providerError{
						Type:    "spend_quota_exceeded",
						Message: "tenant monthly spend quota exceeded",
					},
				})
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// ProviderQuotaError is the error shape the PROVIDER endpoints return when a
// quota rejects a request. Exported so the OpenAPI schema of the same name can
// be checked against it.
//
// Deliberately not ErrorResponse. These come back on /v1/chat/completions and
// /v1/messages, where an SDK is parsing the response — so they mimic the
// upstream `{"error": {"type", "message"}}` object, which is what those SDKs
// know how to surface. Flattening them to match the management API's envelope
// would make the rejection unreadable to the very clients it is aimed at.
type ProviderQuotaError struct {
	Error providerError `json:"error"`
}

type providerError struct {
	Type    string `json:"type"`
	Message string `json:"message"`
}

// retryAfterSeconds renders a wait as the whole-second Retry-After value,
// rounding UP and never below 1: 1.9s as "1" made a compliant client retry
// early and collect a second 429 (audit L-27).
func retryAfterSeconds(d time.Duration) int {
	secs := int(math.Ceil(d.Seconds()))
	if secs < 1 {
		secs = 1
	}
	return secs
}

package server

import (
	"net/http"
	"time"

	"github.com/mockagents/mockagents/internal/audit"
	"github.com/mockagents/mockagents/internal/tenancy"
)

// AuditHandlers serves GET /api/v1/audit. The route is mounted
// unconditionally when an audit store is configured; in multi-tenant
// mode the auth middleware ensures the caller carries at least a
// viewer role, and the route binding below further gates the list to
// admin role to keep the who-did-what surface private.
type AuditHandlers struct {
	Store audit.Store
}

// ListEvents handles GET /api/v1/audit.
//
// Query parameters:
//
//	kind    one of tenant.created|tenant.deleted|api_key.created|api_key.deleted|api_key.role_changed|api_key.rotated|agent.reloaded|agent.created|agent.updated|agent.deleted|pipeline.saved|auth.denied
//	actor   exact-match actor name (e.g. "bootstrap-admin")
//	since   RFC3339 timestamp; returns events with timestamp >= since
//	limit   max rows to return (default 100, max 1000)
func (h *AuditHandlers) ListEvents(w http.ResponseWriter, r *http.Request) {
	if h.Store == nil { // defensive, mirrors costs/pipelines (F-AU-001)
		writeError(w, http.StatusServiceUnavailable, "audit logging is not enabled")
		return
	}
	q := audit.Query{
		Kind:  audit.EventKind(r.URL.Query().Get("kind")),
		Actor: r.URL.Query().Get("actor"),
	}
	// Tenant isolation (X-SEC-002): in multi-tenant mode the route is
	// admin-gated and every caller carries a principal, so scope the read
	// to the caller's own tenant — a tenant admin must not see another
	// tenant's audit trail. The platform role is the cross-tenant operator
	// and reads the whole trail: auth.denied events carry no tenant (the
	// caller was never authenticated), so scoping the platform operator too
	// left the brute-force trail visible to nobody (audit L-10). In
	// single-tenant mode there is no principal and the full local-dev view is
	// returned unfiltered.
	if p := tenancy.PrincipalFrom(r.Context()); p != nil && p.TenantID != "" && p.Role != tenancy.RolePlatform {
		q.ActorTenant = p.TenantID
	}
	if q.Kind != "" && !q.Kind.Valid() {
		writeError(w, http.StatusBadRequest, "unknown kind; try one of: tenant.created, tenant.deleted, api_key.created, api_key.deleted, api_key.role_changed, api_key.rotated, agent.reloaded, agent.created, agent.updated, agent.deleted, pipeline.saved, auth.denied")
		return
	}
	if since := r.URL.Query().Get("since"); since != "" {
		t, err := time.Parse(time.RFC3339, since)
		if err != nil {
			writeError(w, http.StatusBadRequest, "since must be RFC3339: "+err.Error())
			return
		}
		q.Since = t
	}
	if limit := r.URL.Query().Get("limit"); limit != "" {
		n, ok := parseBoundedInt(w, limit, "limit", 0, maxListLimit)
		if !ok {
			return
		}
		q.Limit = n
	}

	events, err := h.Store.List(r.Context(), q)
	if err != nil {
		writeServerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, listOf(events))
}

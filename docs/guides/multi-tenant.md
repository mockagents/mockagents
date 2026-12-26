# Multi-Tenant Mode & Control-Plane Operations

## Credential authority and revocation

Key mutations authorize both caller and target. Tenant admins may manage
ordinary keys in their tenant, but cannot rotate, demote, delete, or
bulk-rotate a platform key. Platform operations require a platform caller. The
store repeats target-role and credential-version checks inside the mutation
transaction; concurrent drift fails the operation and bulk rotation is atomic.

Cached authentication still checks the authoritative store for existence,
tenant, role, and credential version. Rotation, deletion, or demotion takes
effect on the next authorization lookup on every instance sharing the store. A
request authorized before commit may finish. Authority-store outages fail
closed. Drain older instances during rollout before relying on these semantics.
SQLite and PostgreSQL add and backfill `credential_version` at startup.

MockAgents includes an optional SaaS-style control plane: API-key auth, tenants,
RBAC, key rotation, and an audit log over the management API (`/api/v1/*`).

> **You do not need any of this for the core use case.** Single-tenant mode is
> the default — run `mockagents start` and the management API is open, exactly
> like a local dev tool. This guide is for platform/DevEx teams running a shared
> MockAgents instance for many users. The provider endpoints
> (`/v1/chat/completions`, `/v1/messages`, Gemini `generateContent`) **never
> require a MockAgents credential** in either mode. In multi-tenant mode they
> still recognize one; see [Provider endpoints](#provider-endpoints).

## Enabling multi-tenant mode

It is opt-in — set `MOCKAGENTS_MULTI_TENANT=1` before `mockagents start` to
enable it. When the flag is off everything behaves exactly as today.

On first boot with the flag set, MockAgents creates a `default` tenant and a
`bootstrap-admin` API key with the `platform` role. The plaintext is never
written to the log stream (in a container, stderr is the pod log and ends up in
every log aggregator). You receive it one of two ways:

- **Supply it yourself** with `MOCKAGENTS_BOOTSTRAP_KEY=mak_<8 hex>_<secret>`
  (secret: 24+ URL-safe base64 characters). This is the path for Kubernetes,
  where the value comes from a Secret. Nothing secret is printed.
- **Let MockAgents generate it.** The key is written, mode 0600, to
  `MOCKAGENTS_BOOTSTRAP_KEY_FILE` (default `<MOCKAGENTS_DATA_DIR>/bootstrap-admin.key`)
  and stderr shows only the path and the public prefix:

  ```
  ================================================================
  MockAgents multi-tenant mode enabled.
  Bootstrap platform key (prefix mak_1c3a9e0f) written to:
    /data/bootstrap-admin.key
  Read it once, store it in your password manager, then delete the file.
  Use it via:  Authorization: Bearer <key>   or   X-Api-Key: <key>
  ================================================================
  ```

  If that file cannot be written (read-only filesystem), startup fails with
  instructions instead of falling back to printing the secret.

The key is bcrypt-hashed immediately, so it cannot be read back. If you lose it,
delete its row and bootstrap again:
[Recovering a lost platform key](../../site/docs/guides/operations.md#recovering-a-lost-platform-key).

A variable that is set but not valid (`MOCKAGENTS_MULTI_TENANT=maybe`,
`MOCKAGENTS_PORT=808O`, `MOCKAGENTS_DEFAULT_RATE_PER_SEC=10rps`) is a startup
error, never a silent default. Booleans accept `1/0`, `true/false`, `yes/no`,
`on/off`. The [configuration reference](../../site/docs/reference/configuration.md)
lists every variable, and the five that are parsed leniently.

## Roles & route authorization

Four roles, ordered by privilege: `viewer` < `editor` < `admin` < `platform`.
**`platform`** is the cross-tenant operator role and the only one allowed to
manage the tenant *collection*; it is minted **only** by the CLI bootstrap, and
the management API refuses to assign it — so a per-tenant `admin` cannot
self-escalate. Bootstrap creates a platform key only while none exists, so a
deployment has one at a time. Roles gate the control-plane routes, and `viewer`
means any valid credential:

| Route                                     | Min role |
| ----------------------------------------- | -------- |
| `GET  /api/v1/health`                     | open     |
| `GET  /api/v1/ready`                      | open     |
| `GET  /api/v1/identity`                   | viewer   |
| `GET  /api/v1/agents[/{name}]`            | viewer   |
| `GET  /api/v1/logs[/{id}]`, `/api/v1/logs/stream` | viewer |
| `GET  /api/v1/costs`, `/api/v1/quota`     | viewer   |
| `GET  /metrics`                           | platform |
| `GET  /api/v1/pipelines[/{name}]`         | viewer   |
| `POST /api/v1/pipelines/{name}/run`       | viewer   |
| `POST /api/v1/agents/{name}/reload`       | editor   |
| `POST /api/v1/agents` (create)            | editor   |
| `PUT  /api/v1/agents/{name}` (replace)    | editor   |
| `DELETE /api/v1/agents/{name}`            | editor   |
| `POST /api/v1/keys/me/rotate`             | viewer   |
| `POST /api/v1/keys/me/burn`               | viewer   |
| `GET  /api/v1/tenants/{id}/keys`          | editor   |
| `POST /api/v1/config/validate`            | editor   |
| `PUT  /api/v1/pipelines/{name}`           | platform |
| `POST /api/v1/tenants/{id}/keys`          | admin    |
| `POST /api/v1/tenants/{id}/keys/rotate`   | admin    |
| `PATCH /api/v1/keys/{id}`                 | admin    |
| `POST /api/v1/keys/{id}/rotate`           | admin    |
| `DELETE /api/v1/keys/{id}`                | admin    |
| `DELETE /api/v1/logs` (purge tenant log)   | admin    |
| `GET  /api/v1/audit`                      | admin    |
| `GET  /api/v1/logs/stream/metrics`        | admin    |
| `GET  /api/v1/tenants`                    | platform |
| `POST /api/v1/tenants`, `DELETE ...`      | platform |
| `PUT  /api/v1/tenants/{id}/quota`         | platform |

A tenant or key that belongs to someone else answers `404`, not `403`, to
anyone below `platform`. An admin who targets the platform key gets `403`.

Agent reload has an additional ownership check beyond the role floor. An
`editor` (or higher tenant role) may reload an agent owned by the caller's own
tenant. Shared global agents are visible as fallbacks, but only a `platform`
caller may reload them in multi-tenant mode. Targets outside the caller's
reload scope return `404` so the mutation endpoint does not disclose foreign
agent names. In the default single-tenant mode there is no role gate, and
reload remains available for the unowned global agents used by that mode.

Creating, replacing and deleting an agent always acts on the caller's own
tenant, the platform operator included. Two tenants can each own an agent with
the same name. A tenant's file is stored as `<tenant-id>.<name>.yaml`, and its
own agent is used ahead of a shared global one of that name. Shared agents come
from files in the agents directory; no API call creates, replaces or deletes
one in this mode.

### Provider endpoints

**The provider endpoints (`/v1/chat/completions`, `/v1/messages`, `/v1/models`,
`/v1/engines/*` and the rest) deliberately accept requests without a
credential** — clients send their own provider API keys which MockAgents
ignores, and forcing a second layer of credentials would break every existing
SDK.

If the key a client sends *is* a valid MockAgents key, the request belongs to
that key's tenant: the tenant's own agents are found first, its rate and spend
quotas apply, and the interaction is logged under it. Send it wherever the SDK
puts its API key: `Authorization: Bearer`, `x-api-key`, Azure's `api-key` or
Google's `x-goog-api-key`. A key that is missing, unknown or revoked is not an
error here. The request runs as anonymous traffic: shared agents only, no quota,
and log rows that no key can read through the API.

The headers are read in the order `Authorization`, `X-Api-Key`, `api-key`,
`x-goog-api-key`, and the first one present decides: a wrong key there is not
rescued by a valid key in a later header. To check a key, call
`GET /api/v1/identity` with it, which answers 401 if the key is wrong. The
[multi-tenancy page](../../site/docs/guides/multi-tenancy.md#two-kinds-of-request)
shows how to pass the key in each SDK.

The `?key=` query parameter that Google's REST API accepts is deliberately
ignored. URLs are written to proxy and access logs, and a tenant key works on the
management API too. Send `x-goog-api-key` instead; a caller that only sets
`?key=` is anonymous.

`GET /api/v1/identity` reports the calling principal and what it may do:

```json
{
  "mode": "multi_tenant",
  "authenticated": true,
  "tenant_id": "ten_e4f5beaddf4a833b",
  "key_id": "key_ac0f3545f968c1d4",
  "role": "editor",
  "capabilities": ["agents.read", "agents.write", "pipelines.run.write"],
  "server": { "version": "0.5.0" }
}
```

(The real capability list is longer.) It carries **no secret** — `key_id` is an
identifier, never key material.
It is open to every authenticated role on purpose: a viewer must be able to
discover its own identity, and a client that cannot do so ends up probing a
privileged endpoint to guess its role. An anonymous caller still gets 401.

Capabilities are derived from the role-floor table above **intersected with
the routes this process actually mounts** — `/api/v1/audit` and
`/api/v1/costs` only exist when their stores are configured — so an
advertised capability never names a route that would 404. They are advisory,
for deciding what a UI renders; every request is still authorized server-side.

Pipeline list, ordinary detail, and run requests resolve the caller's tenant
first and then an unowned global fallback. An authenticated platform operator
can add `?owner=<tenant-id>` to pipeline GET or PUT to select one exact owner,
or `?owner=` to select an unowned global that is shadowed by a same-named owned
definition. The server authorizes the resolved principal independently of this
selector; explicit selection never falls back to another owner.

`GET /api/v1/health` and `GET /api/v1/ready` are unauthenticated for the same
class of reason: a kubelet or load balancer carries no API key, and gating the
probes would take every pod out of rotation. Neither response names an agent or
tenant. `GET /metrics` is **not** in that group — agent
and scenario names appear there as metric labels — so a Prometheus scrape
config needs the platform key:

```yaml
# prometheus.yml
scrape_configs:
  - job_name: mockagents
    authorization: { credentials_file: /etc/prometheus/mockagents.key }
    static_configs:
      - targets: ["mockagents:8080"]
```

There is no narrower credential for scraping. The file holds the same key that
can delete tenants, so keep it readable by Prometheus only.

## Rotation and role changes

`POST /api/v1/keys/{id}/rotate` regenerates an existing key's secret in place.
The key id, name, role, and tenant stay stable so every consumer that references
the key by id keeps working — only the plaintext changes. The old hash is
replaced atomically inside a transaction, the auth cache is flushed, and an
`api_key.rotated` audit event is emitted with both the old and new prefixes so
operators can correlate a rotation with a specific compromised credential.
`PATCH /api/v1/keys/{id}` changes the role with the same audit semantics.

Rotation has no overlap period: the old secret stops working at once. For the
platform key, that means Prometheus scrapes fail from the rotation until its
credentials file is updated. Do not `PATCH` the platform key to a lower role.
The server allows it, and nothing but a restart, which bootstraps a new platform
key, undoes it.

## Audit logging

Every control-plane mutation (tenants, API keys, agent and pipeline writes,
agent reloads) and every rejected management request is appended to a dedicated SQLite file (`.mockagents-audit.db`)
and exposed for query at `GET /api/v1/audit`. Audit is always on — there's no
flag to enable it because the cost is a handful of SQLite writes per admin
action, or per denied request. Events are written in the background, so a flood of
requests can drop some, with a warning in the log. Set
`MOCKAGENTS_AUDIT_MAX_ROWS` to bound the file.

```bash
# Fetch all recent events
curl -H "Authorization: Bearer $ADMIN_KEY" http://localhost:8080/api/v1/audit

# Filter by kind + time window
curl -H "Authorization: Bearer $ADMIN_KEY" \
  "http://localhost:8080/api/v1/audit?kind=api_key.created&since=2026-04-13T00:00:00Z&limit=50"
```

Supported `kind` values: `tenant.created`, `tenant.deleted`, `api_key.created`,
`api_key.deleted`, `api_key.role_changed`, `api_key.rotated`, `agent.reloaded`,
`agent.created`, `agent.updated`, `agent.deleted`, `pipeline.saved`,
`auth.denied`. Any other value is a `400`. Additional filters: `actor`
(exact-match actor name, which is the key id), `since`
(RFC3339 lower bound), `limit` (default 100, max 1000).

Each event records the authenticated principal's tenant id, key id, role, and
remote IP. In single-tenant mode the actor is `"anonymous"`. Plaintext API keys
are never written to the audit log — the `api_key.created` event carries only
the key's opaque id, its public prefix, its name, and its role.

When multi-tenant mode is enabled, `GET /api/v1/audit` requires the admin role;
in single-tenant mode it is open (matching the rest of the management API). An
admin sees its own tenant's events. A platform caller sees all of them,
including denied requests that carried no valid key and so belong to no tenant.

Interaction logs and costs have no such cross-tenant view: every caller, the
platform operator included, sees only its own tenant's. Run `mockagents logs` on
the host to read everything.

## Quotas, Postgres and SSO

- **Quotas.** `MOCKAGENTS_DEFAULT_RATE_PER_SEC`, `MOCKAGENTS_DEFAULT_RATE_BURST`
  and `MOCKAGENTS_DEFAULT_MONTHLY_SPEND_USD` set the limits for every tenant, and
  `PUT /api/v1/tenants/{id}/quota` overrides them for one. Over the rate is a
  `429` with `Retry-After`; over the spend cap is a `402`. Spend is estimated
  from the pricing table and includes generated streams, even when the client
  does not request usage frames.
- **Postgres.** `MOCKAGENTS_TENANCY_DSN` moves tenants, keys, SSO sessions, quota
  overrides and monthly spend from `.mockagents-tenancy.db` to a Postgres
  database that several replicas can share.
- **SSO.** Setting the `MOCKAGENTS_OIDC_*` variables adds an OpenID Connect login
  at `/auth/login`. A user is created on first login, in the tenant that
  `MOCKAGENTS_OIDC_DOMAIN_MAP` gives for its verified email domain, and works
  through a session cookie instead of a key.

The variables are in the
[configuration reference](../../site/docs/reference/configuration.md), the
routes in the [management API guide](../../site/docs/guides/management-api.md),
and running it day to day in the
[operations guide](../../site/docs/guides/operations.md).

## What it does not do

- **Share anything but tenancy between replicas.** Agents written through the
  API, sessions, interaction logs, the audit trail and rate-limit counters are
  per process, even with Postgres. A quota override reaches the other replicas
  only when they restart.
- **Migrate SQLite to Postgres.** Switching `MOCKAGENTS_TENANCY_DSN` on starts
  with an empty store and a new platform key.
- **Mint a second platform key**, or a read-only one for metrics.
- **Clean up after a deleted tenant.** Its keys stop working, but its agent files
  and interaction rows stay.
- **Bill anyone.** Spend is an estimate for capping mock traffic, not an invoice.

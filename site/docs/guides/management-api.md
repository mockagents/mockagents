# Management API

The management API provides server introspection and control. All endpoints are prefixed with `/api/v1/`.

> **Authentication.** In single-tenant mode (default) the management API is open.
> With `MOCKAGENTS_MULTI_TENANT=1`, every route except `/api/v1/health` and
> `/api/v1/ready` requires an API key (`Authorization: Bearer <key>` or
> `X-Api-Key: <key>`) or an SSO session, whose role meets the route's floor:
> `viewer < editor < admin < platform`. The `platform` role (bootstrap-only) is
> the only one allowed to manage the tenant *collection*, set quotas, write
> pipelines and scrape `/metrics`. A missing or invalid credential is `401`; a
> valid one below the floor is `403`. The full machine-readable contract is in
> [`docs/api-spec.yaml`](https://github.com/mockagents/mockagents/blob/main/docs/api-spec.yaml).

> **Provider endpoints never require a MockAgents credential**, in either mode,
> so an SDK's placeholder key keeps working. In multi-tenant mode a *valid*
> MockAgents key sent to one of them still counts: the request resolves that
> tenant's agents before the global ones, spends that tenant's quota, and is
> logged under that tenant. A missing or unrecognized key is treated as
> anonymous: global agents only, unmetered.

Repeated bad credentials are throttled per client address. The default allows 30
failures a minute (`MOCKAGENTS_AUTH_FAILURES_PER_MINUTE`); past that, every
authenticated route answers `429` with `Retry-After` for that address, even with
a valid key. Error bodies from the authentication layer are
`{"error":{"message":"…","type":"authentication_error"}}`; handlers use
`{"error":"…"}`.

## Try the examples locally

Install the [CLI](../getting-started/installation.md). From a repository checkout,
run `mockagents start --agents-dir examples`. Keep it running and issue the
requests in a second terminal. The examples that refer to `customer-support-agent`
use its management name. For write operations, use a disposable copy of the fixtures.

## Health Check

```
GET /api/v1/health
```

```bash
curl http://127.0.0.1:8080/api/v1/health
```

```json
{ "status": "ok", "version": "0.5.0", "uptime": "5m32.1s", "uptime_seconds": 332, "agents_loaded": 23 }
```

Always `200` while the process is up, and always unauthenticated.

## Readiness

```
GET /api/v1/ready
```

```json
{ "status": "ready", "checks": [ { "name": "draining", "status": "ok" }, { "name": "fixtures", "status": "ok" }, { "name": "log_store", "status": "ok" } ] }
```

`503` with `"status": "not_ready"` when a check fails; the failing entry carries
an `error`. Always unauthenticated. [Observability](observability.md#liveness-vs-readiness)
explains each check and how to wire the probes.

## Identity

```
GET /api/v1/identity              # any valid key or session
```

Reports who the caller is and which management operations this process will let
it perform. In single-tenant mode it answers `"mode": "local"`,
`"authenticated": false`, `"role": null` and every mounted capability. In
multi-tenant mode it adds `tenant_id` and `key_id`, and `capabilities` is cut to
the caller's role:

```json
{
  "mode": "multi_tenant",
  "authenticated": true,
  "tenant_id": "ten_e4f5beaddf4a833b",
  "key_id": "key_ec8a028aa511c3a5",
  "role": "viewer",
  "capabilities": ["agents.read", "costs.read", "health.read", "identity.read", "keys.me.burn.write", "keys.me.rotate.write", "logs.read", "logs.stream.read", "pipelines.read", "pipelines.run.write", "quota.read", "ready.read"],
  "server": { "version": "0.5.0" }
}
```

For an SSO session `key_id` is the user id (`usr_…`). No secret is returned.

## Metrics

```
GET /metrics                      # platform in multi-tenant mode
```

Prometheus text format, mounted at the server root rather than under `/api/v1`.
See [Observability](observability.md#prometheus-metrics).

## List Agents

```
GET /api/v1/agents
```

```bash
curl http://127.0.0.1:8080/api/v1/agents
```

```json
[
  {
    "name": "customer-support-agent",
    "description": "Mock of the customer support AI agent",
    "model": "gpt-4o",
    "protocol": "openai-chat-completions",
    "scenario_count": 3,
    "tool_count": 2,
    "tags": ["support", "production", "tier-1"],
    "effective_revision": "630927a16f54a299…",
    "persistence": "file",
    "file": "customer-support-agent.yaml"
  }
]
```

`persistence` says whether a restart keeps this agent: `file` (backed by the
named file), `runtime` (in memory only) or `missing` (its file has been removed
since it was loaded). `effective_revision` is a hash of the definition being
served, abbreviated here.

## Get Agent Detail

```
GET /api/v1/agents/{name}
```

```bash
curl http://127.0.0.1:8080/api/v1/agents/customer-support-agent
```

Returns the full agent definition as JSON, or as YAML with
`Accept: application/yaml`. An unknown name is `404`, and the body lists the
visible names in `available_agents`.

Three headers describe the revision:

| Header | Meaning |
|--------|---------|
| `ETag` | Revision of the editable definition. Echo it as `If-Match` on `PUT`. |
| `X-Mockagents-Revision-Effective` | Hash of the definition being served, defaults applied. Same value as `effective_revision` in the list. |
| `X-Mockagents-Revision-Source` | Hash of the backing file's bytes. |

## Reload Agent

```
POST /api/v1/agents/{name}/reload
```

Re-reads the agent's YAML file from disk, re-validates, and replaces the in-memory definition.

```bash
curl -X POST http://127.0.0.1:8080/api/v1/agents/customer-support-agent/reload
```

```json
{ "status": "reloaded", "agent": "customer-support-agent" }
```

The file it re-reads is the one that agent was loaded from, not whichever
document in the directory happens to share the name. If that file no longer
defines this agent, because it was renamed or moved to another tenant, the
reload fails with `409` instead of registering a different definition. Reload
also takes the same lock as create, replace and delete, so it cannot interleave
with them and bring back an agent a concurrent `DELETE` just removed.

`404` means the agent is not loaded, or is loaded but has no backing file; `400`
means the file could not be read or no longer validates, and the running
definition is left alone. Editor role. In multi-tenant mode an editor or admin
can reload only agents its own tenant owns; global agents take the `platform`
role, and anyone else gets `404` for them.

## Create Agent

```
POST /api/v1/agents
```

Registers a **new** agent at runtime — it serves immediately, no restart. The
body is a YAML or JSON `Agent` definition (same schema as a file on disk); it is
run through the same validator the CLI uses. When the server was started with an
agents directory, the definition is also persisted there so it survives a
restart. Returns `409` if an agent of that name already exists (use `PUT` to
replace), or if the file it would be written to already holds a different
definition. Requires the **editor** role in multi-tenant mode.

```bash
curl -X POST http://127.0.0.1:8080/api/v1/agents \
  -H 'Content-Type: application/yaml' --data-binary @my-agent.yaml
```

```json
{ "status": "created", "agent": "my-agent", "persisted": true, "file": "my-agent.yaml", "revision": "c4694b78…" }
```

`revision` is the new `ETag`, which the response also carries as a header.

## Create or Replace Agent

```
PUT /api/v1/agents/{name}
```

Create-or-replace (upsert). The path `{name}` is authoritative — the body's
`metadata.name` must match. Replacing an existing agent is live immediately. The
response `status` is `created` (HTTP 201) for a new agent or `updated` (HTTP
200) for a replacement. Editor role.

```bash
curl -X PUT http://127.0.0.1:8080/api/v1/agents/my-agent \
  -H 'Content-Type: application/json' --data-binary @my-agent.json
```

Without a precondition header the write is unconditional: the last one wins. To
avoid overwriting someone else's edit, send back the `ETag` you loaded:

| Header | Effect |
|--------|--------|
| `If-Match: "<etag>"` | `412` if the agent has changed since, or no longer exists |
| `If-Match: *` | `412` if the agent does not exist |
| `If-None-Match: *` | `412` if the agent already exists (create only) |

When the agent exists, a `412` carries its current `ETag`.

```bash
ETAG=$(curl -sD - -o /dev/null http://127.0.0.1:8080/api/v1/agents/my-agent \
  | awk 'tolower($1)=="etag:" {print $2}' | tr -d '\r')
curl -X PUT http://127.0.0.1:8080/api/v1/agents/my-agent \
  -H "If-Match: $ETAG" --data-binary @my-agent.json
```

## Delete Agent

```
DELETE /api/v1/agents/{name}
```

Removes the agent from the engine (it stops serving immediately) and **deletes
the file it was loaded from**, including a file you wrote by hand. Add
`?keep_file=true` to unregister the agent and leave the file; it comes back on
the next restart. Returns `404` if the caller's tenant owns no such agent:
unlike reads, delete never falls back to a global agent. Editor role.

```bash
curl -X DELETE http://127.0.0.1:8080/api/v1/agents/my-agent
```

```json
{ "status": "deleted", "agent": "my-agent", "persisted": true, "file": "my-agent.yaml" }
```

Here `persisted` means the delete reached the disk. It is `false`, with no
`file`, when no file was removed.

> Validation, ownership, and audit: a write that fails validation returns `422`
> with the same error report as `POST /api/v1/config/validate` and changes
> nothing. That includes an unknown or misspelled field. A body that is not
> parseable YAML or JSON, an invalid name, or a name that does not match the path
> is `400`; a body over 1 MiB is `413`. In multi-tenant mode the new agent is
> owned by the caller's tenant (a body-supplied `tenant_id` is ignored) and
> stored as `<tenant-id>.<name>.yaml`, so two tenants can each own an agent of
> the same name. A `platform` caller writes to its own tenant too: with tenancy
> on, no API call creates, replaces or deletes a *global* agent, so manage those
> as files in the agents directory. Every create/replace/delete is recorded in
> the audit log (`agent.created` / `agent.updated` / `agent.deleted`).

## List Interaction Logs

```
GET /api/v1/logs
```

**Query Parameters:**

| Parameter | Type | Default | Description |
|-----------|------|---------|-------------|
| `agent` | string | | Filter by agent name |
| `session_id` | string | | Filter by exact session ID |
| `session_prefix` | string | | Filter by the start of the session ID; ignored when `session_id` is set |
| `since` | string | | RFC 3339 timestamp lower bound |
| `until` | string | | RFC 3339 timestamp upper bound |
| `limit` | int | 50 | Max results, newest first; anything above 1000 returns 1000 |
| `offset` | int | 0 | Pagination offset |
| `fields` | string | | `meta` drops the request and response bodies from every row |

```bash
curl "http://127.0.0.1:8080/api/v1/logs?agent=customer-support-agent&limit=10"
```

A malformed `since`, `until`, `limit` or `offset` is `400`. Each listed row also
carries `prompt_tokens`, `completion_tokens`, `model` and `cost_usd`, worked out
from saved stream counts or a stored JSON response. The live feed uses the same
calculation. Older streams with no saved usage still show zero tokens and cost.

`session_prefix` is how you find a pipeline run: each node logs under
`<session>::<pipeline>::<node>`, with `"source": "pipeline"` and no HTTP method,
path or status.

In multi-tenant mode every log and cost route returns only the caller's own
tenant, and that includes `platform` callers. Rows from anonymous provider
traffic belong to no tenant, so no key can read them through the API.

## Get Log Detail

```
GET /api/v1/logs/{id}
```

Returns full request/response bodies for a single interaction, without the token
and cost fields the list adds. `404` if the row does not exist or belongs to
another tenant.

```bash
curl http://127.0.0.1:8080/api/v1/logs/42
```

## Clear Logs

```
DELETE /api/v1/logs               # admin
```

Deletes every row the caller can see: the whole log in single-tenant mode, the
caller's own tenant otherwise. It takes no filters; query parameters are ignored.

```bash
curl -X DELETE http://127.0.0.1:8080/api/v1/logs
```

```json
{ "deleted_count": 150 }
```

## Live Log Feed (SSE)

```
GET /api/v1/logs/stream            # text/event-stream — one frame per new row
GET /api/v1/logs/stream/metrics    # admin: subscriber drop counts + buffer use
```

New interaction rows are pushed sub-second after the SQLite write. The web
console subscribes to this for its live feed. The stream carries three things:

- `event: log`: one row, in the same shape as the log list.
- `event: dropped`: `{"count":N,"new":M}` when this subscriber fell behind and
  rows were skipped. Re-read the list to fill the gap.
- `:heartbeat`: a comment every 15 seconds, so idle proxies keep the connection.

If the interaction log could not be opened at startup, every log route answers
`503`.

## Costs

```
GET /api/v1/costs?since=<rfc3339>&until=<rfc3339>&agent=<name>&limit=1000   # viewer
```

Aggregates interaction-log usage against the configured price table; returns
totals plus by-model and by-agent breakdowns. Tenant-scoped in multi-tenant mode.

```json
{
  "window": {},
  "total_requests": 2,
  "total_prompt_tokens": 2,
  "total_completion_tokens": 32,
  "total_cost_usd": 0.000325,
  "by_model": [ { "key": "gpt-4o", "requests": 2, "prompt_tokens": 2, "completion_tokens": 32, "cost_usd": 0.000325 } ],
  "by_agent": [ { "key": "code-assistant", "requests": 2, "prompt_tokens": 2, "completion_tokens": 32, "cost_usd": 0.000325 } ]
}
```

`limit` is the number of rows *scanned*, not a page size: 1000 by default, 10000
at most. If more rows match, the totals cover only the newest `limit` of them and
nothing in the response says so; narrow the window for an exact figure. Usage
comes from saved stream counts or JSON responses. With `MOCKAGENTS_LOG_BODIES=none`,
stream estimates remain available. JSON responses without saved bodies count as
requests with zero tokens. Rows missing a model appear under `(unknown)`.

## Audit Log

```
GET /api/v1/audit?kind=<kind>&actor=<name>&since=<rfc3339>&limit=100   # admin
```

Append-only control-plane events. `kind` is one of `tenant.created`,
`tenant.deleted`, `api_key.created`, `api_key.deleted`, `api_key.role_changed`,
`api_key.rotated`, `agent.reloaded`, `agent.created`, `agent.updated`,
`agent.deleted`, `pipeline.saved`, `auth.denied`; anything else is `400`. `limit`
defaults to 100 and is capped at 1000.

`actor` matches the event's actor name exactly. In multi-tenant mode that is the
**key id** (`key_…`), not the key's display name; unauthenticated callers and
single-tenant mode are `anonymous`. An admin sees events caused by its own
tenant's keys. A platform caller sees all of them, including the `auth.denied`
events from callers that never authenticated.

## Pipelines

```
GET /api/v1/pipelines             # list kind:Pipeline documents
GET /api/v1/pipelines/{name}      # detail incl. DAG nodes + edges
POST /api/v1/pipelines/{name}/run # viewer — execute and return ordered nodes
PUT /api/v1/pipelines/{name}      # platform — update a pipeline with If-Match
```

List, detail, and run resolve the authenticated tenant's pipeline first, then
an unowned global with the same name. Platform operators can inspect or update
one exact owner with `GET|PUT /api/v1/pipelines/{name}?owner=<tenant-id>`; use
`?owner=` to select an unowned global hidden by a same-named owned definition.
An explicit owner never falls back. PUT must use the ETag returned by GET with
the same selector, and the request body must preserve `metadata.tenant_id`.

Execute with `{"input":"...","session_id":"optional"}`. When `session_id`
is omitted, the server isolates the run with its request ID. An unknown body
field or an empty `input` is `400`. Successful runs
return the ordered node results. If a node fails, the API returns 422 with an
`error`, a `code` (`missing_dependency`, `invalid_pipeline` or `node_failed`) and
the partial `result` so callers can diagnose the trajectory.

`PUT` takes a complete JSON definition, updates pipelines that already exist
(an unknown name is `404`), and answers `428` without an `If-Match` header, `412`
when the ETag is stale and `422` when the definition does not validate. The
`owner` selector is `401` in single-tenant mode, where no caller is
authenticated.

## Config Validation

```
POST /api/v1/config/validate      # editor — body is a YAML document
```

Runs the same validator as `mockagents validate` and returns `{ ok, kind, errors }`.
The status is `200` whether or not the document is valid, so check `ok`. The body
is raw YAML or JSON, or a `{"yaml": "…"}` wrapper; over 1 MiB is `413`.

## Multi-tenant Control Plane

Available when `MOCKAGENTS_MULTI_TENANT=1`; in single-tenant mode these routes
are not mounted and answer `404`. Plaintext keys are returned **exactly
once** on mint/rotate.

| Method & Path | Min role | Description |
|---------------|----------|-------------|
| `GET /api/v1/tenants` | platform | List tenants |
| `POST /api/v1/tenants` | platform | Create a tenant |
| `DELETE /api/v1/tenants/{id}` | platform | Delete a tenant (cascades to keys) |
| `GET /api/v1/tenants/{id}/keys` | editor | List a tenant's keys (no secret) |
| `POST /api/v1/tenants/{id}/keys` | admin | Mint a key |
| `POST /api/v1/tenants/{id}/keys/rotate` | admin | Bulk-rotate (`?except=self`) |
| `PATCH /api/v1/keys/{id}` | admin | Change a key's role |
| `POST /api/v1/keys/{id}/rotate` | admin | Rotate a key's secret in place |
| `DELETE /api/v1/keys/{id}` | admin | Delete a key |
| `POST /api/v1/keys/me/rotate` | viewer | Self-service rotation |
| `POST /api/v1/keys/me/burn` | viewer | Rotate without returning plaintext |

A role floor is not the only check. Admins and editors act inside their own
tenant and get `404` for anyone else's tenant or key, and an admin who targets a
platform key gets `403`. A platform caller can use any tenant's
`/api/v1/tenants/{id}/…` routes; on `/api/v1/keys/{id}` it must also name the
owner, because the path does not: `PATCH /api/v1/keys/{id}?tenant=<tenant-id>`.

The mintable roles are `viewer`, `editor` and `admin`; anything else, `platform`
included, is `400`. Creates return `201`, deletes and `burn` return `204`, and a
rotation that loses a race with another one returns `409`. An SSO session is not
an API key, so the `keys/me` routes answer `404` for it. Deleting a tenant
removes its keys, users and quota, but not its agent files or its log rows.

> **Do not `PATCH` your platform key's role.** Nothing stops you, and no API call
> can raise it again. See
> [Recovering a lost platform key](operations.md#recovering-a-lost-platform-key).

### SSO login

Mounted when OIDC is configured (see the
[configuration reference](../reference/configuration.md)):

```
GET  /auth/login                      # redirect to the identity provider
GET  /auth/callback                   # complete the flow, set the session cookie, redirect to /
POST /auth/logout                     # revoke the session and clear the cookie
```

The session is an HttpOnly `mockagents_session` cookie holding a `mas_…` token,
which also works as a bearer token. An address whose domain is not in
`MOCKAGENTS_OIDC_DOMAIN_MAP` gets `403`.

### Quotas

```
GET /api/v1/quota                     # viewer: caller's rate + monthly-spend quota and usage
PUT /api/v1/tenants/{id}/quota        # platform: set a per-tenant override (persisted)
```

```bash
curl -X PUT -H "Authorization: Bearer $PLATFORM_KEY" \
  -d '{"rate_per_sec":5,"rate_burst":10,"monthly_spend_usd":25}' \
  http://127.0.0.1:8080/api/v1/tenants/$TENANT_ID/quota
```

The body replaces all three limits at once, and `0` or a missing field means
unlimited. An unknown field or a negative value is `400`.

Defaults come from `MOCKAGENTS_DEFAULT_RATE_PER_SEC`,
`MOCKAGENTS_DEFAULT_RATE_BURST`, and `MOCKAGENTS_DEFAULT_MONTHLY_SPEND_USD`.
Over-rate LLM requests get `429` (+ `Retry-After`); over-spend gets `402`. The
request that crosses the cap still succeeds; the next one is refused.

Only generation and embedding calls made with a tenant's key are metered: OpenAI
chat, Responses and embeddings, Anthropic messages, Gemini generate, Ollama chat,
Bedrock Converse, Azure OpenAI and Realtime responses. Moderations, search,
rerank, files, conversations and the vector-database mocks are free. Anonymous
traffic is not metered, except that Realtime responses share one bucket at the
default rate.

Streaming generation counts toward both limits. Adapters report the model
and token estimates directly, even when the caller omits usage frames.
The server charges the generated response once when its handler returns,
including after a disconnect during delivery. Logged streams retain the counts
for the live feed, log list and cost reports without storing the event frames.

Work that reaches the engine without its own HTTP request is metered the same
way: every request inside an OpenAI or Anthropic batch counts against the rate
limit and accrues spend (a refused one appears in the batch results with the
`429`/`402` body), and every pipeline node does too (a refused node fails the
run with `429`/`402`). Spend is priced from the `MOCKAGENTS_PRICING` table; a
model missing from it accrues at the table's `fallback` price ($0 unless you set
one) and is logged once, so set a fallback if a spend cap must see every model.
Gemini `:countTokens` is free, like the real API.

```bash
# Mint a read-only CI key
curl -H "Authorization: Bearer $ADMIN_KEY" -H "Content-Type: application/json" \
  -d '{"name":"ci-bot","role":"viewer"}' \
  http://127.0.0.1:8080/api/v1/tenants/$TENANT_ID/keys
```

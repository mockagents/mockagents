# Configuration reference

Every knob MockAgents reads from the environment, in one table per area, with
its default and the flag that overrides it where one exists. Flags win over
environment variables; environment variables win over defaults.

The server binary reads no `MOCKAGENTS_*` variable that is not listed here — if
you find one in a blog post that is missing below, it does not exist in this
version. Names that appear only in this repository's test suites and demo apps
are left out.

A value that is set but not valid (`MOCKAGENTS_PORT=808O`,
`MOCKAGENTS_DEFAULT_RATE_PER_SEC=10rps`) stops startup with an error naming the
variable. Booleans accept `1/0`, `true/false`, `yes/no` and `on/off`. Five
variables do not follow that rule, and a typo in one of them is easy to miss:

| Variable | What an invalid value does |
| --- | --- |
| `MOCKAGENTS_STRICT_TOOLS` | Treated as `off`, silently. |
| `MOCKAGENTS_REALTIME_STRICT` | Only `1` and `true` turn it on; anything else is off, silently. |
| `MOCKAGENTS_OTEL_STDOUT` | Only `1` turns it on; `true` does not. |
| `MOCKAGENTS_OIDC_ALLOW_UNVERIFIED_EMAIL` | Treated as `0`, silently. |
| `MOCKAGENTS_PRICING` | An unreadable or malformed file logs a warning, and the built-in prices are used. |

## Server

| Variable | Flag | Default | Effect |
| --- | --- | --- | --- |
| `MOCKAGENTS_HOST` | `--host` | `127.0.0.1` | Bind address. `0.0.0.0` exposes the server to the network; do that only with `MOCKAGENTS_MULTI_TENANT=1`, because single-tenant mode has no authentication. |
| `MOCKAGENTS_PORT` | `--port` | `8080` | Listen port. Must be 1–65535; an invalid value fails startup. |
| `MOCKAGENTS_AGENTS_DIR` | `--agents-dir` | `./agents` | Directory of agent, pipeline, vector, search, MCP and A2A definitions. Applies to every command. If unset and `./agents` does not exist, `start` serves a built-in example agent. |
| `MOCKAGENTS_LOG_LEVEL` | `--log-level` | `info` | `debug`, `info`, `warn`, `error`. Applies to every command. |
| `MOCKAGENTS_DATA_DIR` | — | working directory | Where the three SQLite files live, created if missing. Set it whenever the working directory is read-only (containers). If the files cannot be opened, single-tenant mode logs a warning and runs without the interaction log and audit trail; multi-tenant mode refuses to start. |
| `MOCKAGENTS_CORS_ORIGINS` | `--cors-origins` | any origin single-tenant, loopback GUI origins multi-tenant | Comma-separated browser origins allowed by CORS. |
| `MOCKAGENTS_ENGINE_ENDPOINT` | `--engine-endpoint` | `0` | Mounts `POST /v1/engines/process`, the generic test endpoint. It is unauthenticated and unmetered, so leave it off outside a test harness. |

`MOCKAGENTS_HOST` and `MOCKAGENTS_PORT` configure `mockagents start` only; `mcp`,
`a2a`, `record` and `replay` take `--bind` and `--port` flags.

## Shutdown

| Variable | Default | Effect |
| --- | --- | --- |
| `MOCKAGENTS_SHUTDOWN_TIMEOUT` | `20s` | How long in-flight requests may run after SIGTERM before they are cancelled. Kept inside Kubernetes' 30-second grace period by default. |
| `MOCKAGENTS_SHUTDOWN_DRAIN_DELAY` | unset (immediate) | How long to keep serving, with the readiness `draining` check failing, before the listeners close. Gives a load balancer time to stop routing new connections. The Helm chart supplies this window with a preStop sleep instead. |

Both take a positive duration with a unit, such as `30s`. `0` is rejected at
startup; leave the variable unset to shut down immediately.

## Interaction log and audit trail

| Variable | Default | Effect |
| --- | --- | --- |
| `MOCKAGENTS_LOG_BODIES` | `full` | `full` stores request/response bodies verbatim, `sanitized` masks key-shaped secrets (`sk-…`, `key-…`, `Bearer …`) in them, `none` drops them but keeps per-agent grouping. With `none`, cost reports retain stream estimates from the stored model and counts. JSON responses without saved bodies contribute zero to reports. Tenant quotas work in all modes. Case-insensitive; any other value is a startup error. The effective mode is logged at startup. |
| `MOCKAGENTS_LOG_MAX_ROWS` | `0` (unlimited) | Keeps only the newest N interaction rows; a background pruner enforces it. |
| `MOCKAGENTS_AUDIT_MAX_ROWS` | `0` (unlimited) | Same retention bound for the audit log. Must be a non-negative integer; an invalid value fails startup. |
| `MOCKAGENTS_PRICING` | unset | Path to a YAML file of per-model prices that overrides the built-in cost table (format below). |

The pricing file merges over the built-in table by model name. Prices are USD per
1,000 tokens, and `fallback` covers every model that is in neither:

```yaml
prices:
  - model: gpt-4o
    prompt_per_1k_usd: 0.0025
    completion_per_1k_usd: 0.010
fallback:
  prompt_per_1k_usd: 0.001
  completion_per_1k_usd: 0.002
```

Without a `fallback`, an unlisted model costs $0 and never reaches a spend cap.

## Multi-tenancy and authentication

These matter only when `MOCKAGENTS_MULTI_TENANT=1`. Single-tenant mode is an
unauthenticated local-development tool.

| Variable | Default | Effect |
| --- | --- | --- |
| `MOCKAGENTS_MULTI_TENANT` | `0` | Turns on API keys, roles, tenants, quotas and the audit trail of denials. |
| `MOCKAGENTS_TENANCY_DSN` | unset (SQLite) | Postgres connection string for shared tenancy records and spend. It does not share engine sessions, catalogs, provider resources, local logs or rate buckets. |
| `MOCKAGENTS_BOOTSTRAP_KEY` | unset | Supplies the platform key's plaintext instead of having one generated, so it can come from a Secret. Form: `mak_<8 hex characters>_<secret>`, with a secret of at least 24 characters from `A-Z a-z 0-9 _ -`; anything else is a startup error. Ignored when a platform key already exists. |
| `MOCKAGENTS_BOOTSTRAP_KEY_FILE` | `<data dir>/bootstrap-admin.key` | Where a generated platform key is written on first boot. |
| `MOCKAGENTS_AUTH_FAILURES_PER_MINUTE` | `30` | Failed authentications per client IP before `429`. While an address is throttled its valid keys are refused too. `0` disables the limiter. Must be a non-negative integer; an invalid value fails startup. |
| `MOCKAGENTS_TRUSTED_PROXIES` | unset | Comma-separated CIDRs or single addresses whose `X-Forwarded-For` is believed. Without it the direct peer address is the client IP. |

## Quotas

| Variable | Default | Effect |
| --- | --- | --- |
| `MOCKAGENTS_DEFAULT_RATE_PER_SEC` | `0` (off) | Per-tenant request rate. |
| `MOCKAGENTS_DEFAULT_RATE_BURST` | `0` (same as the rate, at least 1) | How many requests can arrive at once: the size of the token bucket that the rate refills. |
| `MOCKAGENTS_DEFAULT_MONTHLY_SPEND_USD` | `0` (off) | Per-tenant monthly simulated spend cap; over it, requests get `402`. |

Per-tenant overrides are set through `PUT /api/v1/tenants/{id}/quota` and
persist in the tenancy store. Each process loads them at startup; a PUT
updates only the receiving process's live override map. Other running
replicas do not automatically refresh their limits. Shared spend totals
have a separate short cache and do not imply live propagation of settings.

## SSO (OIDC)

In multi-tenant mode, setting `MOCKAGENTS_OIDC_ISSUER`, `_CLIENT_ID`,
`_CLIENT_SECRET` and `_REDIRECT_URL` together attempts to enable SSO. If any
of these four is missing, startup continues with SSO disabled, without a log
line saying so; `SSO/OIDC login enabled` appears when it is on. Once all are
present, the domain map and other settings are validated and provider
initialization errors fail startup. Single-tenant startup does not initialize SSO.

| Variable | Default | Effect |
| --- | --- | --- |
| `MOCKAGENTS_OIDC_ISSUER` | unset | Provider issuer URL. |
| `MOCKAGENTS_OIDC_CLIENT_ID` | unset | Relying-party client id. |
| `MOCKAGENTS_OIDC_CLIENT_SECRET` | unset | Relying-party secret. |
| `MOCKAGENTS_OIDC_REDIRECT_URL` | unset | Callback URL; must point at this server's `/auth/callback`. |
| `MOCKAGENTS_OIDC_DOMAIN_MAP` | unset | Required when SSO is enabled; `example.com=ten_f3e3af33bc693c96,acme.io=ten_e4f5beaddf4a833b` maps a verified email domain to a tenant **id**, not a tenant name. |
| `MOCKAGENTS_OIDC_DEFAULT_ROLE` | `viewer` | Role for just-in-time provisioned users. `viewer`, `editor` or `admin`; the platform role is never assignable this way. |
| `MOCKAGENTS_OIDC_SESSION_TTL` | `24h` | Session lifetime. Needs a unit: `24h`, not `24`. |
| `MOCKAGENTS_OIDC_SECURE_COOKIES` | `0` | Forces the session cookie `Secure`; an HTTPS redirect URL also enables Secure automatically. |
| `MOCKAGENTS_OIDC_ALLOW_UNVERIFIED_EMAIL` | `0` | Accepts an ID token whose `email_verified` is false or absent. Leave it off unless your provider genuinely cannot set the claim. |

## Engine behavior

| Variable | Flag | Default | Effect |
| --- | --- | --- | --- |
| `MOCKAGENTS_CHAOS_OFF` | `--chaos-off` | `0` | Sets the inherited server-wide chaos rate to zero. Explicit agent/service triggers and request overrides can still apply; see the [chaos precedence guide](../guides/chaos.md). |
| `MOCKAGENTS_CHAOS_RATE` | `--chaos-rate` | unset | Lowest-precedence server-wide chaos rate, `0.0`–`1.0`. |
| `MOCKAGENTS_CHAOS_SEED` | `--chaos-seed` | unset | Fixed seed, so injected faults repeat run to run. |
| `MOCKAGENTS_STRICT_TOOLS` | — | `off` | Fleet default for strict tool validation: `off`, `warn`, `strict` (`1` and `true` also mean `strict`). Per-agent `spec.behavior.strict_tools` overrides it. |
| `MOCKAGENTS_REALTIME_STRICT` | — | `0` | `1` or `true` rejects unknown and beta-only `session.update` fields on the Realtime API with `unknown_parameter`, as the real service does. |
| `MOCKAGENTS_SESSION_MAX` | — | `100000` | Live conversation sessions kept in memory before the oldest are evicted. `0` means unlimited; must be a non-negative integer, and an invalid value fails startup. |
| `MOCKAGENTS_SESSION_HISTORY` | — | `256` | Messages retained per session. `0` means unlimited; must be a non-negative integer, and an invalid value fails startup. |

## Tracing

| Variable | Default | Effect |
| --- | --- | --- |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | unset | Enables the OTLP/HTTP exporter and points it at your collector. |
| `OTEL_EXPORTER_OTLP_HEADERS` | unset | Extra headers on each export, for example a collector's API key. Read by the OpenTelemetry exporter itself, like its other standard `OTEL_EXPORTER_OTLP_*` settings. |
| `MOCKAGENTS_OTEL_STDOUT` | unset | `1` enables the stdout exporter instead — spans printed to the process's stdout, for local work. It wins when both are set. |
| `OTEL_SERVICE_NAME` | `mockagents` | Service name attached to every span. |

With neither exporter variable set, the tracer provider is a no-op and the HTTP
layer is not even wrapped, so tracing costs nothing. See
[Observability](../guides/observability.md).

## Client-side (the CLI talking to a running server)

| Variable | Flag | Default | Effect |
| --- | --- | --- | --- |
| `MOCKAGENTS_SERVER` | `--server` | `http://localhost:8080` | Base URL used by `mockagents add` / `mockagents rm`. |
| `MOCKAGENTS_API_KEY` | `--api-key` | unset | API key those commands send to a multi-tenant server. |
| `NO_COLOR` | — | unset | Any value disables colored CLI output. |

## Web console

Set these on the console process, not on the MockAgents server.

| Variable | Default | Effect |
| --- | --- | --- |
| `MOCKAGENTS_API_URL` | `http://localhost:8080` | Base URL of the server the console reads. |
| `MOCKAGENTS_SSO_ENABLED` | unset | `1` adds the SSO sign-in button to the login page. |

## SDKs and the npx launcher

| Variable | Default | Effect |
| --- | --- | --- |
| `MOCKAGENTS_BINARY` | unset | Explicit path to the `mockagents` binary that the Python, TypeScript and Go SDK server helpers and the `npx mockagents` launcher run. `MOCKAGENTS_BIN` is accepted as an alias; `MOCKAGENTS_BINARY` wins when both are set. Unset, the SDK helpers ignore `PATH` and search fixed platform system/Homebrew install roots; Python then checks its versioned cache by revalidating the retained release archive against the official checksum. The npx launcher uses its own cache (never `PATH`, which holds the launcher itself). |
| `MOCKAGENTS_AUTO_DOWNLOAD` | unset | Python SDK only: `1`, `true`, `yes` or `on` lets the server helper download the matching release binary when none is found, the same as `auto_download=True`. |

# Observability: metrics, readiness, tracing

MockAgents exposes three operability surfaces. Two of them are the subject of
this guide — a Prometheus scrape target and a readiness signal that is a
genuinely different question from liveness — and the third, OpenTelemetry
tracing, is covered at the end.

## Liveness vs readiness

They answer different questions, and pointing both probes at the same endpoint
throws away the distinction.

| Endpoint | Question | Behavior |
| --- | --- | --- |
| `GET /api/v1/health` | Is the process running? | Always `200` while the process is up. Checks nothing else — on purpose. |
| `GET /api/v1/ready` | Can this instance serve a mock? | `200` when every dependency check passes, `503` naming the failing one otherwise. |

The reason liveness checks nothing is that a failed liveness probe means
*restart the container*, and restarting a process that is alive but pointed at
an empty agents directory fixes nothing — it just produces a crash loop that
hides the real problem. A failed readiness probe means *stop sending it
traffic*, which is exactly right for a mock server with no fixtures loaded.

Readiness runs these checks:

| Check | Passes when | Why it matters |
| --- | --- | --- |
| `draining` | The process has not been told to stop | Fails from SIGTERM until exit, so a load balancer can move on. Only visible for long when `MOCKAGENTS_SHUTDOWN_DRAIN_DELAY` is set. |
| `fixtures` | At least one agent is loaded | A registry with zero agents can only return 404s. |
| `log_store` | The SQLite interaction log answers a ping | Only present when the log opened at startup (see below). |

```console
$ curl -s http://127.0.0.1:8080/api/v1/ready
{"status":"ready","checks":[{"name":"draining","status":"ok"},{"name":"fixtures","status":"ok"},{"name":"log_store","status":"ok"}]}
```

**A missing check is not a passing one.** If the interaction log cannot be opened
at startup, for example because `MOCKAGENTS_DATA_DIR` is not writable, the server
logs `interaction logging disabled`, runs without it, and still reports `ready`
with no `log_store` entry. To catch that, assert that the entry is there. The
audit trail and the tenancy store are not part of readiness at all.

`mockagents start` refuses to boot with zero agent definitions, so the
`fixtures` check is not about a bad startup — it guards the states you can
reach *while running*: agents removed through the write API
(`DELETE /api/v1/agents/{name}`), and embedded use where a caller constructs a
server around a registry it fills later.

Use a disposable, single-user server with only the basic starter agent for this
example. Run `mockagents init probe-demo`, then `cd probe-demo` and
`mockagents start --agents-dir agents`. In a second terminal unregister the
last agent. The `keep_file=true` option preserves the YAML file, so restarting
the server restores the agent.

```console
$ curl -s -X DELETE "http://127.0.0.1:8080/api/v1/agents/example-agent?keep_file=true"
{"status":"deleted","agent":"example-agent","persisted":false}

$ curl -s -w " %{http_code}\n" http://127.0.0.1:8080/api/v1/ready
{"status":"not_ready","checks":[{"name":"draining","status":"ok"},{"name":"fixtures","status":"failed","error":"no agent fixtures loaded"},{"name":"log_store","status":"ok"}]} 503
```

The passing checks show which dependencies still work. The liveness probe
continues to return 200 while the empty server is running.

```console
$ curl -s -w " %{http_code}\n" http://127.0.0.1:8080/api/v1/health
{"status":"ok","version":"0.5.0","uptime":"11.3s","uptime_seconds":11,"agents_loaded":0} 200
```

Both endpoints stay **unauthenticated even in multi-tenant mode**: a kubelet or
load balancer carries no API key, and neither response names an agent or tenant
or exposes configuration.

## Prometheus metrics

`GET /metrics` renders the Prometheus text exposition format (version 0.0.4).
No configuration, no flag — it is always on, and every family is declared even
before the first request, so `curl /metrics | grep chaos` tells you "zero
injections" rather than leaving you wondering whether the build has the feature.

### Families

| Metric | Type | Labels | What it tells you |
| --- | --- | --- | --- |
| `mockagents_requests_total` | counter | `protocol`, `agent`, `status` | Request volume and error rate per mocked surface. |
| `mockagents_request_duration_seconds` | histogram | `protocol` | Latency, *including* any injected chaos latency. |
| `mockagents_scenario_matches_total` | counter | `agent`, `scenario`, `kind` | Which fixtures traffic actually hits. `kind` is `rule`, `default`, or `fallback`. |
| `mockagents_chaos_injections_total` | counter | `agent`, `kind` | Faults injected: `latency`, `error`, `rate_limit`, `connection`. |
| `mockagents_agents_loaded` | gauge | — | Fixtures in the registry. |
| `mockagents_ready` | gauge | — | `1`/`0` — the same verdict `/api/v1/ready` returns. |
| `mockagents_uptime_seconds` | gauge | — | Seconds since start. |
| `mockagents_build_info` | gauge | `version`, `go_version` | Always `1`; identifies the binary. |
| `mockagents_metrics_series_dropped_total` | counter | — | Observations dropped at the cardinality ceiling (1000 label sets per family). Non-zero means the other counters are undercounts. |

A live scrape after driving traffic at the `flaky-agent` example, which injects
latency, errors, and a rate limit:

```
mockagents_requests_total{protocol="openai-chat-completions",agent="flaky-agent",status="200"} 17
mockagents_requests_total{protocol="openai-chat-completions",agent="flaky-agent",status="429"} 5
mockagents_requests_total{protocol="openai-chat-completions",agent="flaky-agent",status="503"} 1
mockagents_requests_total{protocol="openai-chat-completions",agent="flaky-agent",status="504"} 2
mockagents_chaos_injections_total{agent="flaky-agent",kind="error"} 3
mockagents_chaos_injections_total{agent="flaky-agent",kind="latency"} 17
mockagents_chaos_injections_total{agent="flaky-agent",kind="rate_limit"} 5
```

Note that the faulted requests carry the real agent name, not `unknown` — an
injected fault aborts before a response exists, so the agent is recorded at
resolution time specifically so "which agent is failing" stays answerable.

### The one worth alerting on

`kind="fallback"` in `mockagents_scenario_matches_total` means a request matched
no rule *and* the agent declares no default, so the engine answered with a
built-in placeholder. In a test suite that is almost always a fixture gap
rather than an intended path:

```promql
sum(rate(mockagents_scenario_matches_total{kind="fallback"}[5m])) > 0
```

The scenario-match rate itself:

```promql
sum(rate(mockagents_scenario_matches_total{kind="rule"}[5m]))
  / sum(rate(mockagents_scenario_matches_total[5m]))
```

### Scraping

Single-tenant mode (the default) serves `/metrics` unauthenticated:

```yaml
scrape_configs:
  - job_name: mockagents
    static_configs:
      - targets: ["127.0.0.1:8080"]
```

In **multi-tenant mode** `/metrics` requires a platform API key, because
agent and scenario names are metric labels. Health and readiness stay open;
metrics do not:

```yaml
scrape_configs:
  - job_name: mockagents
    authorization:
      credentials_file: /etc/prometheus/mockagents.key
    static_configs:
      - targets: ["mockagents:8080"]
```

### Kubernetes

The Helm chart ships a Prometheus Operator `ServiceMonitor` pointing at
`/metrics`, off by default. In multi-tenant mode, configure its authorization
to reference a Secret containing a dedicated platform credential:

```bash
helm install demo ./deploy/helm/mockagents \
  --set serviceMonitor.enabled=true \
  --set serviceMonitor.authorization.enabled=true \
  --set serviceMonitor.authorization.credentials.name=mockagents-metrics \
  --set serviceMonitor.authorization.credentials.key=token
```

There is one platform key per deployment today: the bootstrap key, which the
management API refuses to duplicate. The scrape credential is therefore that
same key, so give the Secret the protection you would give an operator login.

The chart's probes are already split — `livenessProbe` on `/api/v1/health`,
`readinessProbe` on `/api/v1/ready` — and both paths are overridable via
`probes.liveness.path` and `probes.readiness.path`.

### What is not counted

`mockagents_requests_total` and the latency histogram cover the HTTP
request/response surfaces: `/v1/chat/completions`, `/v1/responses`,
`/v1/embeddings`, `/v1/messages`, `/v1/moderations`, the Gemini
`:generateContent` and `:streamGenerateContent` routes, Ollama `/api/chat`,
Bedrock `converse` and `converse-stream`, the Azure `/openai/*` surfaces, and
`/v1/engines/process`. The interaction log records the same set, plus pipeline
nodes and Realtime responses. Exclusions:

- **Management API traffic** (`/api/v1/*`, including the scrape itself) is not
  counted. Mixing console polling into the request rate would bury the signal.
- **Everything else the server mocks**: model listing, token counting, files,
  batches, conversations, search, rerank and the vector databases appear in
  neither the request metrics nor the interaction log.
- **The Realtime WebSocket** generates responses in-process on an established
  socket, so there is no per-request status or latency to record. Realtime
  traffic still appears in `mockagents_scenario_matches_total` and in the
  interaction log.

A request killed by a connection fault never gets an HTTP status, so it is
counted with `status="none"`. A request rejected before an agent was resolved,
such as an unknown model, has `agent="unknown"`.

## OpenTelemetry tracing

Tracing is opt-in; the tracer provider is a no-op until an exporter is
configured, so there is no runtime cost otherwise.

| Env var | Effect |
| --- | --- |
| `OTEL_EXPORTER_OTLP_ENDPOINT=https://…` | Send spans to an OTLP/HTTP collector |
| `OTEL_EXPORTER_OTLP_HEADERS=key=value` | Extra headers for that collector, such as an API key |
| `MOCKAGENTS_OTEL_STDOUT=1` | Pretty-print spans to stdout (local development). The value must be exactly `1`, and it wins over the OTLP endpoint |
| `OTEL_SERVICE_NAME=…` | Service name on every span (default `mockagents`) |

Each request produces an outer `http.request` span and an inner
`engine.process_request` span carrying `agent.name`, `agent.model`,
`agent.protocol`, `agent.scenario`, and `agent.tool_calls`. When either
exporter variable is set, `mockagents start` logs `tracing enabled` with the
exporter it chose — if you do not see that line, the process is not exporting.

MockAgents joins your trace rather than starting its own. A request carrying a
W3C `traceparent` header continues that trace, so the mock's spans appear as
children of the caller's span and the agent under test keeps one connected
timeline across the boundary. Baggage propagates too. A request without a
`traceparent` starts a root span, which is what an untraced client should
produce.

```console
$ MOCKAGENTS_OTEL_STDOUT=1 mockagents start --json-logs
{"time":"…","level":"INFO","msg":"tracing enabled","service":"mockagents","exporter":"stdout","spans":"http.request, engine.process_request"}
```

That line says which exporter was chosen, not that the collector is reachable.

Spans are flushed on shutdown, so a short-lived process still exports what it
recorded.

## Related

- [Operations](operations.md) — backup, key recovery, upgrades, replica limits
- [Configuration reference](../reference/configuration.md) — every environment variable
- [Chaos & Fault Injection](chaos.md) — what produces `mockagents_chaos_injections_total`
- [Management API](management-api.md) — the rest of the `/api/v1` surface
- [Multi-Tenant & Control Plane](https://github.com/mockagents/mockagents/blob/main/docs/guides/multi-tenant.md) — RBAC floors, including the one on `/metrics`

# Changelog

All notable changes to MockAgents are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/).

The current release is **[v0.5.0](https://github.com/mockagents/mockagents/releases/tag/v0.5.0)**
(tagged 2026-09-09). v0.4.0 was the first tagged release. The
**v0.1 → v0.2 → v0.3** headings below it mark the internal development
milestones that preceded it; all are on `main`.

---

## [Unreleased]

### Security

- Raise the Python SDK Requests minimum to 2.33.0 to exclude the vulnerable
  dependency versions identified by the minimum-version advisory audit.
  Python 3.10 and newer remain supported.
- Require patched Alpine BusyBox, busybox-binsh and ssl_client packages in the
  runtime container (1.38.0-r13 or newer), retaining the upstream base digest.
- Raise the optional LangChain provider minimums to OpenAI 1.1.14 and
  Anthropic 1.4.6 (both below 2.0), and the optional Vitest peer to `^5.1.2`.
  Prepared-wheel audits now include dev, LangChain and CrewAI graphs and their
  declared direct minimums; packed consumer checks audit the minimum Vitest peer.
- Require LangSmith 0.16.12 or newer below 1.0 for the LangChain extra, excluding
  the legacy LangSmith dependency path to orjson 3.13.0 and its four unfixed
  CVEs. The LangChain extra now requires Python 3.11 or newer; the base SDK,
  dev extra and CrewAI extra retain Python 3.10 support.

### Added

- [OpenAPI coverage](docs/api-contracts.md) for all mounted HTTP routes, including
  resource and vector APIs, MCP, A2A, Realtime, live logs and engine diagnostics.

- Eight [integration projects](site/docs/getting-started/feature-guides/index.md) with loopback-only
  runnable acceptance checks, failure exercises, a release/main compatibility track and CI validation.

- [MockAgents FAQ](site/docs/faq.md) with a runnable customer support example and
  answers about SDKs, scenario matching, CI, replay and shared servers.
- [Hands-on getting started guides](site/docs/getting-started/labs/index.md) with
  isolated practice fixtures and local checks for model APIs, agent protocols,
  retrieval, failure handling, CI and running a team server.
- [Developer workshop](demo/workshop/README.md) with 12 exercises, independent Python,
  TypeScript and Go apps, a persistent local MockAgents server, a live dashboard,
  optional interaction log retention and offline classroom staging.

- `mockagents start` works without any setup: when no `--agents-dir` (or
  `MOCKAGENTS_AGENTS_DIR`) is given and `./agents` does not exist, it serves one
  built-in example agent and logs a warning. A directory that is named, or that
  exists but holds no agents, is still an error, as is `--watch` without a
  directory. The container image ships the same example in `/agents`; mounting
  your own directory there replaces it. Images built `FROM` it that `COPY` agents
  into `/agents` should remove `/agents/example-agent.yaml`.

- **Version 3 of Google's Gen AI SDKs works with only a base URL.** They call
  `/v1/models/{model}:generateContent` by default, which was a 404 (a 401 without
  a valid key in multi-tenant mode). `:generateContent`, `:streamGenerateContent`
  and `:countTokens` are now served under `/v1` exactly as under `/v1beta`,
  including quotas, logging and tenant scope, so `api_version: "v1beta"` is no
  longer needed. `GET /v1/models` is unchanged. Other methods on
  `/v1/models/{name}`, such as OpenAI's "retrieve a model", are still not
  supported but now answer 405 instead of 404, or 401 in multi-tenant mode.

### Changed

- The Vitest helper now supports Vitest 5.1.2+ within major 5, requiring
  Node 22.12+ in the 22.x line, 24.x or 26+. Its `/jest` entry
  point continues to support Node 18 without Vitest. Python's LangChain extra
  now uses the provider 1.x APIs and requires Python 3.11 or newer. See the
  [Vitest](sdk/vitest/README.md) and [Python](sdk/python/README.md) migration notes.

- The [HTTP route catalog](docs/reference/routes.md) and
  [Go model field dictionary](docs/reference/model-fields.md) now live in
  `docs/reference/`. See the [documentation index](docs/README.md) for
  installation, deployment and API guides.

- The Homebrew package is a formula instead of a cask, so it also installs on
  Linux and does not trip macOS Gatekeeper. Neither had been published.
- Realtime WebSocket sessions now enforce retained-byte, frame, concurrent-
  session, and anonymous admission limits. Large text, tool-output, committed-
  audio, and session-configuration events can no longer accumulate beyond the
  service's memory budget; ordinary Realtime text, audio, VAD, and tool-loop
  flows remain supported within those limits.
- Python, Go, TypeScript, and Vitest SDK launchers no longer discover a
  `mockagents` executable from the current working directory or `PATH`.
  Platform-specific system and Homebrew install roots still auto-resolve;
  repository-local and custom installs now require an explicit binary option or
  environment override. Python revalidates every cached executable against the
  official release checksum before reuse.
- **Unknown fields are now validation errors on every authoring path.** A
  misspelled or unsupported key used to be silently dropped by `validate`,
  `start`, `test`, the GUI validator, `mockagents add` and MCP management, so a
  typo such as `streming:` or `args:` (for `arguments:`) quietly disabled what
  it configured, and a TestSuite assertion could pass without checking
  anything. Each unknown key is now reported with its line and a did-you-mean
  suggestion, matching the JSON schemas' `additionalProperties: false`. `start`
  skips such a document with an error log, as it does any invalid document.
  **Migration:** run `mockagents validate` and fix or remove the reported keys.
  The agent write API now rejects unknown fields on every write; before, only
  conditional (`If-Match` / `If-None-Match`) writes did.
- **A file may hold only one YAML document.** Everything after the first `---`
  used to be ignored silently; a second document is now an error naming its
  line. Split multi-document files into one file per definition.
- A TestSuite case must declare at least one assertion.
- **A TestSuite assertion field that its type does not use is now a validation
  error.** Such a field was dropped without a word, so a test could pass for the
  wrong reason: `{type: tool_call_count, arguments: {city: Paris}, count: 1}` never
  looked at `arguments`, and `{type: tool_call_sequence, tool: no_such_tool,
  sequence: [get_weather]}` never looked at `tool`. Only `node_id` was checked.
  `mockagents validate`, `mockagents test` and the config-validation API now name
  the field and the assertion type, and `schema/mockagents-v1-testsuite.json` has
  the same rules. An empty value such as `count: 0` or `value: ""` counts as set.
  `tool` stays valid on `tool_call_count`.
  **Migration:** run `mockagents validate` and remove each reported field, or move
  the check to a type that uses it, such as `tool_call_args` for `arguments`.
  Removing the field keeps the result the suite had. Until then `mockagents test`
  exits 2. The [test suites guide](site/docs/guides/test-suites.md#assertions)
  lists the fields of every type.
- `mockagents validate` exits 1 when it finds no documents (`--allow-empty`
  restores the old behaviour), exits 2 for a missing path or an unknown
  `--format`, and in `--format json` mode writes exactly one JSON document to
  stdout.
- `mockagents rm` asks before deleting the agent's source file and refuses
  without `--yes` when not on a terminal; `--keep-file` unregisters only
  (`DELETE /api/v1/agents/{name}?keep_file=true`). The delete response reports
  `persisted: true` when a file was removed.
- **Stricter validation of values.** Streaming timing (`ttft_ms`, `jitter_ms`,
  `chunk_delay_ms`, the `*_p50/p95_ms` percentiles) must be 0-60000 ms like
  chaos delays, and negative `chunk_size`, `tokens_per_sec` or
  `truncate_after_chunks` are rejected (a `ttft_ms: 3600000` used to hold a
  request open for an hour). Response templates are parsed at validation, so
  an unclosed `{{` or an unknown function is an error instead of a 500 on every
  request. Chaos rates of `NaN` are rejected. A tool response rule must return a
  response or an error (not both), an error needs `code` and `message`, and tool
  names are limited to 64 characters. `validate` warns when two agents in a
  tenant claim the same `spec.model`.
- The server's default write timeout is 90 s (was 60 s), so a chaos fault at the
  60 s ceiling reaches the client.
- `mockagents logs` reads the database `start` writes (honouring
  `MOCKAGENTS_DATA_DIR`) and reports a missing database instead of creating an
  empty one.
- **Python SDK: outcome assertions read the final turn.** `to_have_response_containing`,
  `to_have_status` and `to_have_finish_reason` passed if *any* turn matched, unlike
  the YAML runner, the TypeScript and Go SDKs, and the Python docs. They now read
  the final turn and fail on an empty result. `to_have_any_response_containing`
  keeps the any-turn check.
- **Python SDK: `run_scenario` matches the TypeScript and Go runners.** It sent a
  request for every step, system and assistant steps included, and dropped empty
  assistant turns. It now sends one request per user step, always records the
  reply, sends system steps as the `system` parameter under Anthropic, and uses the
  client's per-protocol default model (`Scenario.model` now defaults to `None`). It
  raises `ValueError` for a scenario with no user step.
- **Python SDK: streamed calls raise on a non-2xx status.** `chat(stream=True)` and
  `message(stream=True)` returned an empty `ChatResponse`, so negative assertions
  such as `to_have_tool_call_count(0)` passed on a server error.
- Python SDK: `to_have_tool_call(name, {"k": None})` no longer matches a call
  without `k`. `ValueExpect.to_contain` checks for a substring of a string or an
  item of a collection, and raises `TypeError` for anything else. It used to
  stringify the value, so `expect(None).to_contain("None")` passed.
- Python SDK: consecutive `data:` lines form one SSE event, per the event-stream
  spec, as in the TypeScript and Go SDKs.
- Python SDK: `MockAgentClient` and `McpClient` default to `http://127.0.0.1:8080`,
  the server's default bind address.
- Provider SSE streams are sent as `text/event-stream; charset=utf-8`.
- **Batches and pipelines are metered.** Every request inside an OpenAI or
  Anthropic batch, and every pipeline node, now counts against the tenant's
  request-rate limit and accrues monthly spend, exactly like a direct call. A
  refused batch line carries the `429`/`402` body; a refused pipeline node fails
  the run with `429`/`402`. Before, a rate-limited tenant could run a whole
  batch or pipeline and none of it counted toward the spend cap.
- `MOCKAGENTS_LOG_BODIES` is case-insensitive and any value other than `full`,
  `sanitized` or `none` fails startup (a typo used to mean full capture). The
  effective mode is always logged. `MOCKAGENTS_SESSION_MAX`, `_SESSION_HISTORY`,
  `_AUDIT_MAX_ROWS` and `_AUTH_FAILURES_PER_MINUTE` fail startup on a bad value
  instead of warning and keeping the default; float knobs and `--chaos-rate`
  reject `NaN`/`Inf`; `--port` must be 1-65535.
- A wildcard `--cors-origins '*'` no longer lets an SSO session cookie scope a
  cross-origin realtime WebSocket to a tenant; list the console origin
  explicitly.
- Gemini `:countTokens` returns `{"totalTokens": N}` without running the agent;
  other unsupported methods return `404 NOT_FOUND` instead of being served as
  `generateContent`.
- **GUI `npm run lint` works again.** `next lint` was removed in Next.js 16; the script now runs ESLint 9 with `eslint-config-next` (flat config `gui/eslint.config.mjs`), with the react-hooks rules as errors, and the CI GUI job runs it. Because the GUI compiles with TypeScript 7, which has no JavaScript compiler API, the config points typescript-eslint at `@typescript/typescript6` inside the ESLint process only (needs Node ≥ 22.15).
- **GUI:** removed the dead `mockagents_role` legacy-cookie cleanup and the empty `experimental: {}` block in `next.config.ts` (its comment described behaviour it did not have).
- `mockagents a2a` now binds `127.0.0.1` by default, like `mcp`, `record` and
  `replay`; pass `--bind 0.0.0.0` to expose it. The startup line prints the
  actual listening address.
- `mockagents logs --output` and `mockagents contract diff --format` reject an
  unknown value as a usage error (exit 2) naming the accepted values
  (`table`/`json` and `text`/`json`); they used to fall back to the default
  format silently.

### Fixed

- The [integration project](site/docs/getting-started/feature-guides/index.md) checks
  accept a build of a release tag with `--track main`. They rejected its version,
  which stopped the 0.6.0-rc.2 release before it published anything.

- **The Python and npm `mockagents` commands no longer restart themselves without
  end.** In an environment with the Python SDK, `command -v mockagents` finds the
  package's own command. With `MOCKAGENTS_BINARY` or `MOCKAGENTS_BIN` set to it, the
  command kept starting itself, and an SDK server failed only after its startup
  timeout. The npm launcher did the same and left a growing chain of processes. Both
  now stop with a message that says what to set. The setup guides set the variable
  before they install the SDK.

- Streamed generations now count once toward tenant spend, including responses
  without a usage frame. New stream logs retain the model and token counts for
  cost reports even with body logging disabled.

- Integration-project acceptance checks now verify raw RAG retrieval scope and actual synthetic generation prompts, reject malformed text-provider stream sequences, and exercise additional MCP, A2A and tenant lifecycle boundaries.

- Corrected the website and README setup, SDK installation and CI examples.
  Local client examples now use the server's IPv4 bind address. The generated
  file inventory links to filenames containing spaces.
- Link to the [MockAgents website](https://mockagents.github.io/mockagents/) from the README.
  Workshop and console guides now explain when to open a local address.
- **TestSuite `tool_call_count` honours `tool`.** The field was accepted but
  ignored, so `{type: tool_call_count, tool: no_such_tool, count: 1}` passed
  whenever any one tool was called. With `tool` set, only the calls to that tool
  are counted, across every turn and pipeline node, or in one node with
  `node_id`. This matches the named tool-call count in the Python, TypeScript and
  Go SDKs. Assertions without `tool` still compare the total. **Migration:** an
  assertion that sets `tool` and passed on the total may now fail; correct its
  `count`, or remove `tool` to keep counting every call.
- **Google's Gen AI SDKs are recognised in multi-tenant mode.** They send the
  key as `x-goog-api-key`, which the server did not read, so Gemini callers with
  a valid tenant key were treated as anonymous: they saw shared agents only, and
  no tenant quota, cost or log attribution applied. The header is now read after
  `Authorization`, `X-Api-Key` and `api-key`, whose precedence is unchanged. An
  unknown key is still anonymous on the model endpoints and a 401 on the
  management API. CORS now allows `X-Goog-Api-Key` and `X-Goog-Api-Client`, which
  Google's browser SDKs send together. The `?key=` query parameter is
  deliberately not read, because URLs end up in proxy and access logs.
  **Upgrading:** Gemini callers that already send a valid tenant key move from
  anonymous to that tenant, so its quota starts to apply, its own agents win over
  shared ones, and an unknown model is a 404 even when only one agent is loaded.
- `@google/genai` calls with a timeout work from a browser. The SDK then also
  sends `X-Server-Timeout`, which CORS did not allow, so the preflight failed.
- **The console can create a new tenant's first API key.**
  `GET /api/v1/tenants/{id}/keys` answered `null` instead of `[]` for a tenant
  without keys. The console read that as "not authorized" and hid the
  create-key form. `GET /api/v1/tenants`, `GET /api/v1/audit` and the `results`
  of `POST /api/v1/tenants/{id}/keys/rotate` had the same fault and now also
  return an empty array: an audit filter without matches showed "Admin access
  required", and "Rotate all" crashed the page when the caller's own key was
  the only one. The console also accepts `null` from older servers for the
  tenant, key and audit lists.

Fixes from the 2026-10-14 bug sweep:

- **GUI sign-out now revokes every persisted OIDC session before clearing local
  cookies.** Session credentials are detected in either GUI credential cookie,
  deduplicated, and confirmed through an explicit backend response; API-key-only
  sign-out remains local. Revocation stays available when OIDC login is disabled,
  and failed or unconfirmed revocations leave both GUI cookies available for a
  safe retry.
- **Graph pipelines wait for every parent before running a join.** The
  executor walked the graph depth-first and ran a node on the first edge that
  reached it, so in the diamond `a → b`, `a → c`, `b → d`, `c → d` the order
  was a, b, d, c: the join `d` saw only `b`'s output, and the final response
  (what TestSuite outcome assertions read) was `c`'s rather than the sink
  `d`'s. Nodes now run in topological order: a node runs once every parent has
  run or been pruned by an unmet `when_contains` guard, and a join receives the
  outputs of every parent whose edge fired, separated by a blank line, in the
  order those parents ran. Graphs without joins keep their depth-first order.
  **Migration:** `node_sequence` assertions and response checks on graph
  pipelines with joins may need updating to the new order and join input.
- **Agent writes no longer overwrite another definition's file.** Creating an
  agent (`POST`/`PUT /api/v1/agents`, MCP `create_agent`/`put_agent`) wrote it
  to `<name>.yaml` without checking what was there, so naming an agent
  `chaos-agent` replaced `examples/chaos-agent.yaml`, which defines
  `flaky-agent`. The write is now refused with 409 (a tool error over MCP)
  unless the file is absent or already holds exactly that agent.
- MCP `delete_agent` with no agents directory no longer deletes an unrelated
  `<name>.yaml` from the working directory; only an agent's tracked source
  file is ever removed, as on the HTTP API.
- **Monthly spend caps work without the interaction log.** Spend from direct
  provider calls was accrued only while logging interactions, so when the log
  database could not be opened the cap was never enforced for direct traffic.
- Two concurrent requests could both send spend left unsynced by a failed
  ledger write, over-charging the tenant on the shared ledger.
- An audit event is no longer lost when the client disconnects after its
  mutation committed (the append was cancelled with the request).
- `PUT /api/v1/pipelines/{name}` keeps a `.json` source as JSON; it wrote YAML
  into it, so the next start failed to parse the file and dropped the pipeline.
- `PUT /api/v1/tenants/{id}/quota` rejects unknown fields: a misspelled key
  decoded to all-zero limits, which mean unlimited.
- `GET /api/v1/costs?limit=N` above 1000 now scans N rows as documented (up to
  10000); it silently stopped at 1000.
- Self-rotation and burn (`/api/v1/keys/me/rotate`, `/burn`) answer a
  concurrent-rotation conflict with 409, like the admin route, instead of 500.
- A file-backed global agent listed or fetched by a tenant caller showed as
  `persistence: runtime` and GET omitted its source revision.
- **Strict tools:** with `parallel_tool_calls: false` under strict mode, the
  tool-loop convergence guard compared the client's echo against the uncapped
  call list, so the capped call was re-issued forever.
- A request cancelled during injected chaos latency returned success and
  advanced its session turn; latency now runs before the turn is committed and
  a cancellation returns the context error.
- **Streaming:** the first content chunk arrived at TTFT plus one inter-chunk
  delay; it now arrives at the TTFT. `chunk_delay_ms` pacing without a TTFT is
  unchanged.
- Tool-argument validation accepts integral values beyond the int64 range
  (`1e19`) as `integer`, and enum/const comparison coerces numbers inside
  arrays and objects (`enum: [[1, 2]]` accepts a JSON `[1, 2]`).
- **Record/replay:** `import --redact` hashes the original request before
  masking it, so a redacted import still replays; `record`/`replay` serve
  `/v1/responses`, `/v1/embeddings` and `/v1/moderations`, which the importers
  produce; `replay --match-ignore` falls back to the exact stored hash, so a
  redacted cassette matches; a stream the client abandoned is no longer
  recorded as a truncated replay; the streaming proxy's upstream- and
  record-error trailers are declared up front and logged.
- TestSuite `steps[].role` is optional (empty means user) and must be `user`,
  `assistant` or `system` when set, matching the schema and the runner; any
  other value used to validate and then be skipped silently.
- Validation errors on indexed paths (`spec.agents[1].id`) report their line
  and column instead of 0:0.
- **Responses API:** `input_image` parts count as images, so an image-only turn
  no longer fails as an empty message, `has_image` scenarios match, and
  `X-Mockagents-Image-Count` is set.
- **Anthropic:** a strict-tools 400 names the wire `messages.N` index when a
  top-level `system` is present (it was off by one), and an oversized body is
  typed `request_too_large` like the real API.
- **Conversations:** a truncated JSON body on create/update is a 400; only an
  empty body means "no fields" (a truncated one used to succeed as a no-op).
- **MCP:** a tool response `match` on a number (`match: {days: 3}`) now matches
  the JSON argument `3`; well-formed JSON that is not a request object is
  `-32600 Invalid Request`, not `-32700 Parse error`.
- **A2A:** `tasks/cancel` no longer revives a task past its TTL.
- **Realtime:** audio committed by server VAD is cut on a sample boundary; an
  odd PCM16 byte offset made `conversation.item.retrieve` return noise.

- **Go SDK `NewInProcessClient` ignored chaos presets.** It registered agents without
  `config.ApplyDefaults`, so `chaos.preset` names (`rate-limited`, `server-down`, `flaky`, …) never
  expanded and the agent answered 200. In-process agents now get defaults applied and are validated
  in the same order as `mockagents start`. Invalid definitions are skipped (an error is returned only
  when no agent loads) instead of being registered. Because validation now runs in-process, a
  definition with an unknown field (for example `match: {default: true}`) is skipped there too, as it
  already is by `mockagents start`.
- `mockagents init --force` no longer deletes files you wrote in `agents/` and
  `tests/`; it removes only unedited files a previous template shipped.
- `mockagents mcp` and `mockagents a2a` validate the selected definition before
  serving it (an invalid fault `status_code` used to panic every request).
- Duplicate names are reported for pipelines, test suites, MCP servers and A2A
  servers, not only agents; duplicates are keyed by tenant, and a file passed
  twice is no longer reported as a duplicate of itself.
- `mockagents contract diff` reports comparing two different agents as a
  breaking change, rejects unknown keys in contract JSON, accepts JSON agent
  definitions, and refuses an invalid agent definition.
- Errors print once (no usage dump on runtime errors); `--json-logs` and
  `--log-level` apply to every log line; `--no-color` works in any spelling and
  colour is off when stdout is not a terminal; `test` prints FAIL lines on
  stdout next to their failure details.
- `.json` definitions with a UTF-8 byte-order mark load.
- Gemini `contents` without a `role` are treated as user turns.
- `/api/v1/logs/stream/metrics` shows a tenant admin only its own tenant's
  subscriptions; the platform role reads the whole audit trail, including
  `auth.denied` events.
- Spend accrued while the shared spend ledger is failing is kept and written
  through when it recovers, instead of being lost at the next cache refresh.
  A model missing from the price table is logged once.
- Streamed tool-call arguments are cut on character boundaries; a multi-byte
  character (accent, CJK, emoji) used to be split across two deltas and
  arrive as `U+FFFD` on OpenAI, Anthropic and Responses streams.
- Anthropic responses always carry `"content": []` (never `null`) when there
  is nothing to say, which the official SDKs require.
- Responses API: a `previous_response_id` chain or a `conversation` advances
  `turn_number` on every hop, and calls without `X-Session-Id` no longer store
  an engine session each. `instructions` apply to the request that sends them
  and are not replayed from earlier responses. Unmodelled input items
  (`reasoning`, `item_reference`, …) are skipped instead of becoming an empty
  user turn.
- Strict `tool_choice` forcing reports the finish reason of the API the request
  arrived on, not the agent's declared protocol (an OpenAI-protocol agent on
  `/v1/messages` now ends a forced call with `stop_reason: "tool_use"`).
- Engine failures (e.g. a broken response template) are reported as
  `server_error` / `api_error`, so SDKs retry them, instead of
  `invalid_request_error`.
- Streaming Anthropic and Gemini responses include the refusal when a response
  also has content, as the non-streaming responses do.
- Bedrock ConverseStream delivers connection-layer chaos faults to the socket
  instead of a 502 JSON body.
- `/v1/models` lists each model once with a stable `created`; tool-argument
  `minLength`/`maxLength` count characters; strict-schema 400 messages are
  deterministic; the warn-mode `X-Mockagents-Strict-Violation` header is
  bounded to 1 KiB; oversized bodies on every Conversations route return 413;
  `{{ .Timestamp }}` renders the request time; pipeline runs without a session
  id no longer share engine sessions.
- Recording: a failed cassette write no longer loses interactions (the next
  write rebuilds the file from memory); replay never sends a stored
  `Content-Encoding`/`Content-Length`, so imported gzip vcrpy cassettes replay;
  the proxy stores decoded bodies even when the client accepts gzip; the request
  hash covers the (credential-free) query string, so `?alt=sse` and plain
  requests no longer share a recording — older path-only recordings still
  replay; redaction no longer turns words like `risk-based` into `risk-***`.
- MCP: server-initiated messages are delivered in order and never lost when a
  new subscriber takes over the event stream; a request that timed out is not
  delivered later; a lagging streamable-HTTP subscriber is disconnected (and
  replays from `Last-Event-ID`) instead of silently missing events; at the
  session cap a new session is refused with `503` rather than evicting a live
  one; `id: null` and a missing method are `-32600`; malformed bodies get HTTP
  `400`; `resources/subscribe` rejects undeclared URIs with `-32002`; a
  panicking tool handler becomes an internal error.
- A2A: idle non-terminal tasks expire after the task TTL instead of pinning
  capacity forever; notifications are never answered and batches are
  `-32600`; the card URL only takes `http`/`https` from `X-Forwarded-Proto`.
- Realtime: G.711 (`audio/pcmu`, `audio/pcma`) durations and voice detection
  use the right byte rate; session memory is bounded; the advertised
  `expires_at` is enforced with a `session_expired` error.
- Updating an agent loaded from a `.json` file writes JSON back, keeping the
  file loadable. `tool_call` assertions compare numbers like
  `tool_call_args` (`2` matches `2.0`). Audit write failures are logged.
  Interaction-log and audit timestamps are stored fixed-width UTC so time
  filters order rows correctly. The standalone `mcp` and `a2a` servers bound
  request reads and idle connections.
- The JSON schemas now declare every field the server accepts:
  `metadata.tenant_id` (agent, pipeline, test suite, MCP server), the ten MCP
  fault fields (`timeout_ms`, `status_code`, `disconnect`, `reset`,
  `malformed`, `malformed_schema`, `truncate_after_bytes`, `operation_rates`,
  `fixture_rates`, `sequence_rates`) and the vector `seed`, `rate` and
  `operation_rates` faults, so editors no longer flag valid configuration. A
  test now compares every schema with its Go type.
- Chaos latency is clamped to 60 s for every distribution, not only `normal`.

---
- Python SDK: the client's `api_key` was sent only by `run_pipeline`. Every other
  call went out anonymously and, in multi-tenant mode, could reach a global agent
  instead of the tenant's. It is now sent on every request, and as `x-api-key` on
  Anthropic calls.
- Python SDK: streamed text was decoded as ISO-8859-1, which mangled non-ASCII
  content on every streaming path and in MCP events.
- Python SDK: `to_have_tool_error` read a field that no response contains, so it
  could never pass against a real server. It now reads `X-Mockagents-Tool-Errors`.
- Python SDK: injected stream faults (truncation, malformed frames) looked like
  normal completions. They now set `truncated` and `malformed_frames`.
- Python SDK: tool arguments that are valid JSON but not an object (`"[1]"`)
  raised `AttributeError` in assertions.
- Python SDK: an MCP handler that returned `None` raised before replying, which
  left the server-side request blocked until its timeout. It now replies `{}`, as
  the Go SDK does.
- Python SDK: `MockAgentServer.from_config` served the whole directory of the
  first file and rejected multi-document YAML. It now serves exactly the listed
  files, from any directories. The ignored `config_path` option is deprecated.
- Python SDK: `get_agent` and `reload_agent` URL-encode the agent name.
- **TypeScript and Go SDKs: the API key now reaches every request.** The TS
  client sent `apiKey` only on JSON calls, so every streaming call
  (`chatStream`, `messageStream`, `iterStream`) went out anonymous. The Go
  client had no way to set a key at all. In multi-tenant mode an anonymous LLM
  call is not rejected; it is routed to a different, global agent, so tests
  passed against the wrong agent. Both clients now add
  `Authorization: Bearer <key>` in one place used by every request path. When
  a key is set, Anthropic calls send it as `X-Api-Key` instead of the
  `mock-api-key` placeholder. The Go option is the new `ClientOptions.APIKey`.
- **Go `ToHaveToolCall` no longer fails on integer expectations.** Arguments
  decoded from JSON are `float64`, so `map[string]any{"limit": 5}` never
  matched. Expected and actual values are now compared as JSON, so `5`,
  `int64(5)`, `5.0` and `json.Number("5")` all match. The failure message
  prints both sides with `%#v`.
- **TS/Go tool-call arguments are no longer silently collapsed.** Malformed
  or non-object arguments used to become `{}` / `nil`, so the
  `raw_arguments` fault fixture was invisible. `ToolCall` now carries
  `rawArguments` / `RawArguments` (the exact wire text) and `argumentsValid` /
  `ArgumentsValid`. TS `toHaveToolCall` now treats an omitted key as distinct
  from an explicit `null` or `undefined`.
- **SSE parsing handles every spec-legal line ending.** TS and Go now
  normalise CRLF and bare CR to LF before splitting frames, so these cases no
  longer merge two events into one unparseable frame that was silently
  dropped: mixed endings, the `\n\r\n` blank line, CR-only streams, and a
  CRLF split across reads. The MCP event streams use the same splitter.
- **Truncated and malformed streams are observable in TS and Go.** A stream
  that ends without `[DONE]` / `message_stop`, or that carries unparseable
  frames, used to look like a normal completion. TS streams now expose live
  `stats` (`completed`, `truncated`, `malformedFrames`). The opt-in
  `failOnStreamFault` option raises a typed `StreamError` instead. Go
  `RawEventStream` and `ChunkStream` gain `Completed()`, `Truncated()` and
  `MalformedFrames()`.
- **TS/Go `MockAgentServer.start()` fails fast when the child exits early.**
  A bad agents dir or a port collision used to wait out the full health
  timeout. The error now reports the exit status and the child's logs.
- **TS/Go server helpers use `127.0.0.1`.** They used `http://localhost:<port>`,
  but the binary binds IPv4 only, and `localhost` can resolve to `::1` first.
  This matches the Python SDK.
- **The default Anthropic model is the same in every SDK.** TS and Go used
  `claude-3-5-sonnet-latest`, while Python used `claude-sonnet-4-20250514`, so
  one script could route to different agents per language. All three now use
  `claude-sonnet-4-20250514`, exported as `DEFAULT_ANTHROPIC_MODEL` (TS) and
  `DefaultAnthropicModel` (Go).
- **Binary discovery is consistent and no longer runs a stale binary.** The TS
  SDK, the Go SDK and `npx mockagents` all accept `MOCKAGENTS_BINARY`, then
  `MOCKAGENTS_BIN`, as Python already did. TS and Go no longer search parent
  directories for a `mockagents` binary, which in nested checkouts ran a stale
  build ahead of `PATH`.
- **`npx mockagents` works from Git Bash on Windows.** On Windows the release
  `.zip` is now extracted with `%SystemRoot%\System32\tar.exe` (bsdtar),
  called by absolute path. Before, the first `tar` on `PATH` ran, and GNU tar
  cannot read zip files.
- **`npx mockagents` no longer orphans the server.** The launcher used
  `spawnSync`, so a `SIGTERM` (from a supervisor or a cancelled CI step)
  killed Node and left the server holding its port. It now spawns
  asynchronously and forwards `SIGINT`, `SIGTERM` and `SIGHUP`. It also exits
  with the server's exit code or signal.
- **Docs: Go in-process client scope and `Stop` signal.** The
  `NewInProcessClient` doc no longer claims the full management API. That API
  returns 404 in-process, and the doc now says so. The `Server.Stop` doc now
  states it sends SIGINT, not SIGTERM.
- **Docs: the JS packages are ESM-only.** The `@mockagents/vitest` Jest
  section claimed plain Jest worked. Jest's default CommonJS runtime cannot
  load these packages; the docs now cover Jest's ESM mode.
- **GUI guided form (`lib/yamlPath.ts`):** a trailing `# comment` is no longer read as part of a value (editing `model: gpt-4o  # prod` used to write the comment into the value); `key:  # comment` is treated as a mapping parent rather than "holds a scalar"; quoted keys (`"name": a`) resolve, and keep their quoting on rewrite; `encodeScalar` quotes every string YAML would resolve to a non-string (`1e3`, `0x1F`, `0o17`, `1_000`, `.inf`, `-.inf`, `.nan`, `~`, `y`/`n`, …) and escapes control characters so a value stays on one line (review K-17).
- **GUI live log feed:** the credential probe used `HEAD /api/logs/stream`, which Next.js answers by running the GET handler — opening a real upstream SSE subscription per probe. The route now implements `HEAD` as a one-row `GET /api/v1/logs` auth check. The stream also sends an SSE comment first, so a quiet server no longer leaves the console on "reconnecting" until the first log event.
- **GUI editors:** the agent editor, pipeline editor and `/editor` now ask before a reload, tab close, or in-app link click discards unsaved work (`lib/useUnsavedChanges.ts`). Browser back/forward during client-side navigation is not intercepted.
- **GUI:** the agent link on a log entry percent-encodes the agent name like every other agent link.
- **GUI: a platform operator can rotate, delete and change the role of another tenant's key.** On `/admin/tenants/{id}` these three actions failed with "api key not found": the console did not tell the server which tenant the key belongs to, so the server looked in the operator's own. It now sends `?tenant=<id>`. Nothing changes for a tenant admin, who still gets a 404 for another tenant's key.
- **GUI:** fixed the issues the newly enforced lint surfaced: a missing React `key`, JSX constructed inside `try/catch` (logs and audit pages), a ref written during render (log console), and the pipeline editor's validation flag set synchronously inside an effect (now derived).

### Added

- **Agent Playground demo** ([`demo/agent-playground/`](demo/agent-playground/README.md)): a Go
  multi-agent application (REST API with an OpenAPI 3.1 spec, web UI, CLI) that runs entirely on
  mockagents, embedded in-process or external. It has 23 agents across the OpenAI, Anthropic and Gemini
  wire formats, 4 workflows (orchestrator, router, arbitration, resilience drill), SLM/LLM routing with
  escalation, retries with exponential backoff (≤5) and fallback chains, a grounding guard plus an LLM
  judge, human review gates and tool approvals, per-run traces, and runs that cannot get stuck. It ships
  a Postman collection, a Docker image and compose file, and a `verify` self-test. `make playground`,
  `make playground-verify`.
- `X-Mockagents-Tool-Errors` response header on the OpenAI, Anthropic, Gemini,
  Ollama, Bedrock and Responses endpoints. It lists the simulated tool calls whose
  fixture resolved to an error, as `tool=code` pairs.
- Python SDK additions:
  - `ChatResponse.tool_errors`, `headers`, `truncated` and `malformed_frames`
  - `ToolCall.raw_arguments` and `arguments_valid`
  - `to_have_any_response_containing`, `to_have_malformed_tool_arguments`, and a
    `tool=` filter on `to_have_tool_error`
  - `McpClient(api_key=...)` and `MockAgentServer.client(api_key=...)`
- TS streaming cancellation: `signal` (an `AbortSignal`) on every call and on
  `iterStream`. An optional `idleTimeoutMs` bounds a stalled stream once
  headers have arrived.
- TS and Go `ChatMessage` can carry assistant `tool_calls` (and
  `tool_call_id` on tool turns), so a tool round trip can be replayed under
  strict-tools id validation. TS `content` also accepts a content-parts array.
  New helpers `toAssistantMessage(response)` (TS) and
  `AssistantMessage(resp)` (Go) build the assistant turn.
- Go `Expectation.ToHaveToolCallCountByName`, matching the TS/Python named
  tool-call count.

### Documentation

- User documentation covers every feature. New getting-started guides (choosing a
  path, a step-by-step first agent, core concepts, Docker, CI, team server); a guide
  for each provider (OpenAI, Azure OpenAI, Anthropic, Gemini, Bedrock, Ollama); guides
  for response templates, tool calling, streaming, sessions, pipelines, test suites,
  contract testing, managing agents, the web console, interaction logs, deployment,
  security, multi-tenancy, costs and quotas, examples and troubleshooting; and a
  feature matrix, document-kind, HTTP-header and glossary reference.
- Every existing guide was checked by running its commands and samples, and corrected.
  Notable fixes: `chaos.enabled: false` does not switch off a configured chaos
  block; recording does not redact by default;
  install commands for packages that are not published yet now have working
  alternatives.

### Security

- **GUI: `?error=` no longer renders URL text.** `/login`, `/account`, `/admin/tenants`, `/admin/tenants/{id}` and the agent catalog carried free-text errors in the query string and printed them verbatim, so a crafted link could show phishing copy under the console's chrome. They now carry a short error code mapped to fixed copy (`gui/lib/errors.ts`); unknown values render a generic message. Upstream detail for a failed admin action travels through the server-side flash store, never the URL (review K-18).
- **GUI: raw upstream error bodies are no longer forwarded to the browser.** Every management-API failure is reduced to the server's own `{"error": …}` message, stripped of control characters and capped at 200 characters; an HTML proxy page or stack trace is dropped (`saveAgentYAML`, `saveAgent`, `savePipeline`, `runPipeline`, `fetchJSON`).
- **GUI: nonce-based Content-Security-Policy.** Pages get a per-request script nonce via `gui/proxy.ts`; `script-src` no longer allows `'unsafe-inline'` (it uses `'nonce-…' 'strict-dynamic'`). Route handlers get `default-src 'none'`. `Strict-Transport-Security: max-age=63072000; includeSubDomains` is sent in production builds.
- **GUI: the internal `MOCKAGENTS_API_URL` is no longer shown to anonymous visitors** of a multi-tenant deployment (sidebar, instrument strip, catalog lede). It stays visible in local mode, to signed-in callers, and in development builds when the server is unreachable (review 6.6).
- **GUI: `getAuthStatus` is no longer a client-callable Server Action.** Read-only session helpers moved from the `"use server"` module `lib/auth.ts` to the plain server module `lib/session.ts` (review 6.7).

## [0.5.0] - 2026-09-09

This release addressed 1 critical, 13 high and 38 medium findings from the
production-readiness audit in PRs #119–#127 and #134–#140.

**Read this first if you run multi-tenant mode or a chart deployment.** Several
defaults changed because the old ones were unsafe, and a few of those will
change behaviour for existing callers:

- `POST /v1/engines/process` is **no longer mounted by default**. It let a
  caller name any global agent directly, skipped auth like the provider
  surfaces, and was not quota-metered. Enable it with `--engine-endpoint`
  (`MOCKAGENTS_ENGINE_ENDPOINT=1`) if a test harness depends on it.
- `PUT /api/v1/pipelines/{name}` now requires the **platform** role in
  multi-tenant mode. Pipelines carry no tenant id, so one write changes what
  every tenant sees and runs; an editor floor let any tenant edit shared state.
  Reads and runs are unchanged.
- **Multi-tenant mode no longer answers CORS with `*`.** It defaults to the
  loopback GUI origins; set `--cors-origins` (`MOCKAGENTS_CORS_ORIGINS`) for any
  other browser client. Single-tenant mode still allows any origin, because it
  is an unauthenticated local-development tool — do not expose it.
- `mockagents record` and `mockagents replay` now **bind to `127.0.0.1`**
  instead of every interface, matching `mockagents mcp`. They relay your
  provider key, so the old default exposed it to the network.
- `DELETE /api/v1/logs` requires **admin**; it was the one write any
  authenticated role could perform.
- The **bootstrap platform key is no longer printed to stderr**, where it
  landed in every log aggregator. It is written to a file, or supplied from a
  secret via `MOCKAGENTS_BOOTSTRAP_KEY` / `_FILE`.
- A **single-replica chart** is now the enforced default. Running more than one
  replica without a shared tenancy backend requires
  `multiReplica.acknowledged=true`, because the replicas do not share state.

### Security
- **Tenant isolation gaps closed**: the file watcher scoped reloads and removals
  by owning tenant; the platform role stopped implicitly reading every tenant's
  data without an explicit `?tenant=`; the OIDC callback now requires
  `email_verified` (overridable with `MOCKAGENTS_OIDC_ALLOW_UNVERIFIED_EMAIL`);
  chaos fail-first counters and rate-limit windows are per (tenant, agent), so
  one tenant's traffic no longer produces 429s for another.
- **Authentication hardening**: a per-IP failed-authentication limiter
  (`MOCKAGENTS_AUTH_FAILURES_PER_MINUTE`, default 30) and a negative auth cache,
  so a credential-stuffing loop no longer costs a bcrypt hash per attempt.
  Client IPs come from a trusted-proxy allowlist (`MOCKAGENTS_TRUSTED_PROXIES`)
  rather than an unvalidated `X-Forwarded-For`.
- **Unauthenticated surfaces closed**: request-body caps and admin-timeout
  clamps on the MCP admin endpoints, an origin guard on the legacy notify
  endpoint, `--allow-remote-manage` required for a non-loopback `mcp --manage`,
  and body caps on the recording proxies.
- **GUI**: `next` moved to a release without the four server-action advisories,
  the login `?next=` guard now parses the URL instead of pattern-matching (a
  backslash-prefixed path escaped it), and CI gates production dependencies at
  `--audit-level=high`.
- **Supply chain**: every GitHub Action pinned to a SHA, `govulncheck` and Helm
  lint added to CI, and Dependabot enabled.

### Fixed
- **Recording cassettes could lose interactions.** `Append` rewrote the whole
  file outside the mutex, so two concurrent recorders raced on `os.Rename` and
  the loser's snapshot replaced the winner's. Appends are now single-writer,
  one line at a time. A non-JSON upstream body (an HTML error page) no longer
  poisons the write either — it is stored with an explicit encoding and replayed
  byte-for-byte.
- **Recorded SSE streams were cut at 60 seconds** by a whole-request client
  timeout. Each phase is bounded separately now; the stream itself is not.
- **Streamable MCP sessions never expired**, so a client that crashed without
  sending DELETE kept its session and replay buffer until 256 newer sessions
  pushed it out. Idle sessions are reclaimed after 30 minutes, before the FIFO
  cap is consulted.
- **`POST /reload` could resurrect a deleted agent** by racing the write API.
  It now takes the same lock and re-reads the file the registry recorded for
  that agent, returning 409 if that file no longer defines it.
- **Engine errors were classified by their prose** in six adapters, so a
  template failure inside a scenario named `empty-cart` was returned to the
  caller as a 400. Classification is by typed error now.
- **OpenTelemetry tracing was dead code**: the provider was never constructed,
  so the documented exporter variables produced no spans and no error. It is
  wired at startup, and an incoming W3C `traceparent` is joined rather than
  starting a disconnected trace.
- **SDK parity**: the TypeScript SDK now accepts CRLF-terminated SSE frames and
  bounds its timeout to the response headers rather than the whole stream; the
  Go SDK's tool-call assertions read the whole trajectory, matching Python,
  TypeScript, and `tool_call_sequence` in YAML.
- Graceful shutdown drains in-flight requests with a readiness signal
  (`MOCKAGENTS_SHUTDOWN_TIMEOUT`, `_DRAIN_DELAY`) instead of cutting them, and
  SSE writes refresh their deadline per frame instead of dying at the first one.

### Performance
- The session store's `GetOrCreate` takes a read lock on a hit, which is nearly
  every request; it used to serialise the whole process on one write lock.
- Vector queries clone metadata **after** top-k truncation, so a 10,000-point
  collection no longer allocates 10,000 maps to return three.
- Audit writes moved off the request goroutine, with row-count retention
  (`MOCKAGENTS_AUDIT_MAX_ROWS`).

### Documentation
- **New**: an [operations guide](site/docs/guides/operations.md) covering
  backup and restore, platform-key recovery, OIDC secret rotation, the move to
  Postgres, upgrades and replica limits; and a
  [configuration reference](site/docs/reference/configuration.md) listing every
  environment variable, which a test now keeps honest.

### Also in this release

Everything below landed on `main` between v0.4.0 and this tag, alongside the
audit work above.


### Fixed
- **Two agents sharing a `metadata.name` are no longer silent.** The registry
  kept whichever registered last and dropped the other — unreachable by name,
  and by model too, since the replaced agent's `byModel` entry went with it. A
  request for the lost agent's model then fell through to whatever the resolver
  picked next and answered from the WRONG agent instead of 404ing, with nothing
  logged. Model collisions have warned since round-9; this was their silent
  twin, and recursive directory scanning made it easy to reach, because
  organizing agents into subdirectories is exactly what that feature is for.

  `mockagents validate` now reports it as an error naming both files, and the
  server warns at load time with the file it kept and the file it shadowed. Only
  a cross-FILE collision counts: a hot reload, a `POST /reload`, and a `PUT` that
  overwrites an agent in place all re-register the same path deliberately, and
  an in-memory registration has no path to compare. Two tenants owning an agent
  of the same name is the tenancy model working, not a collision.

  Also fixed while wiring it: `mockagents validate` only ran the cross-document
  pass when a pipeline or testsuite was present, so a directory of nothing but
  agents — the common case — skipped it entirely.
- **The quickstart could not be completed.** Measuring time-to-first-green-test
  by running the page verbatim found three of its four externally-dependent
  steps dead: the "Binary (recommended)" `curl` URL 404s (release assets carry
  the version in the filename, so `mockagents_linux_amd64.tar.gz` does not
  exist — it is `mockagents_0.4.0_linux_amd64.tar.gz`); the Docker image is not
  published, which the README's install table said and the quickstart did not;
  and step 5's `pip install mockagents` fails, so the page's entire payoff was
  unreachable. All three now tell the truth and hand the reader a route that
  works. The README also corrected the list of supported Windows binaries.
- **The Python SDK no longer resolves the pip console-script shim as the
  server binary on Windows.** `_looks_like_python_wrapper` only recognized the
  POSIX shebang form; a Windows console script is a small PE launcher with the
  interpreter path in an appended payload, so the resolver happily selected
  `Scripts/mockagents.exe` — the launcher — and callers spawned it as if it were
  the server. With no real binary for it to delegate to, "binary not found"
  surfaced as a ten-second `TimeoutError` explaining nothing. Now detects both
  forms, guarded by a size check so the ~37 MB Go binary is never read looking
  for the marker.
- **`MOCKAGENTS_BIN` now works in the Python SDK.** It read only
  `MOCKAGENTS_BINARY`, while the TypeScript SDK and `@mockagents/vitest` read
  `MOCKAGENTS_BIN` — so whichever name you learned first was silently ignored in
  the other language. Both are accepted; `MOCKAGENTS_BINARY` keeps precedence.
- **`MockAgentServer.stop()` (Python SDK) no longer hangs.** It drained the
  child's stderr *before* signalling it, and reading a running process's stderr
  blocks until EOF — which a healthy server never sends. Measured: 58.8s to stop
  a live server (it only returned because something else killed the process);
  now 0.0s. Because the session-scoped `mockagents_server` fixture calls stop()
  at teardown, this hung the end of every pytest run that used the plugin — the
  zero-config path the docs now lead with. Signals first, then drains with
  `communicate()` (which also drains stdout, so a chatty server can't deadlock on
  a full pipe buffer), and still captures the child's stderr into `.logs`.

### Changed
- **An agents directory is now scanned recursively.** `start`, `validate`,
  `test`, `mcp` and `a2a` all load documents from subdirectories, so agents can
  be organized into folders and `mockagents validate ./agents` checks exactly
  the set the server will serve. Previously the scan stopped at the top level,
  which is why `mockagents validate examples/` reported 27 files against 28
  tracked — `examples/frameworks/agents/support-agent.yaml` was served by
  nobody and validated by nothing.

  Because `.yaml`/`.yml`/`.json` are all document extensions, recursion needs a
  rule for files that are not ours: **the top level of an agents directory
  belongs to MockAgents, a subdirectory may not.** Top-level files behave
  exactly as before — any document-extension file there is expected to be a
  document and is reported when it is not — while a nested file is loaded only
  if it declares `apiVersion: mockagents/…` or a kind MockAgents owns. A nested
  file that is malformed is still loaded, so a real document with a syntax
  error fails loudly rather than disappearing. Dependency and build trees
  (`node_modules`, `venv`, `dist`, `build`, `target`, `vendor`, `__pycache__`)
  and dotted directories are never descended into, and symlinked directories
  are not followed. Net effect: a project that keeps agents next to a
  `package.json` still starts.
- **Corrected: the LangGraph recipe taught a deprecated API.**
  `site/docs/guides/framework-testing.md` used
  `langgraph.prebuilt.create_react_agent`, deprecated since LangGraph 1.0 in
  favour of `langchain.agents.create_agent` — and its string-model form needs
  the `langchain` package, not just `langgraph` + `langchain-openai`, which the
  guide never said. Both corrected, with the session-id limitation of the string
  form documented alongside.
- **Requirements files no longer name an unpublished package.** `mockagents` is
  not on PyPI, so an uncommented `mockagents>=0.4.0` made
  `pip install -r requirements.txt` fail outright — before installing anything
  else. Commented out with the install-from-checkout instruction and a note to
  re-enable it once the package resolves.
- **OSS hygiene: a five-minute contributor path, eight labeled issues, and a
  stated response norm.** CONTRIBUTING opened with `make setup` and a full dev
  environment; it now opens with the actual minimum — `go build ./... && go test
  ./internal/...`, no C compiler, no database, nothing running in the background
  — plus what a contributor gets back: a first response within a week, a bump
  invited after two, and a stalled PR merged or given a concrete reason rather
  than quietly closed. The eight good-first-issues that lived as prose in
  CONTRIBUTING (and so were unfindable from the Issues tab, where newcomers
  actually look) are now filed and labeled: [#37](https://github.com/mockagents/mockagents/issues/37)–[#44](https://github.com/mockagents/mockagents/issues/44).
  Each was re-verified against the code before filing. CONTRIBUTING keeps a
  one-line index and the issues carry the detail, so there is one copy to keep
  true.
- **[`docs/EVALS_VS_TESTS.md`](docs/EVALS_VS_TESTS.md) states the stance**: evals
  measure whether the model is good enough, tests measure whether your code is
  correct; they fail for different reasons and you need both. Short, opinionated,
  with the two lists that matter — what only an eval catches, and what only a
  test catches — plus a CI shape. Linked from the README's "What it is *not*",
  which previously left the reader with a one-line pointer at promptfoo.
- **The zero-config test path is now the headline** in the README, the
  quickstart, both SDK guides, and the testing-agents cookbook: the pytest
  plugin (no import, no conftest) and `setupMockAgents()` for Vitest/Jest, with
  the trajectory assertions — `to_have_tool_call_sequence` /
  `toHaveToolCallSequence` and the `_count` pair — in the first test sample a
  visitor sees, rather than buried in an assertions reference. Every sample in
  those pages was executed before being written down.
- **Corrected: `pytest --mockagents-agents-dir examples` in the testing-agents
  cookbook never worked.** Over the provider HTTP surfaces an agent is selected
  by `spec.model` (there is no agent-name header), and six agents in `examples/`
  declare `model: gpt-4o` — so the documented command silently routed to
  `code-assistant` and the sample's assertion failed. The guide now says to copy
  the single agent under test into `./agents`, and explains why a `kind:
  TestSuite` (which targets an agent by *name*) is unaffected.
- **`GET /api/v1/health` now emits `uptime_seconds` and `agents_loaded`** — both
  were declared required in `docs/api-spec.yaml` long before anything sent them.
  Added rather than deleted from the spec, so a consumer that followed the
  published contract now works. The pre-existing `uptime` duration string stays
  (the web console reads it) and is now documented too.
- **An injected fault no longer reports `agent="unknown"`** — the engine stamps
  the resolved agent onto the request metadata at resolution time instead of
  after generation, so chaos faults, strict-tool 400s, and cancelled requests
  carry the real agent name in both `/metrics` and the interaction log. Without
  it, every failure was filed under `unknown` — useless for the one question an
  operator asks, which is *which* agent is failing.
- **`mockagents mcp` (HTTP) now binds `127.0.0.1` by default** — per the MCP
  spec's guidance for local servers (the primary DNS-rebinding defence). Pass
  the new `--bind 0.0.0.0` flag to expose it beyond the host, e.g. inside a
  container whose port is mapped out. The `initialize` handshake now also
  **echoes a supported requested `protocolVersion`** instead of always
  answering the newest revision, so pre-2025-11-25 clients no longer fail the
  handshake; capabilities advertise `completions` and `listChanged`.
- **The test runner is now multi-turn** — a `kind: TestSuite` case replays *every*
  user step as a turn in one session (the engine accumulates conversation history
  and per-session turn count), instead of only sending the last user message. This
  makes the trajectory assertions meaningful across a real conversation:
  `tool_call_sequence` / `tool_call_count` now aggregate the tool calls of every
  turn in order, and `node_sequence` aggregates the pipeline nodes across all turns;
  the outcome assertions (`response_contains`, `response_matches`,
  `scenario_matched`, `refusal`) read the final turn. A `node_id`-scoped assertion
  is evaluated against that node in the final turn. Single-step cases are
  unaffected (one turn ⇒ aggregate equals final), so existing suites behave
  identically.

### Added
- **Framework recipes are now runnable files, not prose** —
  [`examples/frameworks/`](examples/frameworks): OpenAI Agents SDK,
  LangGraph/LangChain, CrewAI, and the Vercel AI SDK, fifteen tests against one
  shared agent fixture, every one executed in CI (one venv per Python framework,
  because CrewAI pins `openai<3` and the Agents SDK requires `openai>=3` — they
  cannot share an environment). Each recipe pins the thing that framework gets
  wrong the first time: the Agents SDK ignores `OPENAI_BASE_URL` and posts
  traces to the real OpenAI backend unless you disable them; a LangChain
  provider *string* cannot carry the `X-Session-Id` that advances turn-gated
  scenarios, while a model instance can; LiteLLM needs CrewAI's `openai/` model
  prefix, and `crewai.LLM.call` returns a list rather than a string the moment a
  tool call is involved; the Vercel AI SDK takes `baseURL` on the provider
  factory, so no env var is in the picture at all. Fire-drilled by changing an
  argument in the fixture and confirming every recipe goes red.
- **A complete runnable RAG demo** at [`demo/rag-agent/`](demo/rag-agent):
  clone, `pytest`, nine green tests in ~5s, with no network, no tokens, no
  compose file and no ports to allocate — the pytest plugin owns the mock LLM
  server and the app spawns the mock MCP retrieval server itself over stdio.
  Beyond the happy path it pins the failure modes that actually ship: an empty
  index, a low-confidence-only result set, and a model that answers with a
  confident ungrounded claim citing a document retrieval never returned. The
  app's citation guardrail catches that last one — a branch that, in a suite
  running against a live model, nobody has ever executed. Retrieval is mocked as
  an MCP tool server rather than a vector store, because VectorMock does not
  exist yet (Tier 2 R11); the demo says so instead of implying otherwise. A CI
  job runs it on every push, exercised by breaking the fixture and confirming
  the job goes red — and it earned its keep on the first run, catching that the
  MCP Python SDK renamed `CallToolResult.isError` to `.is_error` in 2.0. The
  demo now reads either, with a test pinning both spellings. The suite also
  carries the **flagship guardrail-bug exhibit**: `naive_grounding_ok` is the
  check most teams write first ("did the model cite anything?"), and a test
  asserts it returns True for the fabricated answer while the real check raises.
  Against a live model that naive check would have looked correct in every test
  run anyone ever did.
- **`GET /metrics` — a real Prometheus endpoint** (FR-J02, adoption R9). Text
  exposition format 0.0.4, always on, no dependency added: the exposition is
  hand-written and its correctness is asserted against the upstream Prometheus
  parser in a test-only dependency, so the shipped binary stays lean. Families:
  `mockagents_requests_total{protocol,agent,status}`,
  `mockagents_request_duration_seconds{protocol}` (histogram, bucketed for a
  mock's sub-millisecond floor rather than Prometheus' stock 5ms),
  `mockagents_scenario_matches_total{agent,scenario,kind}` where `kind` is
  `rule|default|fallback` (a non-zero `fallback` rate means the fixtures do not
  cover the traffic under test), `mockagents_chaos_injections_total{agent,kind}`,
  plus `mockagents_build_info`, `_uptime_seconds`, `_agents_loaded`, `_ready`,
  and `_metrics_series_dropped_total`. Every family is declared even with no
  traffic. Cardinality is bounded at 1000 label sets per family, with drops
  counted rather than silent. Open in single-tenant mode; **viewer**-gated in
  multi-tenant mode, since agent and scenario names are labels. The chart's
  ServiceMonitor has pointed at this path since v0.2 — there was nothing behind
  it until now, and the chart's docs said so incorrectly (they claimed expvar
  counters that never existed; corrected).
- **`GET /api/v1/ready` — readiness, distinct from liveness** (PRD §11).
  `/api/v1/health` is the liveness signal and stays unconditional: a process
  that is alive but misconfigured must not be restarted. Readiness verifies that
  agent fixtures are loaded and that the interaction-log store answers a ping,
  returning 503 with the failing check *named* otherwise. The Helm chart's
  `readinessProbe` now points here (`probes.readiness.path`, overridable) while
  `livenessProbe` stays on `/api/v1/health` — previously both hit the same path,
  so a pod whose log store had died, or whose last agent had been deleted through
  the write API, stayed in rotation. Both probe endpoints remain unauthenticated
  in multi-tenant mode; a kubelet carries no API key and neither body exposes
  agent, tenant, or configuration data.
- **`MOCKAGENTS_DATA_DIR` relocates on-disk state** — the interaction log
  (`.mockagents.db`), audit trail (`.mockagents-audit.db`), and tenancy store
  resolve relative to the working directory by default; set this variable to
  put them anywhere writable (the directory is created if missing). This is the
  escape hatch for read-only working directories. When the resolved path is not
  writable the server now **degrades to a warning and keeps serving** rather
  than running with logging silently off — and the warning carries the DB path
  plus a hint, because SQLite reports `SQLITE_CANTOPEN` as the misleading
  `unable to open database file: out of memory (14)`.
- **`mockagents test` expands glob patterns itself** — `mockagents test
  'tests/*.yaml'` now behaves identically on zsh (quote the pattern so the
  shell doesn't abort on an unmatched glob), bash, PowerShell, and inside
  `docker run` arguments. Matches run in sorted filename order, and an
  unmatched pattern is a clear error with a non-zero exit instead of a silent
  zero-suite run.
- **Strict tools mode (`strict_tools`)** — an opt-in "fail like production"
  knob that makes the mock enforce what the real provider APIs enforce and the
  mock was otherwise lenient about. Configure it per agent under
  `spec.behavior.strict_tools` (`level: off | warn | strict`, plus optional
  `ids` / `tool_choice` / `schemas` booleans) or fleet-wide with the
  `MOCKAGENTS_STRICT_TOOLS` environment variable (per-agent YAML overrides the
  env default). Three dimensions: **round-trip tool ids** — an orphan or
  mismatched `tool_call_id` / `tool_use_id` / `call_id` (or a Gemini
  `functionResponse` that matches no prior call), and an unanswered tool call,
  now return each provider's real `400` with its documented message; **tool_choice
  forcing** — `required` / named-function / Anthropic `any`/`tool` / Gemini
  `ANY` now actually force a tool call (synthesized when the scenario emits
  none), reporting `finish_reason: "stop"` on the OpenAI family, and an unknown
  named tool is a `400`; `parallel_tool_calls: false` / `disable_parallel_tool_use`
  caps the response to one call; **strict schemas** — a `strict: true` function
  tool whose parameter schema violates the structured-outputs subset (missing
  `additionalProperties: false`, `required` not covering every key) is rejected
  at request time, exactly like the real API. `off` is the default (existing
  suites are unaffected); `warn` runs every check but only logs and sets an
  `X-Mockagents-Strict-Violation` response header (assert on its absence to
  migrate a suite incrementally); `strict` fails with the provider 400. See the
  [Strict Tools guide](https://mockagents.github.io/mockagents/guides/strict-tools/).
- **MCP `tools/call` argument validation** — a mock `kind: MCPServer` now
  validates call arguments against each tool's `inputSchema` by default (the MCP
  spec requires servers to validate inputs). A wrong-typed or missing-required
  argument returns an `isError: true` execution result with actionable,
  path-qualified feedback — never a `-32602` protocol error — matching the
  2025-11-25 revision and official SDK servers; extra arguments on a permissive
  schema stay accepted. Opt out per server with `spec.strictArgs: false`.
- **MCP bidirectional / admin surface is now served** — the documented
  server→client endpoints `GET /mcp/events`, `POST /mcp/response`,
  `POST /mcp/sample`, and `POST /mcp/roots` (sampling/roots over the Streamable
  HTTP transport) are now mounted by `mockagents mcp`; they previously existed
  only in-library and every request 404'd against a runnable server.
- **Realtime server VAD Phase 3: validation, transcription ladder, idle-loop
  guard** — an invalid `turn_detection` config in `session.update` (unknown
  `type`, `threshold` outside [0,1], negative durations, bad `eagerness`) now
  **rejects the whole update** with a GA-shaped error — `code: "invalid_value"`
  and `param` naming the exact offending field path — instead of being silently
  stored or ignored. With input transcription enabled, a commit now streams the
  full GA transcription ladder: `conversation.item.input_audio_transcription.delta`
  chunks followed by `.completed`, which now carries the **required `usage`**
  field (the `duration` variant, computed deterministically from the decoded
  audio length). The server-VAD idle timeout fires **once per stretch of user
  inactivity** — it does not re-arm after its own triggered response, so a
  silent connection cannot self-prompt forever; fresh user activity re-allows
  it.
- **Realtime server VAD Phase 2: paced responses, barge-in, idle timeout** —
  the `Session` now exposes a deadline API (`NextDeadline()` / `Tick(ctx, now)`;
  it still never spawns a goroutine or arms a timer itself) and the WebSocket
  transport selects between the client's next frame and the session's next
  deadline. On VAD-enabled sessions responses are **paced**: `response.created`
  + `rate_limits.updated` are sent immediately and the rest of the ladder
  streams one event per interval — creating the interruption window that makes
  barge-in real. A VAD speech start now **cancels an in-flight response**
  (`response.done` with `status:"cancelled"`,
  `status_details.reason:"turn_detected"`; the cancelled transcript never enters
  the conversation history) unless `interrupt_response:false`;
  `response.cancel` cancels likewise (`reason:"client_cancelled"`) and only
  errors with `response_cancel_not_active` when nothing is in flight; a second
  `response.create` during one is rejected with
  `conversation_already_has_active_response`. **`idle_timeout_ms`** is honored:
  after a response completes the deadline fires
  `input_audio_buffer.timeout_triggered` (an empty segment), commits a
  null-transcript user item, and auto-runs a follow-up response — the history
  gains a `[silence]` user turn so scenarios can match "are you still there?"
  flows. Documented simplifications: pacing uses a constant inter-event
  interval (StreamingConfig TTFT/ITL physics are a follow-on) and the idle
  deadline is `response.done` + `idle_timeout_ms` (no playback-duration
  offset). Burst emission remains the default for non-VAD sessions.
- **Realtime server VAD / turn detection (Phase 1)** — when a client enables
  `turn_detection` via `session.update`, the appended audio now drives a real
  (deterministic, pure-Go) energy detector over the PCM16 payload: speech onset
  emits `input_audio_buffer.speech_started` (with `audio_start_ms` net of
  `prefix_padding_ms`, pre-announcing the future item id), and
  `silence_duration_ms` of accumulated low-energy audio ends the turn —
  `input_audio_buffer.speech_stopped`, the same auto-commit ladder a manual
  commit produces (carrying the pre-announced item id), and, unless
  `create_response:false`, the auto-response. `threshold` is honored (mean
  absolute PCM16 amplitude, 0..1); `semantic_vad` maps `eagerness` to the
  silence window via the documented max timeouts (high 2 s, auto/medium 4 s,
  low 8 s); non-PCM payloads count as speech so synthetic test audio always
  "speaks". A stock GA voice client that only streams audio now gets the full
  server-driven turn loop instead of hanging. The session default remains
  `turn_detection: null` (GA defaults VAD on — flipping would break
  manual-commit flows), and `interrupt_response` / `idle_timeout_ms` are
  accepted but inert until the Phase 2 deadline-driven model.
- **A2A streaming + richer messages** (NF-04 depth) — the mock A2A server now
  serves **`message/stream`** over Server-Sent Events (it previously returned
  `-32601` and the Agent Card force-disabled streaming): a request streams a
  `Task` → `status-update` (working) → `artifact-update` → final `status-update`
  (`final: true`) sequence, each frame a JSON-RPC result, and the card now
  advertises `capabilities.streaming`. `message/send` can return a **bare
  `Message`** instead of a `Task` (the A2A result is `Task|Message`) when a
  response sets `as_message: true`. Messages and artifacts now model all three
  A2A **Part** kinds — `text`, `file` (bytes/uri), and `data` (structured JSON):
  incoming file/data parts round-trip into task history, and a response's
  `data:` field emits a `data` Part alongside the text. `examples/a2a-server.yaml`
  shows the data part.
- **Realtime mid-session function calls + text mode** (NF-01 depth) — a Realtime
  `response.create` now emits a `function_call` output item per tool call the
  scenario produced, with the streamed `response.function_call_arguments.delta` /
  `.done` events a voice agent's tool loop consumes (call_id + name + assembled
  JSON arguments). A response carries both an assistant message **and** its
  function calls; a content-free tool-call turn skips the message item. The
  session also honors **`output_modalities`** — `["text"]` streams a
  `response.output_text.delta`/`.done` ladder with an `output_text` content part
  instead of audio — and the session object is the **GA shape**: `type:
  "realtime"`, top-level `output_modalities` / `instructions` / `tools` /
  `tool_choice` / `max_output_tokens` (default `"inf"`), an `expires_at`, and a
  nested `audio` object whose `input`/`output` carry the format, transcription,
  turn_detection, **voice** (at `audio.output.voice`, not top level) and speed.
  `session.update` is accepted in either the GA-nested or the beta-flat form, so
  a client's settings round-trip to their GA locations. Committed
  input audio emits `conversation.item.input_audio_transcription.completed` when
  the client configured `input_audio_transcription` (otherwise the item transcript
  is null — a mock has no STT). Barge-in (server-VAD `speech_started`/`stopped`,
  mid-stream `response.cancel`) remains a follow-on: it needs an async streaming
  model that the current synchronous event-in/events-out session does not have.
- **Three cheap test-runner assertions** for `mockagents test` — `no_tool_call`
  (the response made no tool calls — the common "agent shouldn't have used a tool
  here" check), `refusal` (the response is an assistant refusal, optionally
  containing a `value` substring), and `response_matches` (the response content
  matches a `value` **regular expression**, where `response_contains` is
  substring-only). Pure runner additions.
- **`tool_call_args` assertion** — asserts a named tool was called with arguments
  matching every given entry, where `tool_call`'s subset match cannot: keys may be
  **dotted paths** into nested argument objects (`filters.class`) and values
  compare **type-tolerantly** (a YAML `2` matches the JSON `2.0` arguments take on
  the wire). Passes when some call to `tool` matches all entries. Dependency-free
  (no JSONPath).
- **`tool_error` / `handles_tool_error` assertions** — test agent error-handling
  against the mock's existing tool-error injection (`tools[].responses[].error`
  and `error_rate`). `tool_error` asserts a simulated tool result was an error
  (optional `tool` name; optional `value` matching the error code or message);
  `handles_tool_error` asserts the agent **recovered** — an error occurred earlier
  in the (multi-turn) trajectory yet the final turn is a clean answer (non-empty,
  not a refusal, not itself ending in an error), with an optional `value` the
  recovery text must contain. The runner now surfaces each turn's simulated
  `ToolResults` (aggregate + final-turn) so these read real injected errors.

### Fixed
- **The Docker image ran from an unwritable directory** — the runtime stage had
  no `WORKDIR`, so the non-root user started in `/`. Two visible symptoms:
  `mockagents init` failed with `mkdir /<name>: permission denied`, and
  interaction + audit logging were silently disabled at startup (the misleading
  SQLite "out of memory (14)"), leaving the log, cost, and audit views empty.
  The image now runs from the `/data` volume, so scaffolding and all SQLite
  state land there and survive container restarts.
- **The multi-agent model-collision warning now names the winner** — when
  several agents declare the same `spec.model`, requests resolve to the
  lexicographically smallest agent name. The startup warning said only that
  resolution was deterministic, so operators had to isolate agents to discover
  which one served traffic; it now states the rule, reports `wins=<agent>`, and
  suggests giving each agent a distinct model. Behavior is unchanged.
- **Benchmark reporting no longer drops rows silently** — benchmarks that
  register many colliding-model agents flooded stderr with per-collision
  warnings that interleaved with Go's benchmark output line, so
  `make bench-report` quietly wrote 15 of 17 results. Those benchmarks now
  silence the default logger for their duration.
- **The tool-call loop now converges on every protocol** — the canonical agent
  loop (ask → model returns a tool call → client sends the tool result → model
  answers) previously never converged against the mock: scenario matching keys
  on the last user message, so a request whose tail was a tool result re-matched
  the original question and re-issued the *same* tool call forever. This
  affected OpenAI Chat Completions (and Azure), the Responses API, Gemini, and
  Anthropic. The engine now detects a tool-result tail and consumes an identical
  re-issue so the loop terminates naturally (`finish_reason` / `stop_reason`
  falls out per provider), while genuinely different or multi-step calls still
  go out. `tool_choice: "none"` is now honored on every surface (scenario tool
  calls are suppressed), and a batch of wire-shape fixes make no-argument calls
  render `{}` (Anthropic `tool_use.input` is a required key; OpenAI/Responses
  emit `"{}"` not `"null"`), Anthropic tool-call ids carry the `toolu_` prefix,
  `stream_options.include_usage` emits the final usage chunk, Gemini attaches
  `finishReason` to the last content-bearing chunk, and the OpenAI error
  envelope renders `param: null`. Verified against the live `openai`,
  `anthropic`, and `google-genai` SDKs.
- **MCP Streamable HTTP spec conformance** — a batch of fixes to the mock MCP
  server: spec-accurate JSON-RPC error codes (`-32602` for an unknown tool name
  or bad arguments, `-32002` for an unknown resource URI, `-32600` for a batch
  body, `-32602` for an unknown pagination cursor or a missing required prompt
  argument); id-less requests are treated as notifications and never answered;
  error responses whose id can't be determined render `"id": null` instead of
  omitting the member; a session allows at most one concurrent server→client
  `GET` stream (a second is `409 Conflict`); an over-sized stdio frame yields a
  parse error and the loop keeps serving instead of the process exiting; and
  schema-less tools / nameless resources always carry the required `inputSchema`
  / `name` members so a strict SDK client can parse the whole list.
- **Realtime fidelity, live-SDK verified** — a sweep of the Realtime WebSocket
  surface validated against `openai-python` over a real socket (zero schema
  validation errors across ~250 events): server VAD now defaults **on** per the
  GA API; VAD auto-commit no longer trips the 100 ms minimum-commit floor; the
  Realtime tool loop converges (an identical `function_call` is not re-issued
  after its `function_call_output`); per-session **quota enforcement and
  interaction logging** now apply to Realtime connections (through adapter
  hooks, since a long-lived socket bypasses the HTTP middleware chain);
  ephemeral `client_secrets` keys seed the session config; transcription-only
  sessions are gated correctly; and several GA error/event shapes were
  corrected. A strict-mode env knob (`MOCKAGENTS_REALTIME_STRICT`) rejects
  unknown `session.update` fields with a GA-shaped `unknown_parameter` error.
- **Realtime round-4 fidelity batch** (4th adversarial eval, verified against
  the GA SDK types) — **VAD:** the GA `threshold` scale (0..1 activation) was
  compared directly against mean-abs PCM16 amplitude, so **real microphone
  audio never triggered speech detection** (typical speech averages ~0.08 of
  full scale vs the 0.5 default); a new amplitude mapping makes GA-typical
  values work on realistic levels. `speech_stopped.audio_end_ms` now includes
  the silence window per GA; `idle_timeout_ms` arms only under `server_vad`.
  **Out-of-band concurrency:** GA allows `conversation:"none"` responses to run
  in parallel with the default-conversation response — the mock rejected all
  concurrency, breaking the guardrail/side-response pattern. OOB responses are
  now burst-emitted, never occupy the in-flight slot, and can no longer be
  cancelled by VAD barge-in (GA scopes `interrupt_response` to
  default-conversation responses). `response.cancel` honors `response_id`.
  **Cancellation:** an interrupted response now closes out its in-progress item
  (the `*.done` events fire, the item is re-stamped `incomplete`, listed in the
  cancelled `output`, and retrievable as incomplete) instead of dropping the
  ladder; cancelled and failed `response.done` carry `usage`. **Responses:**
  per-response `audio.output.{voice,format}` and `max_output_tokens` overrides
  are honored and echoed; an integer cap is enforced (trimmed transcript,
  status `incomplete`, `status_details.reason:"max_output_tokens"`).
  **Items:** `conversation.item.create` acks echo the client's content **as
  sent** (input_audio/input_image/multi-part/assistant `output_*` parts survive
  instead of being rebuilt as a single `input_text`); truncation is restricted
  to assistant message items with audio content. **Session/endpoints:**
  `session.created` reports the server-default instructions when the client set
  none; `conversation.created` is emitted after `session.created`; the
  `client_secrets` response session embeds the required `client_secret`
  {value, expires_at} and the `audio.input` block, echoes requested
  `output_modalities`/`tools`/`tool_choice`/`turn_detection`, and defaults to
  the GA-documented **600 s** expiry; legacy `POST /v1/realtime/sessions`
  returns the pre-GA shape (the session object itself) instead of the GA
  envelope.
- **Realtime polish batch (round-3 eval F10/F15–F18)** — (F10) a client-supplied
  `item.id` on `conversation.item.create` is honored (pre-generated ids can now
  be truncated/deleted/retrieved; duplicates rejected with `param: "item.id"`),
  and the event's `previous_item_id` places the item: `"root"` inserts first, a
  known id inserts after it (the `previous_item_id` chain tail only moves for
  appends), an unknown id errors `item_not_found` — engine history stays
  append-order (documented mock simplification). (F15) the `response` envelope
  now carries `usage` (null until `response.done`), `audio.output`
  (voice + format), and `max_output_tokens`. (F16) `usage.input_token_details`
  gains `image_tokens` and `cached_tokens_details` (text/audio/image). (F17)
  `session.update` now stores and echoes `tracing`, `truncation` (default
  `"auto"`), `prompt`, `include`, `parallel_tool_calls` (default `true`), and
  `audio.input.noise_reduction`, and accepts the beta-flat aliases
  `turn_detection` (validated like the GA nested form) and
  `input_audio_format`/`output_audio_format` (`"pcm16"`/`"g711_ulaw"`/
  `"g711_alaw"` translated to GA format objects). (F18)
  `POST /v1/realtime/client_secrets` reads the GA request shape —
  `session.audio.output.voice`, `session.instructions`, and
  `expires_after.seconds` (clamped 10–7200 s, default 60) — and returns a fuller
  GA session stub.
- **Realtime `response.create` inline overrides** (round-3 eval) — the inline
  `response` payload was silently ignored. The mock now honors per-response
  `instructions` (override the session system prompt for one turn),
  `output_modalities` (switch one response between the audio and text ladders;
  beta `modalities` alias accepted), `metadata` (echoed verbatim on the
  `response.created`/`response.done` envelope — the field clients route
  side-responses by), and **`conversation: "none"`** (out-of-band responses: the
  response joins no conversation — `conversation_id` is `null`, no
  `conversation.item.*` mirror is emitted, the transcript does not become
  context for later turns, and the `previous_item_id` chain is untouched).
  Per-response `tools` and custom `input` context remain unsupported (the
  engine's tools come from the agent definition). The response envelope now also
  always carries `metadata` (null unless set).
- **Realtime conversation-item operations** (round-3 eval) —
  `conversation.item.truncate` (the barge-in primitive every interruption-capable
  WS client sends), `conversation.item.retrieve`, and `conversation.item.delete`
  previously returned an `unknown_event` error. The session now indexes every
  completed conversation item: truncate acks `conversation.item.truncated`
  (echoing `item_id`/`content_index`/`audio_end_ms`) and drops the truncated
  audio transcript from the stored item; retrieve returns
  `conversation.item.retrieved` with the item; delete acks
  `conversation.item.deleted`. Unknown ids get an `item_not_found` error rather
  than `unknown_event`. (Mock simplification: deletion does not rewrite the
  engine history already accumulated.)
- **Realtime error fidelity** (round-3 eval) — three gaps in how failures reach
  a GA client: (1) a response that cannot be generated now closes the ladder —
  `response.done` is **always** emitted (status `failed` +
  `status_details.error`, preceded by a `server_error` event carrying the
  detail) instead of a bare error that left clients awaiting `response.done`
  hanging; (2) `response.cancel` now returns the cancel-specific
  `response_cancel_not_active` error (which SDKs recognize and suppress) instead
  of `unknown_event`; (3) error objects now carry the full GA shape — `param`
  (null) and `error.event_id` echoing the id of the client event that caused the
  error, the correlation handle SDKs match errors to requests with.
- **Realtime tool loop: `function_call_output` items now work** (round-3 eval) —
  a client answering a `function_call` with `conversation.item.create`
  `{type:"function_call_output", call_id, output}` previously had the item
  mangled into an empty user *message* (its ack carried the wrong item shape)
  and the output never reached the engine, so follow-up scenario matching could
  not see tool results. The item is now parsed by type (mirroring the Responses
  adapter's mapping): the output joins history as a `tool` turn and the ack
  echoes the real `function_call_output` item (`call_id` + `output`). Echoed
  `function_call` items (context replay) are likewise acked with their real
  shape instead of a message rewrite.
- **Realtime GA wire-shape corrections** (round-3 eval, verified against the GA
  SDK types): the `response.content_part.added`/`.done` events' `part.type` now
  uses the GA short names `"text"`/`"audio"` (item *content* correctly keeps
  `output_text`/`output_audio` — the GA API is asymmetric here); the default
  `output_modalities` is now `["audio"]` (GA responses are only ever `["audio"]`
  or `["text"]`, never both); and the spurious `content_index` field added to
  `response.function_call_arguments.delta`/`.done` by the round-2 sweep is
  removed (a `function_call` item has no content parts; the GA event types omit
  it).
- **Realtime GA `conversation.item.added` / `conversation.item.done`** — the mock
  announced a new conversation item with the beta `conversation.item.created`
  event; the GA dialect replaced it with an `added` → `done` pair. Both are now
  emitted (each carrying `previous_item_id` and the completed item) after a
  client `conversation.item.create` and on `input_audio_buffer.commit`. Response
  output items are mirrored too: each `response.output_item.added`/`.done` in the
  response ladder is now followed by the matching `conversation.item.added`
  (status `in_progress`) / `conversation.item.done` (finalized) — so a client
  tracking the conversation from conversation-item events sees model turns as
  well as user turns.
- **Realtime `previous_item_id`** — the `input_audio_buffer.committed` and
  conversation-item server events now carry `previous_item_id` (the id of the
  prior conversation item, or `null` for the first item), a field GA SDKs use to
  order the conversation. The id chains across item creates, committed audio
  buffers, and response output items, so a turn following a model response
  correctly points back at that response's item rather than the last user item.
- **A2A stream no longer silently drops a frame** — on a (defensive) JSON-marshal
  failure mid-`message/stream`, `serveStream` now aborts the SSE stream instead of
  `continue`-ing, which could emit a stream that looks complete but is missing a
  frame (including the terminal `final: true` status-update).
- **Fidelity polish (round-2 eval, minor gaps)** — Realtime: `response.done`
  usage adds the GA per-modality
  `input_token_details`/`output_token_details`; and the `response` envelope
  (created + done) now carries `output_modalities`, `conversation_id`, and
  `status_details`. Runner: numeric tolerance in `tool_call_args` now covers every
  int/uint/float kind plus `json.Number` (not just `int`/`float64`), and the
  validator now **rejects `node_id`** on the whole-run aggregate assertions
  (`node_sequence`, `tool_error`, `handles_tool_error`, `latency_ms_lt`) instead
  of silently ignoring it. Docs note that `handles_tool_error` is a multi-turn
  check and which assertions accept `node_id`. A2A: corrected an overstated
  "`preferredTransport` is required" comment (it is optional in the v0.3 schema).
- **Fidelity polish (round-2 eval)** — three spec-conformance gaps in the new
  surfaces. (1) Every Realtime **server event now carries a unique `event_id`**
  (a required field on all Realtime events; previously omitted, which trips
  strict SDK models) — stamped at one choke point so every emit path is covered,
  including the adapter's JSON-parse error. (2) The A2A **Agent Card defaults the
  required `version` and `description`** when a document omits them, and `skills`
  now always renders as a JSON array (never null/omitted) — so a minimal card is
  still spec-valid. (3) The TestSuite **schema and validator agree on `max_ms`**
  (schema now `minimum: 1`, matching the validator's positive-value rule).
- **TestSuite validation rejected the NF-03 trajectory assertions** — the
  validator and the JSON schema only knew the four original assertion types, so
  `mockagents validate` (and the GUI/schema check) flagged a suite using
  `tool_call_count`, `tool_call_sequence`, or `node_sequence` — the very
  assertions NF-03 shipped — as `unknown assertion type`. The validator and
  `schema/mockagents-v1-testsuite.json` now recognize all assertion types
  (including the new behavioral ones) and validate their type-specific fields
  (`count` ≥ 0, non-empty `sequence`, compilable `response_matches` regex).
- **Realtime API now speaks the GA wire dialect** — the mock advertises the GA
  model `gpt-realtime` but was emitting the deprecated **beta** response events
  (`response.audio.delta` / `response.audio_transcript.delta` / `…done`) and the
  beta `type:"audio"` content part. OpenAI removed the beta interface in May 2026,
  so a current SDK received **no audio or transcript**. The response ladder now
  uses the GA names — `response.output_audio.delta`,
  `response.output_audio_transcript.delta`, their `.done` counterparts, and the
  `output_audio` content-part type — and emits the standard `rate_limits.updated`
  event at the start of each response.
- **Conversations API fidelity** — three bugs that broke the OpenAI SDK's stateful
  thread flow. (1) The Responses object now echoes `conversation: {"id": …}` so an
  SDK can read `response.conversation.id` to continue a thread (it was omitted
  entirely). (2) `GET /v1/conversations/{id}/items` now honors `limit`,
  `order` (defaulting to `desc`, newest-first, like the real API), and the `after`
  cursor, and reports an accurate `has_more` (it previously returned every item in
  insertion order with `has_more` hardcoded `false`). (3) A turn with `store:false`
  still appends its input + output to the referenced conversation — conversation
  items have their own lifecycle and are not gated by the Responses `store` flag
  (the next turn was silently losing history).
- **A2A Agent Card now satisfies the v0.3 spec** — the served card was missing the
  **required** `preferredTransport` field (spec-strict clients reject a card
  without it); it is now filled with `"JSONRPC"` at serve time. Each skill's `tags`
  is also a required field that must be a JSON array — a skill that left it unset
  rendered `null`, so the server now normalizes it to `[]`. The declared
  definition is never mutated by this normalization.

### Documentation
- Added troubleshooting guidance for container permissions, chaos configuration
  and client latency. See the [troubleshooting guide](site/docs/guides/troubleshooting.md).
- Added load tests for throughput, A2A, batch processing, MCP and chaos isolation.
- **Performance characterized across three measurement cycles** (no code
  changes were needed to reach these numbers; they document existing behavior
  on laptop-class hardware): ~4,000 RPS non-streaming at p95 under 20 ms;
  streaming, MCP `tools/call`, A2A `message/send`, and cassette replay all
  within a few percent of that same figure; the Anthropic and Gemini adapters
  within 1% of OpenAI; Batch fan-out **sub-linear** — per-request cost falls
  roughly 6x as a batch grows from 100 to 5,000 requests, reaching ~36,500
  requests/second of dispatch. A 90-minute soak ran 4.6M requests with zero
  errors and a flat latency profile. Two capacity notes worth knowing: every
  request without an `X-Session-Id` holds a session for 30 minutes (~2-2.5 KB
  each), so high-RPS sessionless load can reach multi-GB resident memory before
  TTL expiry balances it — reuse a session id to keep memory flat; and the
  interaction-log retention cap (`MOCKAGENTS_LOG_MAX_ROWS`) is enforced by a
  pruner on a 60-second interval, so a live table sits at the cap plus up to
  one minute of writes rather than at a hard ceiling.
- **Architecture documentation rebuilt** — `ARCHITECTURE.md` (also published on
  the docs site) is a full rewrite with seven verified Mermaid diagrams: system
  context, a component map with the package import-direction rules, and sequence
  diagrams for the Chat Completions request flow, the Realtime session
  (server VAD, barge-in), and the MCP Streamable HTTP transport, plus a
  cross-cutting chaos / strict-tools view and a data / deployment view.
- **New user guides** for the Realtime API, MCP servers, A2A agents, strict
  tools, and chaos / fault injection, plus TypeScript and Go SDK reference
  pages joining the Python one; the existing pages were swept for stale
  commands, flags, and YAML fields against the current code.

## [0.4.0] - 2026-06-17

### Added
- **Mock A2A (Agent2Agent) servers** (NF-04) — a new `kind: A2AServer` document
  and a `mockagents a2a` command that serve Google's agent-to-agent protocol
  (now Linux-Foundation-governed), mirroring how `kind: MCPServer` mocks MCP. The
  server publishes the declared **Agent Card** at `/.well-known/agent-card.json`
  (URL/protocolVersion/modes filled in at serve time) and answers the JSON-RPC
  surface at `POST /`: `message/send` runs the document's canned, match-based
  responses and returns a `Task` (status + artifact + history), `tasks/get`
  retrieves it, and `tasks/cancel` cancels a non-terminal task (terminal tasks
  return the A2A `TaskNotCancelable` error). Loader + validator + single-file
  `validate` dispatch were extended for the new kind; an `examples/a2a-server.yaml`
  shows a weather agent. Streaming (`message/stream`), push notifications, and
  signed cards are documented follow-ons.
- **OpenAI Realtime API over WebSocket** (NF-01) — the first WebSocket transport
  in the mock, for testing **voice agents** deterministically and offline.
  `GET /v1/realtime` upgrades to a WebSocket speaking the Realtime event protocol,
  and `POST /v1/realtime/client_secrets` (and the legacy `/v1/realtime/sessions`)
  mints an ephemeral session token. On connect the server emits `session.created`;
  it handles `session.update`, `conversation.item.create` (text input),
  `input_audio_buffer.append`/`commit`/`clear`, and `response.create`. A
  `response.create` runs the agent's scenario engine on the accumulated
  conversation and streams the full response event ladder (`response.created` →
  `output_item.added` → `content_part.added` → `audio_transcript.delta` +
  `audio.delta` … → `response.done`). Audio is **synthesized deterministically**
  (a mock has no TTS — stable base64 PCM16 derived from the transcript), and the
  transcript is whatever the matched scenario produces, so a voice-agent test is
  fast, free, and reproducible. Built on `github.com/coder/websocket` (pure-Go,
  zero transitive deps). Mid-session tool calls, barge-in/interruption, and
  WebSocket fault injection are documented follow-ons.
- **Agent-trajectory test assertions** (NF-03) — the `mockagents test` runner
  gains three assertions that target the most common 2026 agent bugs (wrong tool,
  wrong count, wrong order):
  - `tool_call_count` — the exact number of tool calls in the response
    (`count:`; a pointer so `count: 0` asserts "no tool calls");
  - `tool_call_sequence` — the ordered list of tool-call names (`sequence:`);
  - `node_sequence` — the ordered pipeline node ids that ran, for `target:
    pipeline:` suites (`sequence:`) — a multi-agent planning/trajectory check.
  (The existing `tool_call` assertion already does subset/partial argument
  matching.) Pure additions to the runner + TestSuite schema; existing suites
  are unaffected.
- **OpenAI Conversations API** (NF-02) — the stateful companion to the Responses
  API and the replacement for Assistants Threads (the Assistants API sunsets
  2026-08-26). `POST/GET/POST(update)/DELETE /v1/conversations` plus the
  `/v1/conversations/{id}/items` list/create/get/delete sub-resource, backed by a
  per-tenant bounded-FIFO store. The Responses API gains a `conversation` param (a
  string id or `{"id": …}`): the conversation's stored Items are replayed as prior
  turns, and — when `store` is not false — each turn's input and output are
  appended back to it, so a multi-turn loop carries state by passing a conversation
  id instead of chaining `previous_response_id` (the two are mutually exclusive).
  The item→message mapping is shared with the inline Responses input parser, so
  replaying a conversation and sending the same items inline produce identical
  history.
- **Manage MockAgents agents over MCP** (MCP-03) — `mockagents mcp --manage` now
  exposes the agent write API as built-in MCP tools, so an MCP client (e.g. an AI
  coding agent) can manage your mock fixtures over the Model Context Protocol:
  - **`list_agents`** — name, model, protocol, and scenario count of every served
    agent;
  - **`get_agent`** — an agent's canonical YAML by name;
  - **`validate_agent`** — validate a definition (YAML or JSON) without persisting
    it, returning the same report the CLI/editor use;
  - **`create_agent`** — create a new agent (conflict-checked); it serves
    immediately and persists to `--agents-dir`;
  - **`put_agent`** — create-or-replace;
  - **`delete_agent`** — stop serving and remove the persisted file.
  The tools reuse the write API's validation, canonicalization, path-safety, and
  persist-in-place semantics. `--manage` works even with no `kind: MCPServer`
  document (it serves a synthetic `mockagents-admin` server), and composes with a
  declarative server's own tools when one is selected. Under the hood the MCP
  server gained a generic `RegisterTool(spec, handler)` hook so a tool's
  `tools/call` can be backed by Go code (a domain failure returns an `isError`
  result; an unexpected fault maps to a JSON-RPC error) instead of only the
  declarative canned responses. MCP-side authentication/tenancy (managed agents
  are owned by the single-tenant namespace today) is a documented follow-on.
- **Anthropic Message Batches API** (A-08) — the asynchronous, inline sibling of
  `/v1/messages`, completing the Batch surface alongside the OpenAI Files+Batch
  API. `POST /v1/messages/batches` takes its requests inline
  (`{"requests":[{"custom_id","params"}, …]}` — no Files prerequisite), processes
  the whole batch eagerly and deterministically by replaying each request's
  `params` through the live `/v1/messages` handler (so a batched request is
  byte-for-byte the same as the synchronous one), and exposes `GET`/list/cancel/
  delete plus `GET /v1/messages/batches/{id}/results` (JSONL). `processing_status`
  (`in_progress` → `ended`, or `canceling` → `ended` after a cancel) is derived
  from elapsed time vs. an optional `X-Mockagents-Batch-Delay-Ms` so a poll loop
  observes the lifecycle without any background goroutine; `request_counts`
  tallies succeeded/errored (and canceled on cancel). The whole batch is validated
  up front (non-empty, ≤100k requests, unique non-empty `custom_id`s, params
  present), and the store is per-tenant bounded-FIFO. Streaming is forced off on
  batched requests so it can't corrupt the JSONL framing.
- **MCP conformance badge + CI** (M-02) — a new `mcp-conformance` workflow runs
  the official [`@modelcontextprotocol/conformance`](https://www.npmjs.com/package/@modelcontextprotocol/conformance)
  server suite against the mock's Streamable-HTTP `/mcp` endpoint on every change
  to the MCP code or fixture. It serves `conformance/server/` and gates the run
  with `conformance/expected-failures.yml`, so a new regression — or a baselined
  scenario that starts passing (stale entry) — fails CI. All static-content
  scenarios pass; the baseline holds only the flows a static declarative mock
  can't model (server-initiated sampling / elicitation / progress / log
  notifications mid-call, and stateful URI templates). A `conformance-validated`
  badge links the workflow. To reach that bar the MCP server gained:
  - **embedded-resource content blocks** — a `type: resource` tool/prompt block
    now serializes to the spec's `{type:"resource", resource:{uri,mimeType,text,blob}}`
    EmbeddedResource shape (previously the fields were emitted flat on the block);
  - **`audio` content blocks** — `{type:"audio", data, mimeType}` is now a valid
    content type alongside `text`/`image`/`resource`;
  - **`resources/subscribe` + `resources/unsubscribe`** — the server tracks the
    subscribed URI set and returns `{}`, and advertises `resources.subscribe` in
    `initialize`;
  - **prompt argument interpolation in resource URIs** — `{{arg}}` placeholders
    are now expanded in a content block's `uri` (not only in `text`), so a prompt
    can embed a resource whose URI is supplied as an argument.
- **`setup-mockagents` GitHub Action — source builds + self-test** (E-03) —
  the `deploy/actions/setup-mockagents` and `deploy/actions/mockagents-test`
  composite actions gain a `source-path` input that builds the CLI from a local
  checkout (`go build ./cmd/mockagents`) instead of `go install …@latest`. This
  lets a workflow test its own working tree (`source-path: ${{ github.workspace }}`)
  and unblocks CI before a release tag exists. A new `actions-selftest.yml`
  workflow exercises both actions end-to-end against the repo's `examples/`
  (start → exported `OPENAI_BASE_URL` round-trips a chat completion; validate →
  `kind:TestSuite` → JUnit report), so a regression in the action wiring fails
  CI instead of every downstream consumer. Added a `README.md` for
  `setup-mockagents` and hardened both install steps to pass inputs via `env:`
  rather than inline `${{ }}` interpolation. (Marketplace publishing remains a
  release-time step.)
- **`@mockagents/vitest` test-runner helper** (E-02) — a new package
  (`sdk/vitest`) that auto-spawns the MockAgents server once per test file and
  redirects the OpenAI / Anthropic / Gemini SDK base-URL (and dummy key)
  environment variables at it, mirroring the Python `pytest` plugin's
  zero-change ergonomics:
  - `setupMockAgents(options)` registers a `beforeAll` that starts the server on
    an auto-selected free port and patches the provider env, and an `afterAll`
    that restores the env and stops the server. The returned handle exposes
    `.url` / `.server` / `.client`.
  - A `mockagentsFixture(handle)` helper layers idiomatic Vitest fixtures
    (`mockagents`, `mockagentsClient`) on top for fixture-injection style.
  - A `@mockagents/vitest/jest` subpath provides the same `setupMockAgents`
    wired to Jest's global hooks (importing it pulls in no Vitest dependency).
  - Options extend `MockAgentServerOptions` with `patchEnv` (default `true`),
    extra `env` (merged after, and overriding, the provider patch; restored
    afterwards), and `startTimeoutMs`. Reuses the SDK's `MockAgentServer` /
    `MockAgentClient` rather than reimplementing process spawn/health logic.
    (npm publish under the `@mockagents` scope is a follow-on release step.)
- **Streamable HTTP MCP transport** (M-01) — `mockagents mcp --transport http`
  now serves the current MCP Streamable HTTP revision on a single `/mcp`
  endpoint instead of the legacy POST-only JSON handler:
  - **POST** — send one JSON-RPC message. A request is answered either with a
    single `application/json` body or, when the client sends
    `Accept: …text/event-stream`, as a short SSE stream carrying the response as
    a `message` event before closing. A notification or response (no `id`) is
    acknowledged with `202 Accepted` and no body.
  - **GET** — opens a resumable server→client SSE stream. Every event carries a
    monotonic `id:`; a reconnecting client replays only the events it missed by
    sending `Last-Event-ID`.
  - **DELETE** — terminates the session.
  - **Sessions** — the server mints an `Mcp-Session-Id` on `initialize` and
    returns it on that response; later requests must echo it (an absent header
    is `400`, an unknown/expired id is `404` so the client reinitializes).
  - **Hardening** — `Origin` is validated to defend against DNS rebinding
    (disallowed origin → `403`; loopback always allowed), the
    `MCP-Protocol-Version` header is validated on post-init requests
    (unsupported → `400`), POST bodies are size-capped, the session table and
    per-session event log are bounded, and concurrent GET streams per session
    are capped (excess → `429`).
  - The default advertised protocol version is bumped to **`2025-11-25`**, with
    `2025-06-18` / `2025-03-26` / `2024-11-05` still accepted in the
    `MCP-Protocol-Version` header. A new `/mcp/notify` admin endpoint pushes a
    server notification onto every live session's GET stream. The legacy
    POST-only JSON transport remains available at **`/mcp/rpc`**. (Server-
    initiated `sampling`/`roots` over the streamable stream and JSON-RPC
    batching are documented follow-ons.)
- **OpenAI Files + Batch API** (A-08) — the asynchronous, file-driven sibling of
  the per-request endpoints, so a client can run the full
  upload → create → poll → download flow against the mock:
  - **Files API** — `POST /v1/files` (multipart upload with a `purpose`),
    `GET /v1/files` (with the `purpose` filter), `GET /v1/files/{id}`,
    `GET /v1/files/{id}/content` (raw bytes), and `DELETE /v1/files/{id}`. An
    in-memory, per-tenant store (bounded FIFO) backs both the uploaded request
    JSONL and the batch-generated output/error files.
  - **Batch API** — `POST /v1/batches`, `GET /v1/batches`, `GET /v1/batches/{id}`,
    and `POST /v1/batches/{id}/cancel`. The input file is processed **eagerly and
    deterministically** at create time: each JSONL line
    (`{custom_id, method, url, body}`) is replayed through the **live** endpoint
    handler it names, so a batched request is byte-for-byte the same as the
    synchronous one. Supported endpoints: `/v1/chat/completions`,
    `/v1/embeddings`, `/v1/responses`.
  - Dispatched results are written to an `output_file` (one JSONL line per
    request, with the sub-response's `status_code` and `body`); lines that can't
    be dispatched at all (malformed JSON, missing/duplicate `custom_id`, an
    endpoint that doesn't match the batch) go to an `error_file`, and the
    `request_counts` (`total`/`completed`/`failed`) tally both.
  - **Simulated lifecycle** — status is derived from elapsed time on every read
    (no background goroutine): batches complete immediately by default, or stay
    `in_progress` until an optional `X-Mockagents-Batch-Delay-Ms` header elapses,
    so a poll loop can observe the non-terminal state. `cancel` works while a
    batch is in flight. Streaming is forced off on batched requests (the real
    Batch API rejects it; an SSE body would also break the JSONL framing).
- **Per-framework "Testing with MockAgents" guide** (DOC-01) — a new
  [Testing with Agent Frameworks](site/docs/guides/framework-testing.md) guide
  with copy-pasteable, demo-grounded recipes for the agent frameworks that have
  no official mock story: OpenAI Agents SDK (Responses + Chat Completions),
  Anthropic Claude Agent SDK (CLI subprocess + MCP-namespaced tools), Google ADK
  (native Gemini + LiteLLM bridge), CrewAI (`crewai_mock_llm` adapter), and
  LangChain/LangGraph (`chat_openai`/`chat_anthropic`/`patched_env` adapters).
  Covers the per-framework redirect mechanism, the `/v1`-suffix-vs-root gotcha,
  loop-termination via `X-Session-Id` (or content markers), and how to assert
  (TestSuite, the `mockagents` pytest fixture, the interaction log). Linked from
  the README docs index and the mkdocs nav.
- **Connection-layer fault injection** (FB-03 slice 5, completing the FB-03
  failure-injection catalog) — a new `chaos.connection` block faults the request
  at the TRANSPORT layer, before any HTTP response is written, by hijacking the
  TCP connection:
  - `mode: reset` (alias `peer-reset`) — sends a TCP RST (client sees "connection
    reset by peer").
  - `mode: empty` — closes with no bytes (client sees an empty reply / EOF).
  - `mode: random` (aliases `random-then-close`, `garbage`) — writes non-HTTP
    garbage bytes then closes (client sees a malformed response).

  Triggered by `rate` (probability) or `fail_first` (the first N requests, then
  recover) with the same semantics as `chaos.errors`; on HTTP/2 (no hijack) the
  server falls back to a 502. Adds the `connection-reset` preset and
  `examples/connection-fault-agent.yaml`. This is the transport-level complement
  to the existing HTTP-status faults (`chaos.errors`) and mid-stream faults
  (`streaming.truncate_after_chunks` / `malformed`). (Also fixes the
  InteractionCapture `captureWriter` to implement `Unwrap` so
  `http.ResponseController` can reach the connection through the full middleware
  chain.)
- **Cassette importers** (R-05, completing record/replay v2) — convert existing
  recordings into a MockAgents cassette that `mockagents replay` serves:
  - `mockagents import vcr <cassette.yaml>` — import a vcrpy (Python) YAML
    cassette. Handles vcrpy's body shapes (scalar string, `{string: ...}`,
    `{base64_string: ...}` including gzip'd, capped at 32 MiB against
    decompression bombs) **and parsed-JSON request bodies** (vcrpy's JSON
    serializer renders the body as a YAML mapping — re-encoded to JSON so it
    imports and hash-matches). By default only POSTs to known LLM paths are kept
    (`--all` imports everything); credential-bearing headers (Authorization,
    Cookie, `x-api-key`, `x-goog-api-key`, bearer/token/secret/auth headers) are
    dropped; non-importable interactions are skipped with a reason rather than
    failing the whole file.
  - `mockagents import openai-stored-completions <export.jsonl>` — import an
    OpenAI stored-completions JSONL export. Accepts an envelope
    (`{"request":..,"response":..}`) or a flat stored completion (reconstructs
    the request from `model` + `messages`→`/v1/chat/completions` or
    `input`→`/v1/responses`, plus sampling params). Unrecognized lines are
    skipped with a reason.
  - `Cassette.AppendAll` writes an imported batch to disk in a single pass.

  Note: secrets embedded in request/response **bodies** are not redacted on
  import — review before committing, or re-record through
  `mockagents record --redact`.
- **Replay record modes** (R-01) — `mockagents replay --record-mode=<mode>
  --upstream <url>` turns the replay server into a record/replay hybrid by
  wiring the upstream into the existing `Replay.Fallback` seam:
  - `none` (default) — replay only; a miss returns the 404 diagnostics
    (byte-for-byte unchanged from before).
  - `new_episodes` — replay recorded interactions; on a miss, forward to
    `--upstream`, serve the client, and record the new interaction so it replays
    next time.
  - `once` — like `new_episodes` when the cassette holds nothing yet (records),
    like `none` when it is already populated (replay only). Resolved against the
    recorded count, so a leftover empty cassette still records.
  - `all` — never replay; forward + record every request (faithful re-record /
    passthrough, errors included).

  Record-on-miss reuses the record command's `--api-key` / `--redact` /
  `--redact-pattern` wiring and never caches a transient failure as canonical: a
  4xx/5xx upstream response (and a 200 SSE stream that breaks mid-flight) is
  served to the client but not written to the cassette. With `--match-ignore`
  active, the match index now extends incrementally as the cassette grows so
  newly-recorded interactions become matchable without a restart.
  (`internal/recording/mode.go`, `Proxy.SkipRecordOnError`; CLI flags on
  `replay`.) Known follow-ons: the cassette is rewritten in full on every record
  (fine for `none`/short sessions, O(n²) for a long-lived `all` session) and
  `all` does not de-duplicate repeated requests.
- **Configurable replay matchers + miss diagnostics** (R-02) — two independent
  improvements to `mockagents replay`:
  - **`--match-ignore <field>`** (repeatable) makes matching ignore the named
    top-level request-body fields, so a request that differs from the recorded
    interaction only in `temperature`, `seed`, `stream`, `metadata` (or any field
    you name) still hits the cassette. Ignoring is **replay-time only** — the
    cassette on disk and each interaction's stored hash are unchanged. Exact-hash
    matching stays the default; the flag derives a separate "match key" (ignored
    fields stripped, then hashed) via a lazily-built secondary index, and
    sequenced playback (R-04) is preserved. (`internal/recording/matcher.go`;
    `Replay.Matcher`.)
  - **Structured miss diagnostics** — a 404 replay miss now returns a JSON body
    (`Content-Type: application/json`) with the request hash and a `nearest`
    block: the closest recorded interaction **on the same method+path**, scored by
    top-level field overlap, plus a field-level `diff` listing `changed` /
    `missing_in_request` / `extra_in_request` entries (grouped, alphabetical,
    bounded to 25 with values truncated to 200 bytes). A drifted prompt now names
    the field that changed instead of returning an opaque hash. The diff's notion
    of equality matches the matcher (float64 numbers, so `1` and `1.0` are equal),
    and the `Fallback` path is unchanged — diagnostics only fire when no
    `Fallback` is set. (`internal/recording/diagnostics.go`.)
- **Cassette redaction** (R-03) — `mockagents record` gains `--redact` and
  `--redact-pattern <regexp>` (repeatable; implies `--redact`) so secrets are
  masked **before** the interaction is written to the cassette, making recorded
  traffic safer to commit. Default masking covers common provider formats
  (`sk-*`, `key-*`, `Bearer` tokens, AWS `AKIA…`, GitHub `ghp_/github_pat_…`,
  Slack `xox[baprs]-…`, Google/Gemini `AIza…`, and JWTs); `--redact-pattern`
  adds caller-supplied regexps. Redaction is **structure-preserving** — it walks
  the JSON and rewrites string *values* only, so a pattern can never break the
  cassette's framing, rename a key, or corrupt an SSE frame, and large integers
  (token ids, timestamps) survive the round-trip exactly. The request **hash is
  computed from the original body before redaction**, so replay still matches an
  un-redacted request; the live response forwarded to the client is never
  touched. Coverage is best-effort — review a cassette before committing.
  (`internal/recording/redact.go`; `storage.SanitizeBody` now masks every
  occurrence and is idempotent.)
- **Sequenced cassette playback** (R-04) — when a cassette holds multiple
  interactions recorded for the same request hash, replay now serves them **in
  order** (the Nth identical request gets the Nth recorded response), repeating
  the last response once the sequence is exhausted. This makes a multi-turn
  agentic loop — which sends the same request shape each turn — replay the
  correct per-turn response. Single-interaction cassettes are unchanged; the
  on-disk format is unchanged. (`Cassette.LookupSequence` + a per-hash cursor on
  the `Replay` handler.)
- **Vision input parsing** (A-05) — the OpenAI Chat Completions and Anthropic
  Messages adapters now recognize image content parts (OpenAI `image_url`,
  including `data:` URLs; Anthropic `{type:image, source: base64|url}`). The
  image count is carried **out-of-band**, so an image-only turn is no longer
  rejected as an empty message and the flattened user text stays pure (regex
  matching, templates, and token counts are unaffected). A new `has_image`
  scenario match rule fires on image presence, and the request's image count is
  returned in the `X-Mockagents-Image-Count` response header for assertions.
  Example: `examples/vision-agent.yaml`. (Responses-API `input_image` and Gemini
  `inline_data` are noted follow-ons.)
- **Anthropic depth** (A-04) — three Messages-API additions for offline testing
  of cost-cache and thinking-trace handling: **`POST /v1/messages/count_tokens`**
  (returns `{"input_tokens":N}`, engine-free); **prompt-caching usage fields**
  `cache_creation_input_tokens` / `cache_read_input_tokens`, driven by
  `cache_control` markers — a first request bills creation and an identical
  repeat bills read (the fields are omitted when no marker is present, matching
  the SDK's Optional shape); and **extended-thinking blocks** — when thinking is
  enabled (the `thinking` param or an `anthropic-beta: …thinking…` header) the
  response leads with a deterministic `{"type":"thinking",…}` block and the
  thinking tokens count toward output. Non-streaming; the streaming variants are
  a noted follow-on.
- **Azure OpenAI URL routing** (A-06) — an `AzureOpenAI()` SDK client now runs
  unchanged against the mock. Adds the classic deployment surface
  (`POST /openai/deployments/{deployment}/chat/completions` and `/embeddings`,
  where the `{deployment}` path segment becomes the model when the body omits
  it) and the new unified surface (`/openai/v1/chat/completions`,
  `/openai/v1/embeddings`), both delegating to the existing OpenAI handlers. The
  `api-version` query parameter is accepted and ignored. Azure paths are wired
  into the billable/loggable classifier (logged + quota-counted like `/v1/*`),
  exempted in the auth-skip allowlist like the OpenAI routes they delegate to,
  and the tenancy layer now also reads the Azure `api-key` header — so an
  `AzureOpenAI()` client works in both single- and multi-tenant mode.
- **OpenAI Moderations API** (A-07) — a new `POST /v1/moderations` surface
  (omni-moderation shape) for testing guardrail pipelines offline. Returns
  `flagged` + the full set of 13 category booleans, `category_scores`, and
  `category_applied_input_types`, **deterministically**: a keyword→category map
  flags known-harmful phrases (with word-boundary matching, so "skill" doesn't
  trip "kill") at a high score while benign text stays low, over an FNV-seeded
  per-category baseline so scores are realistic and stable across runs. Accepts
  `input` as a string, string array, or content parts; one result per input.
  Zero-config (no agent definition); engine-free like `/v1/embeddings`. Free on
  the real API, so it is deliberately excluded from quota/cost accounting.
- **OpenAI structured outputs / `response_format`** (A-03) — Chat Completions
  now honors `response_format`. With `{type:"json_schema", json_schema:{schema,
  strict}}` the mock returns assistant `content` that is a JSON string
  **conforming to the supplied schema** (so an SDK `.parse()` — Pydantic / Zod —
  round-trips), synthesized deterministically from the schema when the scenario
  doesn't already supply valid JSON. Handles nested objects, arrays, `$ref`/
  `$defs` (incl. recursive), `anyOf`/`oneOf`/`allOf`, `enum`/`const`, nullable
  type arrays, and string `format`s, with depth + array + total-node budgets so
  a hostile/recursive schema can't blow up. `{type:"json_object"}` guarantees a
  JSON object. A planted refusal surfaces as `message.refusal` +
  `finish_reason:"content_filter"`. Example: `examples/structured-output-agent.yaml`.
- **OpenAI Embeddings API** (A-02) — a new `POST /v1/embeddings` surface
  returning **deterministic, L2-normalized vectors** seeded from a hash of
  (input, model, dimensions), so the same request always yields identical
  vectors offline. Matches the real wire shape (`object:"list"`,
  `data[].object:"embedding"`, input-only `usage`), supports `input` as a
  string / string array / token-id array(s), configurable `dimensions`
  (reduce-only cap to the model's native width), and `encoding_format`
  `float` (default) or `base64`. Zero-config — any embedding model name works
  without an agent definition. Also adds the three `text-embedding-*` models to
  the cost table and wires `/v1/embeddings` (and, fixing an A-01 gap,
  `/v1/responses`) into the billable-path classifier so both are logged and
  quota-counted.
- **OpenAI Responses API** (A-01) — a new `POST /v1/responses` surface, the
  default transport of the OpenAI Agents SDK. Supports the polymorphic `input`
  (bare string or typed item array incl. `function_call_output`), `instructions`,
  typed output items (`message` with `output_text`/`refusal` parts and
  `function_call` items), Responses-shaped `usage`, and request-setting echo
  (tools, tool_choice, text, reasoning, temperature, …). **Streaming** emits the
  full named-event ladder (`response.created` → `in_progress` →
  `output_item.added` → `content_part.added` → `output_text.delta`/`.done` →
  `content_part.done` → `output_item.done` → `completed`, plus
  `function_call_arguments.delta`/`.done`) with monotonic `sequence_number`.
  **Stateful** `previous_response_id` replays prior turns from a bounded
  in-memory store, so Agents-SDK tool loops work. Built-in tools
  (`web_search`/`file_search`/…) are accepted as stubs. Chaos errors render in
  the OpenAI error envelope; bodies are size-capped like the other adapters.
- **Scenario-pack templates** (FB-01) — `mockagents init --template <name>` /
  `--list-templates` scaffold a runnable project (agent + a matching TestSuite +
  README) from five curated, embedded packs: `basic`, `customer-support`, `rag`,
  `coding-agent`, `planner`. A docs gallery catalogs every example pack.
- **Hallucination fixtures** (FB-02) — a `hallucination` block on a scenario
  response (typed fault + ground truth) advertised via the
  `X-Mockagents-Hallucination` header, for testing a client's grounding guardrails.
- **Runtime agent write API** (FB-04) — `POST /api/v1/agents` (create),
  `PUT /api/v1/agents/{name}` (replace), `DELETE /api/v1/agents/{name}`: create,
  edit, and remove agents at runtime with no restart (YAML or JSON, validated,
  editor-gated, audited as `agent.created`/`agent.updated`/`agent.deleted`). Plus
  `mockagents add`/`rm` CLI and **Save/Delete in the GUI console** (FB-06) —
  completing the YAML + CLI + API + GUI quadfecta.
- **Failure / error catalog** (FB-03) — `chaos.errors.fail_first` (fail the first
  N requests then recover, for retry/backoff testing); **provider-accurate**
  injected error bodies + `Retry-After` for OpenAI/Anthropic/Gemini; named chaos
  **presets** (`server-down`, `rate-limited`, `access-denied`, `unauthorized`,
  `flaky`, `slow`); and **semantic** response faults (`finish_reason` override,
  `refusal`, malformed tool-call `raw_arguments`) — honored on streaming too.
- **Load-test target** (FB-05) — distribution-based stream timing
  (`ttft_p50_ms`/`ttft_p95_ms`/`itl_p50_ms`/`itl_p95_ms`, lognormal-sampled per
  request) plus k6 + Locust recipes and a "load-test your LLM app for free" guide.
- **GUI console redesign** — the Next.js web console was restyled end-to-end to
  the "MockAgents Console" design system: a `--sr-*` design-token foundation
  with a light/dark theme toggle (SSR-safe, no flash), a new grouped sidebar
  shell with breadcrumbs, and every surface (agent catalog, agent detail, logs,
  costs, audit, pipelines, editor, tenants/keys, account) rebuilt to the design.
  Icons render as JSX (no `dangerouslySetInnerHTML`). (§2.55)
- **Homelab deployment scripts** — a `homelabsetup/` suite that provisions a K3s
  cluster (`bootstrap-homelab.sh`: K3s + MetalLB + an in-cluster registry +
  containerd mirror) and deploys MockAgents via the bundled Helm chart
  (`deploy-homelab.sh`: build/push an immutable `build-<ts>` image, render
  `examples/` into a ConfigMap, `helm upgrade --install` with a Traefik ingress
  on `mockagents.local`). Includes `fresh-deploy`, `stop`/`restart` (pause/resume
  via replica annotations), and `cleanup` lifecycle scripts plus a
  `DEPLOY_MOCKAGENTS.md` guide. Supports `--multi-tenant` (captures the bootstrap
  admin key) and `--persist` (PVC-backed SQLite log).

### Changed
- Documentation refresh: `CHANGELOG.md` rebuilt to cover v0.1–v0.3,
  `docs/architecture-diagrams.md` and `docs/sequence-diagrams.md` updated from
  the CLI-only-MVP baseline to the current control-plane architecture, and
  `README.md` RBAC table corrected for the `platform` role.

### Security
- **Bounded request-body decoding** — the OpenAI/Anthropic/Gemini adapter routes
  now cap each decoded request body at 10 MiB (`http.MaxBytesReader`) instead of
  draining it into an unbounded pooled-buffer allocation. An oversized body is
  rejected with `413 Request Entity Too Large` in the provider's own error
  envelope. Closes an unbounded-allocation DoS on every adapter route.

### Fixed
- **License detection** — `LICENSE` now carries the full verbatim Apache-2.0
  text (the previous truncated header with an embedded copyright line made
  GitHub report `NOASSERTION`); the project copyright notice moved to a new
  `NOTICE` file.

---

## [v0.3.0] — Control plane, MCP duplex, SDK parity

### Added
- **Multi-tenant control plane GUI** — cookie-based admin auth (`/login`),
  tenant CRUD, and per-tenant API-key management (mint, role change, rotate)
  in the web console. (§2.32)
- **MCP v0.3 bidirectional transport** — server-initiated `sampling/createMessage`
  and `roots/list` flow over an SSE duplex channel: clients subscribe to
  `GET /mcp/events` and POST replies to `POST /mcp/response`. In-process
  primitives `Server.SendRequest` / `Sample` / `ListRoots`; `POST /mcp/sample`
  and `/mcp/roots` admin triggers for black-box tests. (§2.33)
- **Real-time log feed over SSE** — `GET /api/v1/logs/stream` plus a same-origin
  GUI proxy; new interaction rows appear sub-second after the SQLite write.
  (§2.34)
- **Schema-aware config editor** — `POST /api/v1/config/validate` and a GUI
  `/editor` running the *same* validator as `mockagents validate` (no
  client-side schema duplication). (§2.35)
- **Pipeline DAG viewer + management API** — `GET /api/v1/pipelines[/{name}]`
  and a read-only SVG DAG view in the console. (§2.36)
- **API-key rotation** — `POST /api/v1/keys/{id}/rotate` regenerates a secret in
  place (stable id/name/role/tenant), flushes the auth cache, and emits an
  `api_key.rotated` audit event with old + new prefixes. (§2.37)
- **Self-service key rotation + burn** — `POST /api/v1/keys/me/rotate` lets any
  authenticated operator rotate their own key; `POST /api/v1/keys/me/burn`
  rotates without returning the new plaintext (emergency response to a
  compromised browser session). GUI `/account` surface. (§2.47, §2.50)
- **Bulk + selective tenant-key rotation** — `POST /api/v1/tenants/{id}/keys/rotate`
  rotates every key in a tenant transactionally; `?except=self` spares the
  caller's own key so an admin can't lock themselves out. (§2.49, §2.51)
- **MCP bidirectional helpers in all three SDKs** — `McpClient` / `McpEvent` /
  `McpEventStream` with identical surfaces in Python, TypeScript, and Go.
  (§2.39, §2.40, §2.41)
- **Go SDK streaming + in-process engine** — `ChatStream` / `MessageStream` /
  `IterStream` and `NewInProcessClient`, which runs an engine + `httptest.Server`
  inline so Go tests skip the subprocess. (§2.31)
- **Multi-kind validation** — `Pipeline`, `TestSuite`, and `MCPServer` documents
  validate under `mockagents validate`, including pipeline graph checks (cycle +
  unreachable-node detection) and a second cross-document pass that resolves
  every agent/target/node reference across a directory. (§2.38, §2.42, §2.43,
  §2.45, §2.46)
- **Aggregate SSE stream metrics** — admin-gated `GET /api/v1/logs/stream/metrics`
  snapshot of every subscriber's drop count and buffer utilization; the GUI
  surfaces backpressure as a sticky badge. (§2.44, §2.48)

### Changed
- **`platform` super-admin role** — RBAC is now ordered
  `viewer < editor < admin < platform`. Managing the tenant *collection*
  (`GET/POST /api/v1/tenants`, `DELETE /tenants/{id}`) requires `platform`,
  which is minted only by the CLI bootstrap; the management API refuses to
  assign it, so a per-tenant admin cannot self-escalate. (§2.53)
- **Localhost bind by default** — `mockagents start` binds `127.0.0.1`;
  container/remote deployments opt in with `--host 0.0.0.0` /
  `MOCKAGENTS_HOST`. (§2.52)
- **Tenant scope derives from the API-key principal**, not the spoofable
  `X-Mockagents-Tenant` header; `/v1/models` and logs/costs/streams are
  tenant-scoped. (§2.52)

### Security
- **Two-package multi-pass security review hardening** — fixed a cross-tenant
  API-key IDOR (a tenant admin could rotate/delete/promote another tenant's
  key), unified every management route behind a single role-floor table +
  `mountManaged` chokepoint that panics on an un-floored route, repaired
  silently-unmounted live-feed routes + SSE flush, made auth fail closed, and
  added body-size caps, uniform error envelopes, and YAML-alias-bomb bounds.
  Each fix is neuter-verified. (§2.53)
- **GUI security hardening** — `Secure`/`SameSite=Strict` HttpOnly cookie,
  one-time key plaintext via a server-side flash store (never URLs), same-origin
  guards on proxy routes, and a CSP + security-header set. (`docs/SECURITY-REVIEW-GUI.md`)
- **Privacy & retention controls** — `MOCKAGENTS_LOG_BODIES`
  (`full`|`sanitized`|`none`) gates response-body capture and
  `MOCKAGENTS_LOG_MAX_ROWS` bounds the interaction table.

### Performance
- **Hot-path optimizations** — O(1) tenant→model index replacing a per-request
  O(n) scan, skipping the no-op tracing wrapper, coarsened auth `last_used`
  writes, a pooled response encoder, memoized match lowering, and single-copy
  body capture. The [benchmark report](docs/benchmarks/latest.md) records
  the baseline for these operations.
- **`govulncheck` remediation** — `toolchain go1.26.4` + `golang.org/x/net`
  upgrade clear all reachable stdlib/net vulnerabilities.

---

## [v0.2.0] — Performance, streaming parity, observability surfaces

### Added
- **TypeScript and Python SDK streaming parity** — `chatStream`/`messageStream`/
  `iterStream` (TS) and `message_stream`/`iter_stream` (Py) plus `StreamChunk`.
- **GUI v0.2 surfaces** — cost dashboard, audit log viewer, per-row log detail,
  and the first live feed.
- **MCP v0.2** — `completion/complete`, `logging/setLevel`, and a server-emitted
  notification queue with an admin notify endpoint.
- **Tenant-scoped agent isolation** — `metadata.tenant_id`, engine tenant
  context (`engine.WithTenantID` / `TenantIDFromContext`), registry `*ForTenant`
  visibility methods, and the opt-in `X-Mockagents-Tenant` header.
- **Cost estimation** — per-model price table (`internal/pricing`), `cost_usd`
  log annotation, and `GET /api/v1/costs`; `MOCKAGENTS_PRICING` loads overrides.
- **Audit logging** — append-only SQLite log of control-plane mutations with
  `GET /api/v1/audit`, including `auth.denied` and role-change events.
- **Streaming cassette capture** — record/replay now tees and replays SSE
  streams.
- **Helm chart v0.2** — opt-in HPA, PodDisruptionBudget, NetworkPolicy, and
  ServiceMonitor.

### Performance
- **v0.2 perf workstream** — pooled JSON decode buffers (-39 % B/op vs
  `json.NewDecoder`), a bounded async log-worker pool (replacing unbounded
  goroutine fan-out), a TTL auth cache that skips bcrypt on repeat resolutions
  (~36 ms cold → sub-µs hot), SQLite multi-conn pool (`MaxOpenConns=8` +
  `synchronous=NORMAL`), session history pre-sizing, tracer NoOp bypass, and
  pooled template/response buffers. Hot path moved -10 % to -24 %.

---

## [v0.1.0] — Foundation MVP

### Added
- **Agent definitions** — declarative `mockagents/v1` YAML with JSON-schema
  validation (`schema/mockagents-v1-agent.json`).
- **Mock engine** — scenario matching (`content_contains`, `content_regex`,
  `turn_number`, `default`), 15+ template functions (`{{ uuid }}`,
  `{{ random_int }}`, `{{ fake_name }}`, …), and conversation state management.
- **Tool-call simulation** — match-based tool responses, error injection,
  parameter validation, and parallel processing.
- **Protocol adapters** — wire-compatible OpenAI Chat Completions
  (`/v1/chat/completions`) and Anthropic Messages (`/v1/messages`), each with
  non-streaming and SSE-streaming modes.
- **HTTP server** — `net/http` multi-agent routing, middleware (auth, logging,
  CORS), graceful shutdown, fsnotify hot reload (`--watch`), and a management
  API.
- **Multi-agent pipelines** (`kind: Pipeline`) — sequential, parallel, and graph
  topologies with substring-matched conditional edges.
- **TestSuite runner** (`kind: TestSuite`) — declarative cases with
  `tool_call` / `response_contains` / `scenario_matched` / `latency_ms_lt`
  assertions; `mockagents test` emits text/JSON/JUnit.
- **Chaos engineering** — per-agent `latency`, `errors`, and `rate_limit`
  injection, evaluated before tool resolution.
- **Record & playback** — proxy a real upstream once (`mockagents record`),
  replay offline forever (`mockagents replay`); cassettes are JSON-lines.
- **Mock MCP server** (`kind: MCPServer`) — JSON-RPC 2.0 over HTTP + stdio
  (`mockagents mcp`).
- **Contract testing** — `mockagents contract extract | diff` classifies changes
  as breaking / additive / info for CI.
- **OpenTelemetry tracing** — opt-in OTLP/HTTP exporter, no-op (zero overhead)
  by default.
- **SDKs** — Python (`MockAgentServer`, `MockAgentClient`, `expect()` assertions,
  LangChain/LangGraph/CrewAI adapters), TypeScript, and Go.
- **Multi-tenant auth + RBAC** (opt-in `MOCKAGENTS_MULTI_TENANT=1`) — bcrypt API
  keys, `viewer`/`editor`/`admin` roles, and a bootstrap admin key.
- **Web console v0.1** (Next.js 15) — agent catalog and interaction-log views.
- **Interaction logging** — pure-Go SQLite (`modernc.org/sqlite`, no cgo) with a
  query API and `mockagents logs`.
- **Packaging** — single static binary, multi-stage Docker image,
  docker-compose, Helm chart v0.1, and GitHub Actions / GitLab CI templates.

### Protocol support
- OpenAI Chat Completions API (non-streaming + SSE streaming)
- Anthropic Messages API (non-streaming + SSE streaming)
- Model Context Protocol (JSON-RPC 2.0, HTTP + stdio)

### CLI commands
- `init`, `start`, `validate`, `logs`, `test`, `record`, `replay`, `mcp`,
  `contract`

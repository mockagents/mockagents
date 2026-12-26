# CLI Reference

## Global Flags

| Flag | Default | Description |
|------|---------|-------------|
| `--agents-dir` | `./agents` | Directory containing agent definition files |
| `--log-level` | `info` | Log level: debug, info, warn, error |
| `--no-color` | `false` | Disable colored output |
| `--version`, `-v` | | Print the version and exit (top level only; there is no `version` subcommand) |
| `--help`, `-h` | | Help for any command |

Environment variables: `MOCKAGENTS_AGENTS_DIR`, `MOCKAGENTS_LOG_LEVEL`,
`NO_COLOR`.

Unless a command below says otherwise, it exits `0` on success and `2` on any
error, with the message on stderr. `validate`, `test` and `contract diff` use `1`
for "it ran, and the answer is no".

---

## `mockagents init`

Scaffold a new MockAgents project.

```bash
mockagents init [project-name] [flags]
```

**Flags:**

| Flag | Short | Default | Description |
|------|-------|---------|-------------|
| `--force` | | `false` | Overwrite the files the scaffold writes. Files another template wrote are removed only if unedited; your own files are never touched |
| `--template` | `-t` | `basic` | Starter pack to scaffold (see `--list-templates`) |
| `--list-templates` | | `false` | List available starter packs and exit |

Available templates: `basic`, `customer-support`, `rag`, `coding-agent`,
`planner` — each ships an agent plus a passing TestSuite
(see [Scenario Packs](scenario-packs.md#scaffold-a-starter-pack)).

**Examples:**

```bash
# Create new project directory
mockagents init my-project

# Scaffold in current directory
mockagents init .

# Start from a curated pack
mockagents init my-bot --template customer-support

# Overwrite existing files
mockagents init my-project --force
```

**Created Files:**

| File | Description |
|------|-------------|
| `.mockagents.yaml` | Record of the suggested settings. No command reads it: configure with flags or environment variables |
| `agents/example-agent.yaml` | Sample agent definition |
| `tests/example-test.yaml` | Sample test scenario |
| `README.md` | Project readme with next steps |

The agent and test file names depend on the template; `customer-support`, for
example, writes `agents/support-agent.yaml` and `tests/support-suite.yaml`.
Without `--force`, `init` stops at the first file that already exists.

---

## `mockagents start`

Start the mock agent HTTP server.

```bash
mockagents start [flags]
```

**Flags:**

| Flag | Short | Default | Description |
|------|-------|---------|-------------|
| `--host` | | `127.0.0.1` | HTTP server bind address |
| `--port` | `-p` | `8080` | HTTP server port |
| `--json-logs` | | `false` | Output logs in JSON format |
| `--watch` | `-w` | `false` | Auto-reload agent YAML files on change (fsnotify). Agents only, and only files directly in the agents directory |
| `--chaos-rate` | | | Lowest-precedence server-wide chaos rate, `0.0`-`1.0` (see [Chaos](chaos.md)) |
| `--chaos-seed` | | | Server-wide deterministic chaos seed |
| `--chaos-off` | | `false` | Set the inherited server-wide chaos rate to zero |
| `--cors-origins` | | | Comma-separated browser origins allowed by CORS. Empty means any origin in single-tenant mode and only the loopback console origins in multi-tenant mode |
| `--engine-endpoint` | | `false` | Mount the generic `POST /v1/engines/process` test endpoint. It is unauthenticated and unmetered |

Environment variables: `MOCKAGENTS_HOST`, `MOCKAGENTS_PORT`,
`MOCKAGENTS_CHAOS_RATE`, `MOCKAGENTS_CHAOS_SEED`, `MOCKAGENTS_CHAOS_OFF`,
`MOCKAGENTS_CORS_ORIGINS`, `MOCKAGENTS_ENGINE_ENDPOINT`. A flag wins over its
variable. The [configuration reference](../reference/configuration.md) lists
every variable the server reads.

`start` loads agents recursively from `--agents-dir`. An invalid definition is
logged and skipped; if none is valid, it exits `2`.

If you name no agents directory and `./agents` does not exist, `start` serves one
built-in example agent (model `gpt-4o`) and logs a warning. Agents you create
then are kept in memory only. Run `mockagents init` to scaffold a project. A
directory that you name, or that exists but holds no agents, is an error, and
`--watch` always needs a directory.

State & logging knobs:

| Variable | Default | What it does |
|----------|---------|--------------|
| `MOCKAGENTS_DATA_DIR` | working directory | Relocates the on-disk state (`.mockagents.db` interaction log, `.mockagents-audit.db` audit trail, `.mockagents-tenancy.db`) to any writable directory (auto-created). Use when the working directory is read-only. An unwritable path degrades to a WARN — logging off, server still serving — except in multi-tenant mode, where it stops startup because the tenancy store lives there. The Docker image runs from the `/data` volume, so state persists across container restarts without this. |
| `MOCKAGENTS_LOG_BODIES` | `full` | Interaction-log body capture: `full` \| `sanitized` \| `none`. |
| `MOCKAGENTS_LOG_MAX_ROWS` | `0` (unlimited) | Bounds the interaction-log table via a background pruner. |

Strictness knobs:

| Variable | Values | Default | What it gates |
|----------|--------|---------|---------------|
| `MOCKAGENTS_STRICT_TOOLS` | `off` / `warn` / `strict` | `off` | Fleet default for the strict-tools family: round-trip tool id validation, `tool_choice` required/named forcing (+ parallel cap), and `strict:true` schema validation. Per-agent `spec.behavior.strict_tools` overrides it. `warn` sets the `X-Mockagents-Strict-Violation` header instead of failing. `1` and `true` also mean `strict`; an unrecognized value means `off`, without an error. |
| `MOCKAGENTS_REALTIME_STRICT` | `1` / `true` | off | GA-strict `session.update` field validation on the Realtime WebSocket surface (`unknown_parameter` errors with param paths). |

**Examples:**

```bash
# Start with defaults
mockagents start

# Custom port and debug logging
mockagents start --port 9090 --log-level debug

# Listen on all interfaces for a container or remote test host
mockagents start --host 0.0.0.0

# JSON logs for CI
mockagents start --json-logs --log-level warn
```

**Endpoints registered** (protocol surface):

| Method | Path | Description |
|--------|------|-------------|
| `POST` | `/v1/chat/completions` | OpenAI Chat Completions |
| `POST` | `/v1/responses` | OpenAI Responses API |
| `POST`/`GET`/`DELETE` | `/v1/conversations[/{id}[/items…]]` | OpenAI Conversations API |
| `POST` | `/v1/embeddings` | OpenAI Embeddings |
| `POST` | `/v1/moderations` | OpenAI Moderations |
| `POST`/`GET` | `/v1/files…`, `/v1/batches…` | OpenAI Files + Batch API |
| `GET` | `/v1/realtime` | OpenAI Realtime (WebSocket) — see the [Realtime guide](realtime.md) |
| `POST` | `/v1/realtime/client_secrets`, `/v1/realtime/sessions` | Realtime ephemeral keys |
| `POST` | `/openai/deployments/{deployment}/…`, `/openai/v1/…` | Azure OpenAI URL shapes |
| `POST` | `/v1/messages` | Anthropic Messages |
| `POST` | `/v1/messages/count_tokens` | Anthropic token counting |
| `POST`/`GET` | `/v1/messages/batches…` | Anthropic Message Batches |
| `POST` | `/v1/models/{model}:generateContent`, `:streamGenerateContent`, `:countTokens`, and the same under `/v1beta` | Google Gemini |
| `POST` | `/api/chat` | Ollama native chat (JSON or default NDJSON stream) |
| `POST` | `/model/{modelId}/converse` | Amazon Bedrock Converse |
| `POST` | `/model/{modelId}/converse-stream` | Amazon Bedrock ConverseStream (AWS EventStream frames) |
| `GET` | `/v1/models` | List models |
| `POST` | `/v2/rerank` | Cohere Rerank — see [Search and rerank](search-rerank.md) |
| `POST` | `/search` | Tavily Search — see [Search and rerank](search-rerank.md) |
| `GET`/`PUT`/`DELETE` | `/collections/{collection}` | Qdrant collections — see [Vector databases](vector-mock.md) |
| `PUT`/`POST` | `/collections/{collection}/points`, `…/points/search`, `…/points/delete` | Qdrant points |
| `POST`/`GET` | `/pinecone/{index}/query`, `…/vectors/upsert`, `…/vectors/fetch`, `…/vectors/delete`, `…/describe_index_stats` | Pinecone |
| `POST`/`GET` | `/api/v2/heartbeat`, `/api/v2/tenants/{tenant}/databases/{database}/collections…` | Chroma |
| `POST` | `/v1/engines/process` | Generic engine endpoint, only with `--engine-endpoint` |

Plus the management API under `/api/v1/` (health, ready, identity, agents CRUD,
logs + SSE stream, costs, audit, pipelines, config validation,
tenants/keys/quota), `GET /metrics`, and the `/auth/*` SSO routes when OIDC is
configured — see the [Management API guide](management-api.md).

---

## `mockagents validate`

Validate agent definition files.

```bash
mockagents validate [file|directory...] [flags]
```

**Flags:**

| Flag | Default | Description |
|------|---------|-------------|
| `--format` | `text` | Output format: `text` or `json` (anything else is a usage error) |
| `--strict` | `false` | Treat warnings as errors |
| `--allow-empty` | `false` | Succeed when no documents are found |

**Exit Codes:**

| Code | Meaning |
|------|---------|
| 0 | All definitions valid |
| 1 | Validation or load errors found, or no documents found (without `--allow-empty`) |
| 2 | A path does not exist, or a flag is invalid |

Validation is strict: an unknown or misspelled key is an error that names the
line and suggests the closest known field, and a file may hold only one YAML
document (a second `---` document is an error). A test-suite assertion may set only
the [fields its type uses](test-suites.md#assertions). Duplicate names are reported
for every kind, not just agents.

`--format json` writes exactly one JSON document to stdout and nothing else:

```json
{"valid": true, "files": 1, "errors": [], "load_errors": [], "warnings": []}
```

**Examples:**

```bash
# Validate default agents directory
mockagents validate

# Validate specific files
mockagents validate agents/my-agent.yaml

# JSON output for CI
mockagents validate --format json
```

---

## `mockagents add` / `mockagents rm`

Manage agents on a **running** server over its write API — no restart.
`add` sends an agent definition file (`POST /api/v1/agents`); `--replace` upserts
it instead (`PUT /api/v1/agents/{name}`). `rm` deletes by name.

```
mockagents add <file> [--replace] [--server URL] [--api-key KEY]
mockagents rm  <name>  [--yes | --keep-file] [--server URL] [--api-key KEY]
```

| Flag | Default | Description |
|------|---------|-------------|
| `--server`  | `$MOCKAGENTS_SERVER` or `http://localhost:8080` | Base URL of the running server |
| `--api-key` | `$MOCKAGENTS_API_KEY` | API key (editor+) for multi-tenant servers |
| `--replace` | `false` | Upsert via PUT instead of failing on a name conflict (`add` only) |
| `--yes`, `-y` | `false` | Delete the agent's source file without asking (`rm` only) |
| `--keep-file` | `false` | Unregister the agent but leave its source file on disk (`rm` only) |

```bash
# Hot-add a new agent (fails if it already exists)
mockagents add agents/my-agent.yaml

# Create-or-replace
mockagents add agents/my-agent.yaml --replace

# Against a remote, authenticated server
mockagents add agents/my-agent.yaml --server https://mock.example.com --api-key mak_...

# Delete it again, including the file it was loaded from
mockagents rm my-agent --yes

# Stop serving it but keep the file
mockagents rm my-agent --keep-file
```

`rm` deletes the file the agent was loaded from, even a hand-written one, so it
asks for confirmation on a terminal and refuses without `--yes` otherwise.

The file is validated server-side with the same rules as `mockagents validate`;
a rejected write prints the server's error and exits `2`, as does an unreachable
server. The agent is owned by the API key's tenant, and `rm` finds only agents
that tenant owns.

---

## `mockagents logs`

Query interaction logs.

```bash
mockagents logs [flags]
```

**Flags:**

| Flag | Default | Description |
|------|---------|-------------|
| `--agent` | | Filter by agent name |
| `--session` | | Filter by session ID |
| `--since` | | Show logs from duration ago (e.g., `1h`, `30m`) |
| `--limit` | `50` | Maximum results |
| `--output` | `table` | Output format: `table` or `json`. Any other value is a usage error (exit 2) |
| `--db` | `$MOCKAGENTS_DATA_DIR/.mockagents.db`, else `./.mockagents.db` | SQLite database path. A missing database is an error, never created |

**Examples:**

```bash
# Show recent logs
mockagents logs

# Filter by agent
mockagents logs --agent customer-support-agent --limit 20

# JSON output
mockagents logs --output json --since 1h
```

`logs` reads the database file directly, so it works with the server stopped and
shows every tenant's rows.

---

## `mockagents test`

Run `kind: TestSuite` files against agents or pipelines.

```bash
mockagents test [file|directory...] [flags]
```

**Flags:**

| Flag | Default | Description |
|------|---------|-------------|
| `--format` | `text` | Output format: `text`, `json`, or `junit` (JUnit XML on stdout) |
| `--suites-dir` | | Directory containing TestSuite files (defaults to `--agents-dir`) |

Assertions include `tool_call`, `tool_call_args` (nested dotted-path argument
match), `no_tool_call`, `tool_error` (a simulated tool returned an error),
`handles_tool_error` (the agent recovered from one), `response_contains`,
`response_matches` (regex), `scenario_matched`, `refusal`, `latency_ms_lt`,
`tool_call_count` (every call, or only the calls to `tool`),
`tool_call_sequence`, and `node_sequence` (pipeline targets).
`--format junit` writes a Jenkins-compatible report for CI.

```bash
mockagents test tests/ --format junit > report.xml
```

Glob patterns are expanded by the command itself, so they behave identically
in shells that don't expand them (Windows, `docker run` args). In zsh, quote
the pattern so the shell doesn't fail on it before the command runs:

```bash
mockagents test 'tests/*.yaml'     # quoted → mockagents expands it
```

Matches run in sorted filename order; an unmatched pattern is an error
(exit 2), never a silent zero-suite run.

**Exit Codes:**

| Code | Meaning |
|------|---------|
| 0 | Every case passed |
| 1 | At least one case failed |
| 2 | Nothing was run: no suites found, a bad flag, or an invalid file |

`test` is stricter than `start`: one invalid definition anywhere in
`--agents-dir` fails the run instead of being skipped.

---

## `mockagents record` / `mockagents replay`

Run one mode at a time. Stop it with Ctrl+C before reusing the port. Recording
contacts a real upstream and can incur charges. See [record and replay](record-replay.md) for safe cassette handling.

Capture real upstream traffic once, then serve it offline.

```bash
# Use synthetic inputs and inspect the redacted file before sharing.
mkdir -p fixtures
mockagents record --upstream https://api.openai.com \
  --cassette fixtures/gpt4o.jsonl --api-key "$OPENAI_API_KEY" --redact

# Replay the cassette over the mock endpoints (no upstream, no keys)
mockagents replay --cassette fixtures/gpt4o.jsonl

# Ignore replay-time sampling fields when matching (repeatable)
mockagents replay --cassette fixtures/gpt4o.jsonl \
  --match-ignore temperature --match-ignore seed

# Record on miss: replay what's recorded, fetch+record anything new
mockagents replay --cassette fixtures/gpt4o.jsonl \
  --record-mode new_episodes --upstream https://api.openai.com \
  --api-key "$OPENAI_API_KEY" --redact

# CI: fail loudly if anything is missing from the cassette
mockagents replay --cassette fixtures/gpt4o.jsonl --strict
```

Both serve `/v1/chat/completions`, `/v1/messages`, `/v1/responses`,
`/v1/embeddings`, `/v1/moderations` and `GET /healthz`; any other path is `404`.

**Flags:**

| Flag | Command | Default | Description |
|------|---------|---------|-------------|
| `--cassette` | both | `cassette.jsonl` | Cassette file to write or load |
| `--port` / `-p` | both | `8080` | Port to listen on |
| `--bind` | both | `127.0.0.1` | Interface to bind. Anyone who can reach an exposed proxy spends your `--api-key` |
| `--upstream` | both | | Upstream base URL. Required by `record` and by the recording modes |
| `--api-key` | both | | Key to forward upstream; overrides the client's `Authorization` header |
| `--redact` | both | `false` | Mask common secret formats in recorded bodies |
| `--redact-pattern` | both | | Extra regexp to mask (repeatable; implies `--redact`) |
| `--match-ignore` | `replay` | | Top-level request field to ignore when matching (repeatable) |
| `--record-mode` | `replay` | `none` | `none`, `new_episodes`, `once` or `all` |
| `--strict` | `replay` | `false` | Answer misses with `503` and refuse any upstream or recording flag |

`--record-mode` is one of `none` (default, replay only), `new_episodes` (record
on miss), `once` (record only if the cassette is empty/new, else replay), or
`all` (always forward + record). The recording modes require `--upstream`
(`once` only while the cassette is empty) and
reuse `--api-key` / `--redact` / `--redact-pattern` from `mockagents record`.
With `none`, a missing or empty cassette is an error rather than a server that
answers nothing. `new_episodes` and `once` never cache a 4xx/5xx or a broken
stream; `record` and `all` capture whatever the upstream sent, errors included.

`--match-ignore <field>` makes matching ignore the named top-level request-body
fields (replay-time only; the cassette is unchanged). A replay miss returns a
JSON `404` (`503` with `--strict`) with the request hash and a `nearest` block — the closest recorded
interaction on the same method+path plus a field-level diff — so a drifted
prompt names what changed instead of returning an opaque hash.

Provider keys stay on your machine — they are never written to the cassette.
SSE streams are captured and replayed.

Add `--redact` to mask common secret formats (`sk-*`, `key-*`, `Bearer`, AWS,
GitHub, Slack, Google keys, JWTs) inside recorded **bodies** before they are
written, and `--redact-pattern <regexp>` (repeatable; implies `--redact`) for
your own formats. Redaction rewrites JSON string values only, so it never breaks
the cassette, and an identical request still matches its redacted recording. The
exception is `--match-ignore`: it compares against the stored body, so a request
whose own text was masked matches only when it is identical to the original. See
the [record/replay guide](record-replay.md).

---

## `mockagents drift`

Compare scrubbed SDK, live-provider, and MockAgents JSON response shapes without
making a network request:

```bash
mockagents drift --operation cohere.rerank \
  --adapter internal/adapter/cohere_rerank.go \
  --sdk sdk.json --provider provider.json --mock mock.json \
  --format json --output drift-report.json
```

Critical missing fields, type changes, or nullability changes exit `2`, the same
code as a usage error, so read the report to tell them apart. Provider-only
additions warn and exit `0`. See [Provider drift detection](provider-drift.md).

**Flags:**

| Flag | Default | Description |
|------|---------|-------------|
| `--operation` | | Operation label, for example `openai.chat.completions` (required without `--baseline`) |
| `--sdk`, `--provider`, `--mock` | | The three JSON artifacts to compare (all required without `--baseline`) |
| `--adapter` | | Adapter source file named in the report |
| `--{sdk,provider,mock}-headers` | | Header artifacts. Give all three or none |
| `--{sdk,provider,mock}-enums` | | Enum inventories. Give all three or none |
| `--{sdk,provider,mock}-events` | | Stream event sequences. Give all three or none |
| `--{sdk,provider,mock}-errors` | | Error contracts. Give all three or none |
| `--baseline` | | Run every comparison in a versioned manifest instead; cannot be combined with the artifact flags |
| `--exceptions` | | JSON file of owner-approved, expiring exceptions |
| `--ignore-path` | | Volatile JSON path to exclude, with its descendants (repeatable) |
| `--format` | `markdown` | `markdown`, `json`, `sarif` or `junit` |
| `--output` / `-o` | stdout | Write the report to a file |

---

## `mockagents convert aimock`

Convert an AIMock JSON fixture file into a validated MockAgents Agent YAML file.

```bash
mockagents convert aimock fixtures/chat.json -o agents/chat.yaml --name chat
mockagents validate agents/chat.yaml
```

| Flag | Default | Description |
|------|---------|-------------|
| `--output` / `-o` | `aimock-agent.yaml` | Output path, or `-` for stdout |
| `--name` | input filename | MockAgents agent name |
| `--protocol` | `openai-chat-completions` | Target wire protocol |
| `--model` | `mock-agent` | Model reported by the agent |
| `--force` | `false` | Overwrite an existing output file |

The converter preserves string `userMessage` and integer `turnIndex` matchers,
text/refusal responses, and tool calls. It prints and skips AIMock-only matchers
instead of silently turning them into broad catch-all scenarios. See the
[AIMock migration guide](migrate-aimock.md) for the compatibility table.

---

## `mockagents import`

Convert recordings from other tools into a MockAgents cassette.

```bash
# vcrpy YAML cassette → MockAgents cassette
mockagents import vcr fixtures/openai.yaml -o cassette.jsonl
mockagents import vcr fixtures/openai.yaml --all   # include non-LLM interactions

# OpenAI stored-completions JSONL → MockAgents cassette
mockagents import openai-stored-completions export.jsonl -o cassette.jsonl
```

| Flag | Default | Applies to | Description |
|------|---------|-----------|-------------|
| `--cassette` / `-o` | `cassette.jsonl` | both | Output cassette path |
| `--all` | `false` | `vcr` | Import every interaction, not just POSTs to known LLM paths |
| `--redact` | `false` | both | Mask common secret formats in imported bodies |
| `--redact-pattern` | | both | Extra regexp to mask (repeatable; implies `--redact`) |

`import vcr` decodes base64/gzip bodies and parsed-JSON request bodies, drops
credential-bearing headers, and skips anything it can't import with a printed
reason. Secrets embedded in request/response **bodies** are kept unless you pass
`--redact`, which is best-effort — review before committing either way.

---

## `mockagents mcp`

Serve a `kind: MCPServer` definition over HTTP or stdio — see the
[MCP guide](mcp.md).

```bash
mockagents mcp --transport http --port 8081 --agents-dir examples
mockagents mcp --transport stdio --agents-dir examples --server weather-mcp
mockagents mcp --manage --agents-dir ./agents   # agent-management tools over MCP
```

**Flags:**

| Flag | Short | Default | Description |
|------|-------|---------|-------------|
| `--transport` | | `http` | Transport: `http` or `stdio` |
| `--port` | `-p` | `8081` | HTTP port (`--transport=http`) |
| `--bind` | | `127.0.0.1` | Interface to bind (`0.0.0.0` to expose) |
| `--server` | | | MCPServer to serve (required when multiple are loaded) |
| `--manage` | | `false` | Also expose agent-management tools (`list_agents`, `get_agent`, `validate_agent`, `create_agent`, `put_agent`, `delete_agent`) backed by the write API |
| `--allow-remote-manage` | | `false` | Permit `--manage` on a non-loopback `--bind`. The management tools have no authentication, so without this flag that combination is refused |

The HTTP transport binds `127.0.0.1` by default, per the MCP spec's guidance
for local servers. Pass `--bind 0.0.0.0` to expose it beyond the host — e.g.
when running inside a container whose port is mapped out.

The MCP endpoint is `/mcp`; `GET /healthz` is a plain liveness check.

---

## `mockagents a2a`

Serve a `kind: A2AServer` definition (Agent2Agent protocol) — see the
[A2A guide](a2a.md).

```bash
mockagents a2a --agents-dir examples --server weather-a2a
```

**Flags:**

| Flag | Short | Default | Description |
|------|-------|---------|-------------|
| `--port` | `-p` | `8083` | HTTP port |
| `--bind` | | `127.0.0.1` | Interface to bind (`0.0.0.0` to expose) |
| `--server` | | | A2AServer to serve (required when multiple are loaded) |
| `--max-tasks` | | `10000` | Maximum retained A2A tasks |
| `--max-task-bytes` | | `67108864` | Maximum bytes retained across A2A tasks |
| `--max-task-history` | | `256` | Maximum retained messages per task |
| `--task-ttl` | | `30m` | How long a task is kept after its last update, whether it finished or went idle |

The server binds `127.0.0.1` by default, like `mcp`, `record` and `replay`.
Pass `--bind 0.0.0.0` to expose it beyond the host — e.g. when running inside
a container whose port is mapped out.

Serves the Agent Card at `/.well-known/agent-card.json` (and the legacy
`/.well-known/agent.json` alias) and JSON-RPC (`message/send`,
`message/stream`, `tasks/get`, `tasks/cancel`) on `POST /`, plus `GET /healthz`.

---

## `mockagents contract`

Extract an agent's consumer-visible contract or diff two contracts in CI.

```bash
mkdir -p contracts
mockagents contract extract agents/support.yaml -o contracts/support.json
mockagents contract diff contracts/support.json agents/support.yaml
```

`diff` exits non-zero on breaking changes (removed tool/scenario, tightened
`required`, changed schema, disabled streaming).

**Flags:**

| Command | Flag | Default | Description |
|---------|------|---------|-------------|
| `extract` | `--output` / `-o` | stdout | Write the contract JSON to this file |
| `diff` | `--format` | `text` | Output format: `text` or `json`. Any other value is a usage error (exit 2) |

`diff` exits 0 when there are no breaking changes, 1 when there are, and 2 for
a usage or load error (unknown `--format`, a missing file, an invalid
definition).

---

## `mockagents completion`

Print a shell completion script for `bash`, `zsh`, `fish` or `powershell`.

```bash
# Current shell only
source <(mockagents completion bash)

# Every new bash session (Linux, needs the bash-completion package)
mockagents completion bash > /etc/bash_completion.d/mockagents
```

`mockagents completion <shell> --help` prints the install steps for that shell.
`--no-descriptions` leaves the descriptions out of the suggestions.

---

## Multi-tenant mode

Set `MOCKAGENTS_MULTI_TENANT=1` before `mockagents start` to enable API-key auth,
tenants, RBAC and per-tenant quotas on the `/api/v1/*` management routes. On first boot a `default`
tenant and a bootstrap `platform` key are created; supply the key with
`MOCKAGENTS_BOOTSTRAP_KEY`, or read the generated one from
`MOCKAGENTS_BOOTSTRAP_KEY_FILE` (default `<data dir>/bootstrap-admin.key`) —
it is never printed. See the [Management API](management-api.md) guide for the
control-plane routes and role floors.

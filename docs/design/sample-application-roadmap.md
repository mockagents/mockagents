# MockAgents sample applications and training roadmap

**Start with the [developer workshop](../../demo/workshop/README.md).** Three local applications ship together in this change. They let a learner check a business decision, tool exchange and streaming workflow independently. The later projects below are planned work. Each addresses a different failure that deserves its own application.

## What the platform can teach

MockAgents serves protocol-compatible responses from declarative fixtures. This makes it possible to test an application's behavior when a normally rare condition occurs. A realistic lesson needs an independent answer key, such as a ledger or stock count, and a user-visible consequence. The mock can produce an incorrect output deliberately. The client must decide whether to act on it.

| Real user question | Platform capability | What proves the application works |
| --- | --- | --- |
| Can accounts payable trust a successful nightly job? | Files, batches, structured responses, refusals | Every input ID has one outcome. A false amount is held even after HTTP 200. |
| Can an assistant safely select a warehouse operation? | Tool calls, strict IDs and schemas, scenario order, sessions | Invalid data never reaches the tool. The recommendation agrees with the local inventory. |
| Will a status page publish an incomplete update? | Conditional pipelines, fault injection, SSE | Correct specialist, bounded retries and two independent end-of-stream signals. |
| Can support cite a policy it never retrieved? | VectorMock, search, reranking, hallucination fixtures | Every cited ID is in the retrieved evidence. Empty or weak retrieval produces a safe answer. |
| Can a team change SDKs or a model endpoint? | Multiple provider formats, replay, contract diff, offline drift artifacts | The same application action survives supported protocol differences. Breaking changes fail a test. |
| Can one agent delegate work to another and recover? | MCP resources, prompts and tools, A2A tasks, Realtime | The client handles session identity, task transitions, cancellation and malformed events. |
| Can a platform team operate shared mocks? | Management API, roles, keys, quota, audit, logs, pricing, metrics | Authorized requests succeed. Refused requests leave no mutation. Accounting and audit evidence agree. |

These are tests of application logic and protocol handling. A passing workshop says nothing about real model quality, OCR accuracy, the relevance of live search results, actual billing or production latency. See [tests and evaluations](../EVALS_VS_TESTS.md).

### Baseline and reuse decisions

Reviewed the local source at `9316f7dd51b35b4da1e7794e9d46bd63b81d930b` and compared the available `origin/main` at `a44d1f1c1c3ffda8ef02a6c3eeaf6cd3046b5766`. The latter includes expanded guides, state-retention changes and a newer Go toolchain. Runtime checks in this work use the local tree. Recheck the examples on the intended integration commit before publishing. These findings describe source behavior, not a release certification.

The initial inventory contained 29 YAML examples and six demo directories. The [adapter registry](../../internal/adapter/registry.go), [route inventory](../handoff/reference/routes.md), [request flow](../../ARCHITECTURE.md) and [configuration](../../site/docs/reference/configuration.md) establish where to connect. The examples include YAML agents, two suites, an MCP server, A2A server, vector collection and a sequential pipeline. Six top-level example agents declare `gpt-4o`. The [registry](../../internal/engine/agent_registry.go) selects the lexicographically first visible agent in a model bucket. A suite targeting a named agent can therefore pass while a client using the shared model gets a different reply. Give the workshop models distinct names. Serve only the intended projects' fixtures.

| Existing asset | Use it for | Teaching decision |
| --- | --- | --- |
| [Agent Playground](../../demo/agent-playground/README.md) | Research, support, decision review and resilience, with 23 agents, a CLI and human checkpoints | Use as a capstone after single-purpose lessons. Keep its embedded server private to that demo. |
| [OpenAI support](../../demo/customer-support-agent/README.md), [Claude support](../../demo/customer-support-agent-claude/README.md), [Google ADK support](../../demo/customer-support-agent-google-adk/README.md) | Compare framework-specific triage and tool loops | Offer as optional developer tracks. They have separate SDK and CLI setup. Preinstall and verify any telemetry settings before an offline class. |
| [Responses API](../../demo/responses-api-agent/README.md) | Response chaining and streaming with a framework | Use for stateful turns after Stock dispatch. Show what disappears after restart. |
| [RAG application](../../demo/rag-agent/README.md) | Empty retrieval, low confidence and invented sources | Reuse its guardrail in the next retrieval project. Keep the naive check as a failing counterexample. |
| [Framework recipes](../../examples/frameworks/README.md) | OpenAI Agents, LangGraph, CrewAI and Vercel AI SDK | Use existing package environments. Retain the current fixtures for framework comparisons. |
| [Example catalog](../../examples/) | Quick tests of a single MockAgents feature | Link to the closest recipe from a task. Start with a duplicate-free subset. |

## First delivery · implemented

The [workshop catalog](../../demo/workshop/catalog.json) defines each prompt, evidence, follow-up exercise, fixture and expected outcome. The [launcher](../../demo/workshop/workshop.py) runs a real local MockAgents executable. A browser selects a registered exercise or the CLI selects the same pair. The launcher copies all three fixture sets into a private directory and keeps one server ready for the session. Its [live dashboard](../../demo/workshop/HOW_MOCKAGENTS_WORKS.md) combines agent and pipeline metadata, server interaction logs and client summaries. An optional data directory preserves log metadata between sessions. CLI checks and isolated UI runs use one disposable server per exercise. Both modes compare the client's decision and trace with the expected result. The UI renders the returned evidence as text. It never accepts shell commands, arbitrary paths or upstream URLs.

| Project | Cases and acceptance criteria | Interfaces |
| --- | --- | --- |
| [Invoice desk](../../demo/workshop/invoices/README.md) | `clean` matches by ID, `mismatch` holds a tenfold overstatement, `refusal` skips parsing, `partial` handles both output and error files | Python standard library, Files, Batches and Chat Completions JSON schema |
| [Stock dispatch](../../demo/workshop/dispatch/README.md) | `available` allows a pick, `empty` backorders, `malformed` makes zero lookups, `orphan` observes a strict HTTP 400 | TypeScript on Node, two turns with a pinned session, function schema, local tool and matching ID |
| [Incident desk](../../demo/workshop/incident/README.md) | `outage` pages the lead, `latency` selects monitoring, `retry` sees 503/503/200, `cut` receives partial content and withholds it | Go standard library, management pipeline run, graph edges, chaos, SSE terminal checks |

**Why three languages?** The clients stand on their own and show the actual HTTP contracts. The common runner removes setup repetition. Developers can replace the client in their preferred stack while keeping the same fixture and acceptance test. The first set deliberately concentrates on three distinct business problems. The single-language projects and the managed UI share the same evidence.

### Training paths

| Audience | Route | Completion task |
| --- | --- | --- |
| New user, 15 minutes | Clean invoice → mismatch → one failed line | Find the difference between transport, batch and business success. |
| Developer, 30 minutes | Available → empty → malformed → orphan | Change a stock count in a private copy, show the disagreement and correct the fixture. |
| QA engineer, 45 minutes | All 12 scenarios → YAML tests → one mutation | Show a test failing on the intended condition and passing after restoration. Save a local JSON trace. |
| Operator, 30 minutes | Stage locally → route two alerts → retry → cut → restart | Demonstrate reproducible fault counters, the deadline and why no partial bulletin was issued. |
| Instructor, 60 minutes | [45-minute workshop](../../demo/workshop/README.md) → Playground review | Compare a guarded automatic decision with a human approval. Explain which layer owns each decision. |

## Build sequence after the first set

Each row is a separate deliverable with a usable stopping point. Start with the first row because it reuses the current RAG demo and introduces a new service boundary. The subsequent rows can proceed independently except where a prerequisite is named. Keep later features out of the default start path until their scenarios work offline.

| Order and project | What the learner builds | MockAgents surfaces and fixtures | Faults and proof of completion |
| --- | --- | --- | --- |
| 2 · Policy research desk, Python | Answer a return-policy question from a fixed handbook. Show candidates before and after ranking. | Seed `VectorCollection` and a matching `Agent`. Call Qdrant HTTP, Tavily-shaped `/search`, Cohere-shaped `/v2/rerank` and Chat. Repeat the vector query through supported Pinecone and Chroma HTTP profiles. | Exact citation, empty, low score, contradictory documents, wrong dimension, partial results and invented citation. Validate against retrieved IDs without consulting a planted-error header. Never follow result URLs. |
| 3 · Maintenance dispatch, TypeScript | A facilities assistant uses a local tool server to read a manual and look up a part, then delegates a repair ticket. | Start separate `mockagents mcp` and `mockagents a2a` listeners. Adapt [weather MCP](../../examples/weather-mcp.yaml) and the [A2A example](../../examples/a2a-server.yaml). Include HTTP and stdio, prompts, resources, completion, notifications, Agent Card and streamed tasks. | Show initialization, protocol/session headers, validation error versus unknown tool, lost session, input-required continuation and cancellation. Reconcile final task and artifact with the event stream. Do not dispatch twice. |
| 4 · Provider migration lab, Go | Send the same synthetic catalog description to supported provider formats. Normalize text, usage, tool decisions and stop conditions. | OpenAI Chat and Responses, Conversations, Azure OpenAI, Anthropic Messages, Gemini, Bedrock Converse and Ollama chat. Add extensions for image presence, deterministic embeddings, moderation, token counting, Anthropic thinking, cache accounting and batches. | Test refusal, malformed tool JSON, context loss and provider-shaped errors. Cover SSE, NDJSON and Bedrock EventStream separately. Record unsupported combinations explicitly. No model downloads, provider URLs or real credentials. |
| 5 · Replay and contract bench, Python | Reproduce an application regression with a synthetic cassette, then diagnose a changed tool schema. Reuse Dispatch. | Record only against a second loopback mock. Also ship a scrubbed synthetic cassette. Use [strict replay](../../site/docs/guides/record-replay.md), import, contract extraction/diff and offline [drift comparison](../../site/docs/guides/provider-drift.md). | Stop the recorder and upstream. Prove a hit, a strict diagnostic 503 miss, zero fallback and redaction of a synthetic marker. Test additive and breaking schema changes plus a response-only change using a suite. Compare saved SDK/provider/mock samples without a live collector. |
| 6 · Live service console, TypeScript | Follow a simulated service conversation and cancel a draft when a new request arrives. | [Realtime](../../site/docs/guides/realtime.md) WebSocket and [voice fixture](../../examples/realtime-voice-agent.yaml). Use scripted text events and existing repository protocol test vectors where applicable. | Normal completion, client cancellation, overlapping requests, idle timeout and a strict invalid event. Assert event order and final reason. Require no microphone, media service or audio playback. |
| 7 · Team operations sandbox, Go | Two synthetic teams manage their own fixtures and run a small capped load. Inspect the cost, health and audit consequences. | Isolated local SQLite stores, temporary principals, [management API](../../site/docs/guides/management-api.md), CLI, agent and pipeline CRUD, hot reload, console, logs, costs, quotas, metrics, readiness and local trace collection. Add optional local container and Helm exercises with preloaded images. | Read-only denial, key rotation, separate ledgers, 429 rate limit, 402 spend cap, invalid reload recovery and clean teardown. Test management authorization separately from open provider routes. Exercise the authenticated principal. Never accept a client-selected tenant ID. |

### Integration and teaching rules

- **Prove both layers.** A YAML suite checks the mock's behavior. A black-box client check covers wire format, timing, validation, side effects and recovery. Use named scenarios, explicit tool arguments and node sequences. Report expected refusals or withheld results as successful safety checks.
- **Use the right process.** Model adapters, vector storage and search are served by `start`. Pipelines run through the management API or a suite. MCP, A2A and replay have separate commands and lifecycles. Use an independent timeout and cleanup path for every process. Do not import private Playground packages from a sibling project.
- **Keep it local.** Prefer standard libraries or preinstalled pinned dependencies. Refuse arbitrary upstreams and redirects, strip inherited provider configuration, use synthetic contents and separate state directories, and disable automatic telemetry. A lost local mock must produce a clear failure. Provision toolchains before the disconnected run.
- **Respect feature boundaries.** Scripted image matching tests image presence. It does not read pixels. Vector profiles are partial HTTP implementations. Use the supported routes. Do not assume every provider implements JSON schema enforcement or every stream supports truncation. Live provider drift collection, hosted CI delivery, real SSO and external databases stay out of the required curriculum. Use scrubbed comparisons, local commands, fixture identities and SQLite.
- **Thread SDK practice through the projects.** After a direct client works, add an equivalent pytest, Vitest or Go SDK exercise using the local executable and the same expected outcomes. Teach the existing CI templates by running the same commands locally and reading a JUnit failure. A hosted runner is optional.
- **Document each lesson.** Include a customer question, predicted outcome, input IDs, fixture, expected trace, guided failure, change-and-restore task, answer key, setup and reset. Offer one short demonstration and one extension that a learner can finish without the instructor.

### Acceptance and rollout

1. **Implement the client first.** Assign its own folder, model names and deterministic data. Pin one success and at least two different failures. Exercise timeouts, malformed data and cleanup. A known bad mutation must fail.
2. **Integrate and rehearse.** Register the lesson, display its fixture and CLI, then run it twice in separate sessions. Compare decisions across runs and correlate generated IDs within each run. Validate keyboard use, mobile layout, visible error recovery and accessibility. Run from a fresh classroom copy with no upstream credentials.
3. **Verify the repository.** Run the [workshop checks](../../demo/workshop/README.md), Go vet, uncached Go tests, CLI build and example validation, drift and documentation checks. Use the [contributor gates](../../CONTRIBUTING.md) for any affected SDK, GUI, deployment or concurrency work. Keep source, docs and website example metadata aligned when publishing.
4. **Pilot before publishing.** Have one new user and one developer run the lessons unaided. Target a first successful exercise within five minutes on a prepared machine. Record actual setup time, missed steps and whether each can explain the planted fault. These are pilot targets. No learner timing study has been run.
5. **Release separately.** Follow [the release procedure](../RELEASING.md) on the exact candidate commit, record platform and runtime versions, and smoke-test that artefact. Keep temporary data, generated classroom directories and local logs outside the repository.

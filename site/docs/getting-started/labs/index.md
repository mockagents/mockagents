# Hands-on labs for MockAgents

Start with [one parcel lookup](setup.md). In about ten minutes you'll send a real request to MockAgents, see which YAML rule answered it, then change the input and check the log. Choose from 24 guides. Each one includes a result you can verify yourself.

Prefer a guided UI? [Start the developer workshop](../workshop.md) for 12 scenarios in three working applications. The guides below use a separate copy of the fixtures so you can edit rules without disturbing a workshop in progress.
Once you know the basic endpoints, continue to the [integration projects](../feature-guides/index.md) for automated application acceptance checks.

## Pick a route

| Your goal | Practice sequence | How to check your work |
| --- | --- | --- |
| Learn the basics | [First request](setup.md) → [write a rule](authoring.md) → [sessions](state.md) → [logs](operations.md) | You can explain why a reply changed and find the evidence. |
| Build an application | [Provider APIs](providers.md) → [SDKs](clients.md) → [tool calls](tools.md) | Your client withholds the pick ticket when the tool call IDs differ. |
| Test a RAG assistant | [Retrieval](retrieval.md) → [search](search.md) | Your application withholds an unsupported claim. |
| Connect agents | [MCP](mcp.md) → [A2A](a2a.md) → [pipelines](pipelines.md) | You can distinguish a tool call, a remote task and a graph node. |
| Maintain CI | [Suites](testing.md) → [contracts](contracts.md) → [replay](replay.md) | An intentional regression fails without a live provider. |
| Run a team service | [Operations](operations.md) → [team server](teams.md) → [deployment](deployment.md) | You can explain access failures and demonstrate what survives restart. |

## Before you begin

1. [Prepare a checkout and build the binary](setup.md) once. Use Python 3.10+ and the repository's Go toolchain. Node.js 24+ is needed for TypeScript, Realtime and the console.
2. Use terminal A for the server and terminal B for commands. Run from the repository root unless a guide says otherwise. Paste Python blocks in order in the same session for each guide. Use `exit()` before running a shell command.
3. Keep everything on loopback. The examples use synthetic inputs. Initial downloads, optional SDK installs, console builds and container builds may need internet access. The core exercises need no provider account, cloud service or real API key.

**Which server am I using?** The workshop prints its own addresses. The guides use 8180 for model and management traffic. MCP uses 8181, recording or replay uses 8182, A2A uses 8183, team mode uses 8184 and the optional container uses 8185. The optional management console uses 3001. Stop each dedicated process with Ctrl+C after its guide.

## First requests

| Guide | What you will verify |
| --- | --- |
| [First request](setup.md) | Match a parcel number, trigger the fallback and find both in the log. |
| [Write a scenario](authoring.md) | Add an order rule to a generated project and check its priority. |
| [Provider APIs](providers.md) | Read the same reply through OpenAI Chat and Responses, Azure, Anthropic, Gemini, Bedrock and Ollama. |
| [Sessions and conversations](state.md) | Interleave two customers and inspect stored messages. |
| [JSON, images and refusals](structured.md) | Check an extraction, handle a refusal and change the input modality. |
| [Python, TypeScript and Go](clients.md) | Move one assertion from the HTTP client into an SDK test. |

## Application workflows

| Guide | What you will verify |
| --- | --- |
| [Files and batches](batch.md) | Reconcile a completed batch with a failed invoice line. |
| [Tool calls and validation](tools.md) | Withhold a pick ticket on malformed arguments or an unmatched tool ID. |
| [Pipelines and routing](pipelines.md) | Trace a sequential handoff and both branches of an incident graph. |
| [Streaming](streaming.md) | Detect a truncated event stream even with HTTP 200. |
| [Faults and retries](faults.md) | Recover on the third attempt and enforce a retry limit. |
| [Realtime WebSockets](realtime.md) | Collect text deltas until the final completion event. |

## Retrieval and agent protocols

| Guide | What you will verify |
| --- | --- |
| [Embeddings and vector stores](retrieval.md) | Handle partial results across Qdrant, Pinecone and Chroma HTTP endpoints. |
| [Search and guardrails](search.md) | Rerank results, catch an unsupported refund promise and test moderation. |
| [MCP tools and discovery](mcp.md) | Negotiate a session and distinguish a tool error from a transport failure. |
| [A2A tasks](a2a.md) | Read an agent card, send a task and recover its result by ID. |

## Testing and CI

| Guide | What you will verify |
| --- | --- |
| [Test suites and CI](testing.md) | Break and repair a pipeline assertion, then generate JUnit and JSON. |
| [Contracts and drift](contracts.md) | Catch a removed tool and compare an adapter with saved evidence. |
| [Record and replay](replay.md) | Stop the upstream and distinguish a replay hit from a strict miss. |
| [Latency and load](load.md) | Measure the first visible text and completion time separately. |

## Running a server

| Guide | What you will verify |
| --- | --- |
| [Reload, logs and metrics](operations.md) | Change a live rule, compare revisions and restore the original. |
| [Web console](console.md) | Find a fallback and a successful match in the management UI. |
| [Team access and budgets](teams.md) | Reproduce 403, 429 and 402 for a disposable tenant. |
| [Restart and deployment](deployment.md) | Check what persists and preview a container or Kubernetes deployment. |

## When a result differs

| Symptom | First check |
| --- | --- |
| Connection refused | Verify the printed port and that the correct process is running. |
| Unexpected answer | Compare the requested model to `spec.model` and the registered name to `metadata.name`. Check for earlier turns or consumed fault counters. |
| No new log rows | Wait for the asynchronous write. Check the process, filters and whether the operation runs internally. |
| A copied fixture changed | Restore the line you edited and reload it. For a fresh start follow the [reset steps](setup.md#reset-and-continue). |

Use the [feature matrix](../../reference/feature-matrix.md) for provider differences, [examples catalog](../../guides/examples-and-demos.md) for more fixtures and [troubleshooting](../../guides/troubleshooting.md) for startup problems.

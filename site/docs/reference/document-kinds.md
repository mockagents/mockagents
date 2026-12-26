# Document kinds

Each definition has the same top-level fields. `kind` determines what goes in
`spec`. Here is a complete example you can save as `agents/my-agent.yaml`.

```yaml
apiVersion: mockagents/v1
kind: Agent
metadata:
  name: my-agent
spec:
  protocol: openai-chat-completions
  model: demo
  behavior:
    scenarios:
      - name: default
        response: { content: "Hello from the demo." }
```

Run `mockagents validate agents/my-agent.yaml`. You can add `description` and
`tags` under `metadata`. On a [team server](../guides/multi-tenancy.md),
set `metadata.tenant_id` in file-based fixtures that belong to one tenant.

Put each definition in its own file. A second document after `---` is an error. Unknown
fields are errors too, so `mockagents validate` finds typos. Fields marked **\*** are
required.

For checks and completion in your editor, use the
[JSON Schemas](https://github.com/mockagents/mockagents/tree/main/schema). With the YAML
language server, put this on the first line of the file:

```yaml
# yaml-language-server: $schema=https://raw.githubusercontent.com/mockagents/mockagents/main/schema/mockagents-v1-agent.json
```

## Agent

One mock model. See the [Agent definition](agent-definition.md) reference and the
[YAML schema](../guides/yaml-schema.md) guide.

## Pipeline

Several agents run as one flow. Guide: [Pipelines](../guides/pipelines.md).

| Field | Type | Meaning |
|---|---|---|
| `topology` * | `sequential`, `parallel`, or `graph` | How the nodes are connected |
| `agents[].id` * | string | Name of the node, unique in the pipeline |
| `agents[].ref` * | string | `metadata.name` of an agent |
| `edges[].from`, `edges[].to` * | string | Node ids. Only for `graph` |
| `edges[].when_contains` | string | The edge fires only if the output of `from` contains this text. Case-sensitive |

## TestSuite

Checks for an agent or pipeline. Guide: [Test suites](../guides/test-suites.md).

| Field | Type | Meaning |
|---|---|---|
| `target.agent` or `target.pipeline` * | string | What to test. Exactly one of the two |
| `cases[].name` * | string | |
| `cases[].steps[].content` * | string | Message to send |
| `cases[].steps[].role` | string | Only `user` steps are sent. Default `user` |
| `cases[].assertions[].type` * | string | One of the [assertion types](../guides/test-suites.md#assertions) |
| `cases[].assertions[]` other fields | | `value`, `tool`, `arguments`, `max_ms`, `count`, `sequence`, `node_id`. Each type accepts only the [fields it uses](../guides/test-suites.md#assertions); any other is an error |

## MCPServer

A mock Model Context Protocol server, run with `mockagents mcp`. Guide:
[MCP servers](../guides/mcp.md).

| Field | Type | Meaning |
|---|---|---|
| `protocolVersion` | string | Version returned by `initialize` |
| `strictArgs` | boolean | Check tool arguments against `inputSchema`. Default `true` |
| `capabilities` | object | `tools`, `resources`, `prompts`, `logging`: features to announce. The first three are announced anyway when the file defines any |
| `tools[]` | list | `name` *, `description`, `inputSchema`, and `responses[]` * with `match` or `default`, `isError`, `content[]` |
| `resources[]` | list | `uri` *, `name`, `description`, `mimeType`, and `text` or `blob` |
| `prompts[]` | list | `name` *, `description`, `arguments[]`, `messages[]` |
| `completions[]` | list | Autocomplete: `argName` *, `values` *, `refType`, `refName` |
| `faults` | object | See [Chaos](../guides/chaos.md) |

A server needs at least one tool, resource, or prompt.

## A2AServer

A mock Agent2Agent agent, run with `mockagents a2a`. Guide: [A2A agents](../guides/a2a.md).

| Field | Type | Meaning |
|---|---|---|
| `card` * | object | The public agent card: `name` *, `description`, `url`, `version`, `protocolVersion`, `preferredTransport`, `capabilities`, `defaultInputModes`, `defaultOutputModes`, `skills` |
| `responses[]` | list | `match` (a substring) or `default`, and the reply: `text`, `data`, `state`, `as_message` |
| `faults` | object | See [Chaos](../guides/chaos.md) |

## SearchService

Mock web search, reranking, or moderation, served by `mockagents start`. Guide:
[Search and rerank](../guides/search-rerank.md).

| Field | Type | Meaning |
|---|---|---|
| `provider` * | `tavily`, `cohere-rerank`, or `openai-moderations` | Which API to mock |
| `scenarios[]` | list | Results for matching queries, `tavily` only: `name` *, `match` * with one of `query_contains`, `query_regex`, `default`, and `response` with `answer` and `results[]` |
| `faults` | object | `rate`, `operation_rates`, `seed`, `latency_ms`, `status_code`, `malformed_json`, `disconnect`, `partial_results` |

## VectorCollection

A preloaded vector collection for Qdrant, Pinecone, and Chroma clients, served by
`mockagents start`. Guide: [VectorMock](../guides/vector-mock.md).

| Field | Type | Meaning |
|---|---|---|
| `dimension` * | integer | Length of every vector |
| `metric` * | `cosine`, `dot`, or `euclidean` | How to score |
| `points[]` | list | `id` *, `vector` *, `metadata` |
| `faults` | object | `rate`, `operation_rates`, `seed`, and `partial_results.max_results` |

## Rules for a folder of files

- Files ending in `.yaml`, `.yml`, or `.json` are read, also in subfolders. Folders that
  start with a dot are skipped, and so are `node_modules`, `vendor`, `venv`, `build`,
  `dist`, `target`, and `__pycache__`. In a subfolder, files that are not MockAgents
  documents are ignored.
- `mockagents start` needs at least one `Agent`, even if you only want search or vector
  mocks. It skips an invalid file with a warning and serves the rest, so run
  `mockagents validate` first.
- Names must be unique within a kind. For `SearchService` it is the `provider` that must be
  unique.
- `mockagents validate` also checks references between files: pipeline nodes, and suite
  targets.

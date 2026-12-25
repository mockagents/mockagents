# Pipelines

A pipeline chains mock agents, so you can test a multi-agent flow as one unit: a
router that hands over to a specialist, a researcher followed by a summarizer, or
several reviewers in parallel.

A pipeline runs inside MockAgents, through the management API, a test suite, or
the console. It has no provider endpoint: you cannot call it with the OpenAI SDK.

## Your first pipeline

Three agents and one pipeline, all in the same directory:

```yaml title="agents/triage.yaml"
apiVersion: mockagents/v1
kind: Agent
metadata:
  name: triage
spec:
  protocol: openai-chat-completions
  model: triage
  behavior:
    scenarios:
      - name: billing
        match: { content_contains: invoice }
        response: { content: "ROUTE billing" }
      - name: default
        response: { content: "ROUTE technical" }
```

```yaml title="agents/billing.yaml"
apiVersion: mockagents/v1
kind: Agent
metadata:
  name: billing-expert
spec:
  protocol: openai-chat-completions
  model: billing-expert
  behavior:
    scenarios:
      - name: default
        response: { content: "I have resent your invoice." }
```

```yaml title="agents/technical.yaml"
apiVersion: mockagents/v1
kind: Agent
metadata:
  name: technical-expert
spec:
  protocol: openai-chat-completions
  model: technical-expert
  behavior:
    scenarios:
      - name: default
        response: { content: "Please restart the router." }
```

```yaml title="agents/support-pipeline.yaml"
apiVersion: mockagents/v1
kind: Pipeline
metadata:
  name: support
  description: Route a question to the right expert
spec:
  topology: graph
  agents:
    - { id: router, ref: triage }
    - { id: billing, ref: billing-expert }
    - { id: technical, ref: technical-expert }
  edges:
    - { from: router, to: billing, when_contains: billing }
    - { from: router, to: technical, when_contains: technical }
```

`ref` is the `metadata.name` of an agent. `id` names the node inside the pipeline,
so the same agent can appear twice.

Start the server with `mockagents start`. In another terminal, run the pipeline (this
uses [`jq`](https://jqlang.org/) to shorten the output):

```bash
curl -s http://localhost:8080/api/v1/pipelines/support/run \
  -d '{"input": "Where is my invoice?"}' | jq '{nodes: [.nodes[].node_id], answer: .nodes[-1].response.content}'
```

```json
{
  "nodes": ["router", "billing"],
  "answer": "I have resent your invoice."
}
```

The `technical` node did not run, because its edge did not match.

## Topologies

| `topology` | How it runs |
|---|---|
| `sequential` | In list order. Each node receives the previous node's answer |
| `parallel` | All at once. Every node receives the original input |
| `graph` | Along `edges`. A node runs once its incoming edges are settled and at least one has fired |

Only `graph` may have `edges`. In a graph:

- `when_contains` checks the source node's answer. It is **case-sensitive**, unlike
  `content_contains` in a scenario. Leave it out for an edge that always fires.
- A node with several parents gets the answers of those that fired, separated by a
  blank line.
- Nodes that no fired edge reaches are skipped.
- Cycles are rejected when you validate.

```mermaid
flowchart LR
  router -- "billing" --> billing
  router -- "technical" --> technical
```

## The result

The run endpoint returns one entry for each node that ran: in running order for
`sequential` and `graph`, and in list order for `parallel`. The answer of the
pipeline is the last entry.

| Field | Meaning |
|---|---|
| `nodes[].node_id`, `agent_name` | The node, and the agent behind it |
| `nodes[].response` | `content`, `tool_calls`, and the `scenario_name` that matched |
| `nodes[].latency`, `latency` | Time for the node, and in total, in **nanoseconds** |

When a node fails, the status is `422` and the body has `error`, a `code`
(`missing_dependency`, `invalid_pipeline`, or `node_failed`), and the partial
`result`, so you can see how far it got.

Pass `"session_id"` in the body to keep turn counts between runs. Each node has its
own session, so the same agent in two nodes does not share turns.

## Test a pipeline

```yaml title="agents/support-suite.yaml"
apiVersion: mockagents/v1
kind: TestSuite
metadata:
  name: support-routing
spec:
  target:
    pipeline: support
  cases:
    - name: invoices go to billing
      steps:
        - { role: user, content: "Where is my invoice?" }
      assertions:
        - { type: node_sequence, sequence: [router, billing] }
        - { type: response_contains, value: "resent your invoice" }
        - { type: response_contains, value: "ROUTE billing", node_id: router }
    - name: everything else is technical
      steps:
        - { role: user, content: "My wifi is down" }
      assertions:
        - { type: node_sequence, sequence: [router, technical] }
```

```bash
mockagents test
```

`node_id` points an assertion at one node instead of the final answer.
[Test suites](test-suites.md) lists every assertion.

## Good to know

- `--watch` reloads agents, not pipelines. Restart the server after you edit a
  pipeline, or save it from the [console](web-console.md).
- `mockagents validate` catches unknown agents, duplicate ids, and cycles.
- Each node's call appears in the interaction log and counts towards costs.
- If your *application* does the orchestration, you do not need a pipeline. Give
  each of its agents its own mock model.

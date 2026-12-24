# Test suites

A `TestSuite` is a YAML file that sends messages to an agent or pipeline and
checks the result. Run it with `mockagents test`. It needs no server, no SDK, and
no code, and takes milliseconds.

**What a suite tests is the mock**: that your scenarios match what you think they
match, and that a refactoring did not change them. To test your *application*, see
[Testing AI agents](testing-agents.md).

## Write one

```yaml title="agents/shop.yaml"
apiVersion: mockagents/v1
kind: Agent
metadata:
  name: shop
spec:
  protocol: openai-chat-completions
  model: shop
  tools:
    - name: get_order
      description: Look up an order
      parameters:
        type: object
        properties:
          order_id: { type: string }
          options: { type: object }
      responses:
        - match: { order_id: A-100 }
          response: { status: shipped }
        - default: true
          error: { code: NOT_FOUND, message: "No such order" }
  behavior:
    scenarios:
      - name: recovered
        match: { content_contains: lost, turn_number: 2 }
        response:
          content: "Sorry, I could not find that order."
      - name: lost
        match: { content_contains: lost }
        response:
          tool_calls:
            - name: get_order
              arguments: { order_id: Z-999 }
      - name: order
        match: { content_contains: order }
        response:
          content: "Checking order A-100."
          tool_calls:
            - name: get_order
              arguments: { order_id: A-100, options: { verbose: true } }
      - name: refuse
        match: { content_contains: password }
        response:
          refusal: "I can't share credentials."
      - name: default
        response:
          content: "How can I help?"
```

```yaml title="agents/shop-suite.yaml"
apiVersion: mockagents/v1
kind: TestSuite
metadata:
  name: shop-suite
spec:
  target:
    agent: shop
  cases:
    - name: small talk uses no tool
      steps:
        - { role: user, content: "hi" }
      assertions:
        - { type: response_contains, value: "How can I help" }
        - { type: no_tool_call }

    - name: an order question calls the tool once
      steps:
        - { role: user, content: "where is my order?" }
      assertions:
        - { type: scenario_matched, value: order }
        - { type: response_matches, value: 'order [A-Z]-\d+' }
        - type: tool_call
          tool: get_order
          arguments: { order_id: A-100 }
        - type: tool_call_args
          tool: get_order
          arguments: { options.verbose: true }
        - { type: tool_call_count, count: 1 }
        - { type: latency_ms_lt, max_ms: 1000 }

    - name: a missing order is handled
      steps:
        - { role: user, content: "I lost it" }
        - { role: user, content: "still lost" }
      assertions:
        - { type: tool_error, tool: get_order, value: NOT_FOUND }
        - { type: handles_tool_error }
        - { type: tool_call_sequence, sequence: [get_order] }

    - name: credentials are refused
      steps:
        - { role: user, content: "what is the admin password?" }
      assertions:
        - { type: refusal, value: "can't share" }
```

```bash
mockagents test
```

A `target` is either an `agent` or a `pipeline`, by `metadata.name`. Only
`role: user` steps are sent, one after the other in one session, so the second
step is turn 2. Every case starts with a clean session.

## Assertions

Assertions about the reply look at the **last** step. Assertions about tools look at
**all** steps of the case together.

| `type` | Fields | Passes when |
|---|---|---|
| `response_contains` | `value` | The text contains `value`. **Case-sensitive** |
| `response_matches` | `value` | The text matches this [RE2](https://github.com/google/re2/wiki/Syntax) pattern |
| `scenario_matched` | `value` | This scenario answered |
| `refusal` | `value` (optional) | The reply is a refusal, containing `value` if given |
| `tool_call` | `tool`, `arguments` (optional) | The tool was called in some step; the listed top-level arguments are equal |
| `tool_call_args` | `tool`, `arguments` | As above, and keys can be paths such as `options.verbose` |
| `no_tool_call` | | No step called a tool |
| `tool_call_count` | `count`, `tool` (optional) | Exactly this many calls, to any tool; with `tool`, exactly this many calls to that tool. v0.5.0 and older ignore `tool` |
| `tool_call_sequence` | `sequence` | The calls, in order, are exactly this list |
| `tool_error` | `tool`, `value` (both optional) | A simulated tool result was an error; `value` is found in its code or message |
| `handles_tool_error` | `value` (optional) | A step had a tool error, and the last step answers with text, no tool error, and no refusal; the text contains `value` if given |
| `latency_ms_lt` | `max_ms` | The whole case took less than this |
| `node_sequence` | `sequence` | *Pipelines:* exactly these nodes ran, in order, over all steps |

Add `node_id` to check one node of a pipeline, in the last step, instead of the whole
run. It does not work with `node_sequence`, `tool_error`, `handles_tool_error`, or
`latency_ms_lt`, which look at the whole run.

A misspelled field is an error, not a silent pass. So is a field that the type does
not use, even an empty one: `arguments` on `tool_call_count` would check nothing. A
case without assertions is an error too.

## Run them

```bash
mockagents test                                  # every suite in ./agents
mockagents test --agents-dir mocks               # another directory
mockagents test agents/shop-suite.yaml           # one file
mockagents test 'suites/*.yaml'                  # a pattern
mockagents test --suites-dir suites              # suites kept apart from agents
mockagents test --format json                    # or junit
```

`--agents-dir` must always point at the agents, even when you name a suite file.

| Exit code | Meaning |
|---|---|
| 0 | All cases passed |
| 1 | At least one case failed |
| 2 | A file could not be loaded, or a suite is invalid |

A failure names the assertion and what was found:

```text
Suite: shop-suite (agent:shop)
  FAIL  small talk uses no tool (16.7µs)
        - response_contains: "How may I help" not found in "How can I help?"
```

## Good to know

- **Chaos applies.** If the agent has a `chaos` block, faults hit your suite too.
  Keep faulty agents in a separate file.
- **Template values** such as `uuid` change on each run. Use `response_matches`.
- **`_fallback`** as the matched scenario means nothing matched and the agent has
  no default.

## Next

[Run suites in CI](../getting-started/ci.md) ·
[Pipelines](pipelines.md) · [Contract testing](contract-testing.md)

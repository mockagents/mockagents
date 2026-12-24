# Tool calling

A scenario can ask your code to run a tool, exactly as a model would. This guide
covers declaring tools, returning calls, closing the loop, and testing what
happens when a tool fails.

## Who does what

1. Your app sends a message. The mock answers with a **tool call**.
2. Your app runs the tool. MockAgents never runs it.
3. Your app sends the tool's result back. The mock answers with text.

## Declare and call a tool

```yaml title="agents/orders.yaml"
apiVersion: mockagents/v1
kind: Agent
metadata:
  name: orders
spec:
  protocol: openai-chat-completions
  model: orders
  tools:
    - name: get_order
      description: Look up an order by id
      parameters:
        type: object
        properties:
          order_id: { type: string }
        required: [order_id]
      responses:
        - match: { order_id: A-100 }
          response: { status: shipped }
        - default: true
          error: { code: NOT_FOUND, message: "No such order" }
    - name: get_weather
      description: Current weather
      parameters:
        type: object
        properties:
          city: { type: string }
      responses:
        - default: true
          response: { temp_c: 18 }
  behavior:
    scenarios:
      - name: order-done
        match: { content_contains: order, turn_number: 2 }
        response:
          content: "Your order has shipped."
      - name: order
        match: { content_contains: order }
        response:
          content: "Let me check."
          tool_calls:
            - name: get_order
              arguments: { order_id: A-100 }
      - name: missing
        match: { content_contains: lost }
        response:
          tool_calls:
            - name: get_order
              arguments: { order_id: Z-999 }
      - name: both
        match: { content_contains: everything }
        response:
          tool_calls:
            - name: get_order
              arguments: { order_id: A-100 }
            - name: get_weather
              arguments: { city: Paris }
      - name: default
        response:
          content: "How can I help?"
```

Tool names use `snake_case` and must be unique in the agent. The `arguments` are
fixed: the mock sends what you wrote, whatever the user said. To send different
arguments, write another scenario.

## Close the loop

```python title="loop.py"
import json

from openai import OpenAI

client = OpenAI(base_url="http://localhost:8080/v1", api_key="mock")


def run_agent(question, session):
    """A minimal agent loop, like the one in your application."""
    messages = [{"role": "user", "content": question}]
    for _ in range(5):
        reply = client.chat.completions.create(
            model="orders",
            messages=messages,
            extra_headers={"X-Session-Id": session},
        ).choices[0].message
        if not reply.tool_calls:
            return reply.content
        messages.append(reply)
        for call in reply.tool_calls:
            args = json.loads(call.function.arguments)
            messages.append({
                "role": "tool",
                "tool_call_id": call.id,
                "content": json.dumps({"id": args["order_id"], "status": "shipped"}),
            })
    raise RuntimeError("the agent never finished")


assert run_agent("where is my order?", "loop-1") == "Your order has shipped."

# Two calls in one reply
both = client.chat.completions.create(
    model="orders", messages=[{"role": "user", "content": "tell me everything"}]
).choices[0].message
assert [c.function.name for c in both.tool_calls] == ["get_order", "get_weather"]
```

The second request matches `order-done`, because it is turn 2 of the session. The
latest *user* message is still "where is my order?", so both order scenarios
would match and the narrower one comes first.

!!! warning "Anthropic, Gemini, and Bedrock"
    These APIs send a tool result as a *user* message, so the result's text replaces
    the question as the text to match, and `content_contains: order` may no longer fit.
    Match the turn alone, `match: { turn_number: 2 }`, which works on every API, or
    match words from the result. On Bedrock only `text` content is read, not `json`.

### If you do not use sessions

Without `X-Session-Id`, every request is turn 1, so the `order` scenario matches
again after the tool result. MockAgents detects this. When the conversation ends with
the result of an **identical** call, it drops the call and returns only the scenario's
text:

```text
request 1  →  "Let me check."  + get_order(A-100)
request 2  →  "Let me check."                        (loop ends)
```

The loop ends, but with the text of the first scenario. Use a session when the wording
matters. On Anthropic, Gemini, and Bedrock the result's text picks the scenario, so you
often get the default instead.

## Force, forbid, and limit calls

| Request option | Effect on the mock |
|---|---|
| OpenAI `tool_choice: "none"` | Tool calls are removed; the text stays |
| Anthropic `tool_choice: {"type": "none"}` | Tool calls are removed |
| Gemini `functionCallingConfig.mode: NONE` | Function calls are removed |

Options that force a call (`required`, `any`, or a named tool) and OpenAI's
`parallel_tool_calls: false` change nothing until you turn on
[strict tools](strict-tools.md). Bedrock and Ollama ignore tool choice.

## Simulated results

The `responses` list under a tool describes what the tool *would* return. The
server evaluates it for each call it issues:

- `match` compares top-level arguments with `==`. The first rule that fits wins.
- `response` is a success, `error` is a failure with a `code` and `message`.
- `default: true` applies when no rule matched. With no default, the result is
  `{"status": "ok"}`.
- `validate: true` on the tool also checks the arguments against `parameters` and
  fails with `INVALID_PARAMETERS`.
- `error_rate: 0.2` on the tool makes a fifth of the calls fail with
  `INJECTED_ERROR`.

**These results do not appear in the provider response**, because no provider sends
them. You see them in two places:

- the `X-Mockagents-Tool-Errors` response header, when a call failed;
- `tool_error` and `handles_tool_error` assertions in a [test suite](test-suites.md).

```bash
curl -s -o /dev/null -D - http://localhost:8080/v1/chat/completions \
  -d '{"model":"orders","messages":[{"role":"user","content":"I lost it"}]}' \
  | grep -i tool-errors
```

To give your agent a real tool server to call instead, mock one with
[MCP](mcp.md).

## Test a failing tool

Your application decides how a tool failure reaches the model, so test it from
your side: send an error as the tool result and add a scenario for the turn that
follows.

```yaml
- name: order-apology
  match: { content_contains: order, turn_number: 2 }
  response:
    content: "Sorry, I can't reach the order system right now."
```

Use it in place of `order-done`, or in an agent of its own. Both match the same turn, so
only the first one in a file would ever answer.

[Testing AI agents](testing-agents.md) shows full patterns for this.

## Common problems

| Symptom | Cause |
|---|---|
| The agent asks for the same tool forever | Your code does not send back the assistant message that holds the call, or adds a user message after the result. Fix that, or send a session id and match on `turn_number` |
| `tool_call references undefined tool`, and the agent does not load | A scenario calls a tool that is not listed under `spec.tools` |
| No tool call in the reply | An earlier scenario matched first, or the request set `tool_choice: "none"` |

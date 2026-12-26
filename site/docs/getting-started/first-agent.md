# Build your first agent

In this tutorial you write a mock travel assistant one feature at a time: fixed
answers, templates, a tool call, a multi-turn conversation, streaming, and an
injected failure. At the end you have a test suite that proves it works.

You need the `mockagents` binary ([installation](installation.md)) and `curl`.
Allow about ten minutes.

## 1. Start with one answer

Create a project folder and one file:

```bash
mkdir -p travel/agents && cd travel
```

```yaml title="agents/travel.yaml"
apiVersion: mockagents/v1
kind: Agent
metadata:
  name: travel-assistant
  description: Mock travel assistant
spec:
  protocol: openai-chat-completions
  model: travel-bot
  behavior:
    scenarios:
      - name: default
        response:
          content: "I can help with flights and weather."
```

Check it, then start the server with `--watch` so later edits load by themselves:

```bash
mockagents validate agents
mockagents start --watch
```

Leave it running and use a second terminal for the requests:

```bash
curl -s http://127.0.0.1:8080/v1/chat/completions \
  -d '{"model":"travel-bot","messages":[{"role":"user","content":"hi"}]}'
```

The reply is an ordinary Chat Completions object whose message content is
`I can help with flights and weather.`

## 2. React to what the user says

Replace the `scenarios` list. The new scenarios go **above** the default:

```yaml
    scenarios:
      - name: greeting
        match:
          content_regex: '(?i)my name is (?P<name>\w+)'
        response:
          content: 'Welcome, {{ index .Match "name" | title }}! Where to?'
      - name: default
        response:
          content: "I can help with flights and weather."
```

`content_regex` captures the name, and the [template](../guides/response-templates.md)
prints it. Save the file and try it:

```bash
curl -s http://127.0.0.1:8080/v1/chat/completions \
  -d '{"model":"travel-bot","messages":[{"role":"user","content":"Hi, my name is ada"}]}'
```

You get `Welcome, Ada! Where to?`

## 3. Call a tool

Declare the tool under `spec.tools`, then ask for it from a scenario. This is the
whole file so far:

```yaml title="agents/travel.yaml"
apiVersion: mockagents/v1
kind: Agent
metadata:
  name: travel-assistant
  description: Mock travel assistant
spec:
  protocol: openai-chat-completions
  model: travel-bot
  tools:
    - name: get_weather
      description: Current weather for a city
      parameters:
        type: object
        properties:
          city: { type: string }
        required: [city]
      responses:
        - match: { city: Paris }
          response: { temp_c: 18, sky: clear }
        - default: true
          error: { code: UNKNOWN_CITY, message: "No data for that city" }
  behavior:
    scenarios:
      - name: greeting
        match:
          content_regex: '(?i)my name is (?P<name>\w+)'
        response:
          content: 'Welcome, {{ index .Match "name" | title }}! Where to?'
      - name: weather
        match:
          content_contains: weather
        response:
          content: "Let me check the weather in Paris."
          tool_calls:
            - name: get_weather
              arguments: { city: Paris }
      - name: default
        response:
          content: "I can help with flights and weather."
```

```bash
curl -s http://127.0.0.1:8080/v1/chat/completions \
  -d '{"model":"travel-bot","messages":[{"role":"user","content":"weather in Paris?"}]}'
```

The response now has `finish_reason: "tool_calls"` and a `get_weather` call with
`{"city":"Paris"}`. In a real test your application would run the tool and send
the result back.

The `responses` under the tool are *simulated results*. They drive test-suite
assertions such as `tool_error`. They are not sent to a provider client, because
a real model never runs your tools either.

## 4. Hold a conversation

Give the assistant a second turn. Add these two scenarios above `default`:

```yaml
      - name: book-confirm
        match:
          content_contains: book
          turn_number: 2
        response:
          content: "Booked. Your reference is TRV-{{ .TurnNumber }}00."
      - name: book
        match:
          content_contains: book
        response:
          content: "Which date?"
```

Turns are counted per session, so send a session id:

```bash
for i in 1 2; do
  curl -s http://127.0.0.1:8080/v1/chat/completions \
    -H 'X-Session-Id: trip-1' \
    -d '{"model":"travel-bot","messages":[{"role":"user","content":"book a flight"}]}'
  echo
done
```

The first answer is `Which date?` and the second is
`Booked. Your reference is TRV-200.`

## 5. Stream it

Add a `streaming` block under `behavior`, next to `scenarios`:

```yaml
    streaming:
      enabled: true
      chunk_size: 2
      ttft_ms: 200
      tokens_per_sec: 20
```

```bash
curl -sN http://127.0.0.1:8080/v1/chat/completions \
  -d '{"model":"travel-bot","stream":true,"messages":[{"role":"user","content":"hi"}]}'
```

Chunks arrive after a 200 ms pause, two words at a time. The client decides
whether to stream; this block only controls the pace. See
[Streaming](../guides/streaming.md).

## 6. Make it fail

The most useful thing a mock can do is fail on purpose. Add a `chaos` block, also
under `behavior`:

```yaml
    chaos:
      errors:
        fail_first: 1
        status_code: 503
        message: "Service warming up"
```

```bash
for i in 1 2; do
  curl -s -o /dev/null -w '%{http_code}\n' http://127.0.0.1:8080/v1/chat/completions \
    -d '{"model":"travel-bot","messages":[{"role":"user","content":"hi"}]}'
done
```

This prints `503`, then `200`. The first request fails and every later one succeeds,
which is exactly what you need to test a retry. [Chaos and fault
injection](../guides/chaos.md) covers rate limits, latency, and dropped connections.

Delete the `chaos` block before the next step. Setting `enabled: false` is not
enough: a block with an `errors`, `latency`, `rate_limit`, or `connection`
section stays active.

## 7. Write down what you expect

Keep the two booking scenarios from step 4 in `agents/travel.yaml`. If you copied
the complete file from step 3, add those rules before testing. Save the suite
below as `agents/travel-suite.yaml`. Run the test from the `travel` folder.

```yaml title="agents/travel-suite.yaml"
apiVersion: mockagents/v1
kind: TestSuite
metadata:
  name: travel-suite
spec:
  target:
    agent: travel-assistant
  cases:
    - name: greets by name
      steps:
        - { role: user, content: "Hi, my name is ada" }
      assertions:
        - { type: scenario_matched, value: greeting }
        - { type: response_contains, value: "Welcome, Ada" }
    - name: weather uses the tool
      steps:
        - { role: user, content: "weather in Paris?" }
      assertions:
        - type: tool_call
          tool: get_weather
          arguments: { city: Paris }
    - name: booking takes two turns
      steps:
        - { role: user, content: "book a flight" }
        - { role: user, content: "book it for Monday" }
      assertions:
        - { type: scenario_matched, value: book-confirm }
        - { type: response_contains, value: "TRV-200" }
```

```bash
mockagents test
```

```text
Suite: travel-suite (agent:travel-assistant)
✓   PASS  greets by name (33.783µs)
✓   PASS  weather uses the tool (21.402µs)
✓   PASS  booking takes two turns (25.01µs)
  3 passed, 0 failed in 84.21µs

Total: 3 passed, 0 failed
```

`mockagents test` runs the engine directly. It does not need the server, and it
exits non-zero when a case fails.

If the server is still watching the folder, it logs that the suite `is not an Agent`.
You can ignore that: only `mockagents test` reads suites.

## Where to go next

- Test your own code against this agent: [Testing AI agents](../guides/testing-agents.md)
- Every assertion type: [Test suites](../guides/test-suites.md)
- Every field: [YAML schema](../guides/yaml-schema.md)
- Run the suite on each pull request: [Test in CI](ci.md)

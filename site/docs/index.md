# MockAgents

**Test AI agents without calling a real model.**

MockAgents is a local server that speaks the same APIs as OpenAI, Anthropic, Google Gemini,
Amazon Bedrock, and Ollama. You decide in a YAML file what it answers. Your code keeps its
normal SDK; only the base URL changes.

- **Free and offline.** No provider account, no tokens, no network.
- **The same every time.** Tests stop failing because a model changed its wording.
- **Failures on request.** Rate limits, timeouts, broken streams, and made-up answers, whenever
  your test needs them.

It is one binary, open source, under Apache-2.0.

## A first look

```yaml title="agents/support.yaml"
apiVersion: mockagents/v1
kind: Agent
metadata:
  name: support
spec:
  protocol: openai-chat-completions
  model: support-bot
  behavior:
    scenarios:
      - name: greeting
        match:
          content_contains: "hello"
        response:
          content: "Hello! How can I help you today?"
      - name: default
        response:
          content: "I'm here to help."
```

With the [binary installed](getting-started/installation.md), start the server:

```bash
mockagents start
```

Then call it from another terminal, after `pip install openai`:

```python title="hello.py"
from openai import OpenAI

client = OpenAI(base_url="http://localhost:8080/v1", api_key="mock")
reply = client.chat.completions.create(
    model="support-bot",
    messages=[{"role": "user", "content": "hello"}],
)
print(reply.choices[0].message.content)
# Hello! How can I help you today?
```

## Start here

| If you want to | Go to |
|---|---|
| Try it in five minutes | [Quickstart](getting-started/quickstart.md) |
| Learn by building a mock step by step | [Your first agent](getting-started/first-agent.md) |
| Understand how it works | [Core concepts](getting-started/core-concepts.md) |
| Practice with 12 guided exercises and a live server | [Developer workshop](getting-started/workshop.md) |
| Practice a feature locally and verify the result | [Hands-on labs](getting-started/labs/index.md) |
| Verify complete integrations and failure handling | [Integration projects](getting-started/feature-guides/index.md) |
| Find answers about setup, testing and common errors | [Frequently asked questions](faq.md) |
| Find the right setup for your stack | [Choose your path](getting-started/choose-your-path.md) |

## What you can do

**Mock a model.** Use the [provider guide](guides/providers/index.md) for your SDK. Answer
with [templates](guides/response-templates.md), [tool calls](guides/tool-calling.md), and
[streams](guides/streaming.md) with realistic timing. Voice applications can use the
[Realtime API](guides/realtime.md).

**Mock what is around the model.** [MCP servers](guides/mcp.md),
[A2A agents](guides/a2a.md), [vector databases](guides/vector-mock.md), and
[search and rerank](guides/search-rerank.md) services.

**Test how your code copes.** [Inject faults](guides/chaos.md),
[hallucinations](guides/hallucination-testing.md), and
[strict tool rules](guides/strict-tools.md). Run [test suites](guides/test-suites.md) and
[pipelines](guides/pipelines.md), and stop breaking changes with
[contracts](guides/contract-testing.md).

**Stay close to the real provider.** [Record real traffic](guides/record-replay.md) once and
replay it, and [detect drift](guides/provider-drift.md) between the mock and the provider.

**Share it.** Run it in [CI](getting-started/ci.md), in [Docker](getting-started/docker.md),
or as a [server for several teams](guides/multi-tenancy.md) with a
[web console](guides/web-console.md), quotas, and an audit log.

The [feature matrix](reference/feature-matrix.md) shows what is supported for each provider.

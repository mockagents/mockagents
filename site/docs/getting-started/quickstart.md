# Quickstart Guide

Get your first mock agent running in under 5 minutes.

## 1. Install MockAgents

=== "Binary (recommended)"

    [Download and verify the archive for your OS](installation.md#binary-download)
    and put the executable on your `PATH`. Open a terminal and run
    `mockagents --version`. The v0.5.0 release provides macOS and Linux builds
    for x86-64 and ARM64, and a Windows x86-64 ZIP.

=== "Go Install"

    ```bash
    go install github.com/mockagents/mockagents/cmd/mockagents@latest
    export PATH="$PATH:$(go env GOPATH)/bin"   # if it is not on PATH already

    mockagents --version
    ```

    Check the [Go setup instructions](installation.md#go-install) if you use a
    custom binary directory. A v0.5.0 binary installed this way reports
    `mockagents version dev`.

=== "Docker"

    !!! warning "No published image yet"
        `docker run mockagents/mockagents` fails today: the image is not on
        Docker Hub or GHCR. Use one of the other two tabs for this guide, or
        [build the image from a checkout](installation.md#docker). The
        [install-paths workflow](https://github.com/mockagents/mockagents/actions/workflows/install-paths.yml)
        checks every advertised install path daily.

## 2. Create a Project

```bash
mockagents init my-project
cd my-project
```

This creates:

```
my-project/
├── .mockagents.yaml        # Project settings, for reference only (see below)
├── agents/
│   └── example-agent.yaml  # Sample agent
├── tests/
│   └── example-test.yaml   # Sample test suite
└── README.md
```

No command reads `.mockagents.yaml` today, so editing the port in it changes
nothing. Use flags (`mockagents start --port 9090`) or the
[`MOCKAGENTS_*` environment variables](../reference/configuration.md).

## 3. Start the Mock Server

```bash
mockagents start --agents-dir agents
```

Check the startup log for `example-agent` and the listening address.
Keep the process running. In a second terminal on the same machine, check readiness
with `curl -fsS http://127.0.0.1:8080/api/v1/ready`. In PowerShell, use
`Invoke-RestMethod http://127.0.0.1:8080/api/v1/ready`. Look for `"status": "ready"`
in the JSON or `ready` in the PowerShell status column.

The local interaction and audit databases default to the current directory.
Exclude `.mockagents*.db*` from version control. Use synthetic requests because
[interaction logs](../guides/interaction-logs.md) include bodies by default.

## 4. Send Your First Request

The curl and PowerShell examples need no Python packages. For a Python SDK,
create a virtual environment with `python -m venv .venv` in `my-project`,
then activate it with `source .venv/bin/activate` on macOS or Linux, or
`.\.venv\Scripts\Activate.ps1` in PowerShell. Use `python3` for `python` if needed.

=== "curl"

    ```bash
    curl -s http://127.0.0.1:8080/v1/chat/completions \
      -H "Content-Type: application/json" \
      -d '{
        "model": "gpt-4o",
        "messages": [{"role": "user", "content": "hello"}]
      }'
    ```

=== "PowerShell"

    ```powershell
    $body = @{
        model = "gpt-4o"
        messages = @(@{ role = "user"; content = "hello" })
    } | ConvertTo-Json -Depth 4
    $reply = Invoke-RestMethod -Method Post -Uri "http://127.0.0.1:8080/v1/chat/completions" -ContentType "application/json" -Body $body
    $reply.choices[0].message.content
    ```

=== "OpenAI SDK (Python)"

    ```bash
    pip install openai
    ```

    ```python
    import openai

    client = openai.OpenAI(
        base_url="http://127.0.0.1:8080/v1",
        api_key="mock"  # Any string works
    )

    response = client.chat.completions.create(
        model="gpt-4o",
        messages=[{"role": "user", "content": "hello"}]
    )
    print(response.choices[0].message.content)
    ```

=== "Anthropic SDK (Python)"

    ```bash
    pip install anthropic
    ```

    ```python
    import anthropic

    client = anthropic.Anthropic(
        base_url="http://127.0.0.1:8080",   # no /v1 here
        api_key="mock"
    )

    message = client.messages.create(
        model="gpt-4o",
        max_tokens=1024,
        messages=[{"role": "user", "content": "hello"}]
    )
    print(message.content[0].text)
    ```

Look for this reply from the `greeting` scenario. With curl, read `choices[0].message.content` in the JSON.

```
Hello! I'm your mock assistant. How can I help?
```

Try `"give me some info"` to get a tool call, or anything else to get the
default reply. Edit the YAML, restart the server, and the answer changes.

## 5. Write a Test

You can stop the server from step 3. Every option below starts its own engine.

### Without writing code

The project already has a test suite. Run it:

```bash
mockagents test --agents-dir agents tests/example-test.yaml
```

```
Suite: example-tests (agent:example-agent)
✓   PASS  greeting-welcomes (24.185µs)
✓   PASS  info-calls-tool (10.982µs)
✓   PASS  default-fallback (1.846µs)
  3 passed, 0 failed in 47.661µs

Total: 3 passed, 0 failed
```

### With pytest

The Python SDK registers a pytest plugin. Its `mockagents` fixture starts and
stops a server for you and points the provider SDKs at it — no import, no
conftest, no fixture wiring.

First tell the SDK which server binary to run. It does not search `PATH`:

=== "Binary in /usr/local/bin"

    Nothing to do. The SDK looks in `/usr/local/bin`, `/usr/bin` and the
    Homebrew directories by itself.

=== "macOS or Linux"

    ```bash
    export MOCKAGENTS_BINARY="$(command -v mockagents)"
    ```

=== "Windows PowerShell"

    ```powershell
    $env:MOCKAGENTS_BINARY = (Get-Command mockagents.exe).Source
    ```

Do this before you install the SDK. The package adds its own `mockagents` command to
the environment, which would be found instead. In a new terminal, set the variable
before you activate the environment.

The SDK is not on PyPI yet, so install it from the Git repository, in the virtual
environment from step 4 (or a new one):

```bash
pip install "mockagents @ git+https://github.com/mockagents/mockagents.git#subdirectory=sdk/python"
pip install pytest openai
```

Create the test:

```python title="test_agent.py"
def test_greeting(mockagents):
    from openai import OpenAI            # your real app code, unchanged:
    reply = OpenAI().chat.completions.create(
        model="gpt-4o",
        messages=[{"role": "user", "content": "hello"}],
    )
    assert "How can I help" in reply.choices[0].message.content
```

```console
$ pytest -q
.                                                                        [100%]
1 passed in 2.00s
```

The fixture reads `./agents` by default — the directory `mockagents init` just
created. Point it elsewhere with `--mockagents-agents-dir`, `MOCKAGENTS_AGENTS_DIR`,
or the `mockagents_agents_dir` ini option.

!!! note "If you see `BinaryNotFoundError`"
    The SDK did not find a server binary in a location it trusts. Set
    `MOCKAGENTS_BINARY` in the terminal running pytest. See [binary discovery](installation.md#how-the-sdks-find-the-binary) for version and cache details.

### Assert the trajectory, not just the text

The reason to reach for MockAgents in a test is to check the *shape* of what the
agent did. This needs an agent that calls tools, so fetch one from the
repository into a directory of its own:

```bash
mkdir -p routing-agent
curl -fsSL -o routing-agent/tool-routing-agent.yaml \
  https://raw.githubusercontent.com/mockagents/mockagents/main/examples/tool-routing-agent.yaml
```

`mockagents_client` is a second fixture bound to the same server:

```python title="test_trajectory.py"
from mockagents import Scenario, expect, run_scenario

def test_support_flow(mockagents_client):
    result = run_scenario(mockagents_client, Scenario(
        name="support",
        steps=[
            {"role": "user", "content": "what's the weather in London?"},
            {"role": "user", "content": "and where is my order?"},
        ],
    ))
    expect(result).to_have_tool_call_sequence(["get_weather", "search_orders"])
    expect(result).to_have_tool_call_count(2)
    expect(result).to_have_tool_call("get_weather", {"city": "London"})
```

```console
$ pytest -q --mockagents-agents-dir routing-agent test_trajectory.py
1 passed in 0.12s
```

The flag matters: without it the test runs against `./agents`, whose agent has no
`get_weather` tool, and fails.

`to_have_tool_call_sequence` reads the aggregate across every turn and compares
for **full equality** — an unexpected extra call fails it. That is deliberately
the same semantics as the `tool_call_sequence` assertion in `kind: TestSuite`
YAML, so a check moves between your test file and `mockagents test` unchanged.

!!! warning "One `spec.model`, one agent"
    Over the provider HTTP surfaces an agent is selected by `spec.model` —
    there is no agent-name header. The scaffolded `example-agent` and
    `tool-router` both declare `model: gpt-4o`, so dropping both in one
    directory makes `model: "gpt-4o"` resolve to whichever name sorts first
    (the server logs a `model claimed by multiple agents` warning naming the
    winner). Give each agent a distinct `spec.model`, or keep them in separate
    directories.

### Without pytest

If you are not on pytest, drive the server yourself — same assertions:

```python
from mockagents import MockAgentServer, expect

with MockAgentServer(agents_dir="./agents") as server:
    response = server.client().chat(
        messages=[{"role": "user", "content": "hello"}],
        model="gpt-4o",
    )
    expect(response).to_have_response_containing("How can I help")
    expect(response).to_have_status(200)
```

### TypeScript

`setupMockAgents()` is the same idea for Vitest or Jest — one server per test
file, provider env vars patched and restored. The npm packages are not published
yet either; [install them from a checkout](../sdk/typescript-sdk.md#install)
first. Install the provider SDK with `npm install -D openai` and set
`MOCKAGENTS_BINARY` as shown for Python. Before running the test, create
`routing-agent` with the single fixture shown in the pytest example above.

```ts title="agent.test.ts"
import { Scenario, expect as expectAgent, runScenario } from "@mockagents/sdk";
import { setupMockAgents } from "@mockagents/vitest";
import { expect, test } from "vitest";

const mock = setupMockAgents({ agentsDir: "./routing-agent" });

test("greeting", async () => {
  const { OpenAI } = await import("openai");
  const reply = await new OpenAI().chat.completions.create({
    model: "gpt-4o",
    messages: [{ role: "user", content: "hello" }],
  });
  expect(reply.choices[0].message.content).toContain("How can I help");
});

test("support flow", async () => {
  const result = await runScenario(mock.client, new Scenario({
    name: "support",
    steps: [
      { role: "user", content: "what's the weather in London?" },
      { role: "user", content: "and where is my order?" },
    ],
  }));
  expectAgent(result)
    .toHaveToolCallSequence(["get_weather", "search_orders"])
    .toHaveToolCallCount(2);
});
```

Run it with `npx vitest run`. Both tests use the `routing-agent` directory from
the previous section.

## Next Steps

- [Testing AI Agents](../guides/testing-agents.md) — tool-call and MCP cookbooks
- [Drop-in Recipes](../guides/drop-in-recipes.md) — one-line setup for other SDKs and frameworks
- [CLI Reference](../guides/cli-reference.md) — All commands and flags
- [YAML Schema](../guides/yaml-schema.md) — Agent definition reference
- [Python SDK Guide](../sdk/python-sdk.md) — Client, server, assertions
- [TypeScript SDK Guide](../sdk/typescript-sdk.md) — Same API in TS
- [Management API](../guides/management-api.md) — REST endpoints

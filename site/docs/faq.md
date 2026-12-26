# MockAgents FAQ

MockAgents lets you give an application predictable replies from a model, tool server or retrieval service. You choose the reply or failure in a file, run the service locally and point your client at it.

| I want to… | Start with |
| --- | --- |
| Decide what to mock and what to test live | [Choosing what to test](#choosing-what-to-test) |
| Try a working example or open the workshop | [Getting started](#getting-started) |
| Connect an SDK or fix a wrong reply | [Clients and routing](#clients-and-routing) |
| Write a rule or keep conversations separate | [Scenarios and state](#scenarios-and-state) |
| Test a tool call, a pipeline or a retrieval step | [Tools and workflows](#tools-and-workflows) |
| Catch bad answers, interrupted streams and retries | [Failures and recovery](#failures-and-recovery) |
| Repeat a test in CI or replay a recording | [Testing and replay](#testing-and-replay) |
| Run a shared server and protect test data | [Deployment and data](#deployment-and-data) |
| Diagnose an error or report a bug | [Troubleshooting and support](#troubleshooting-and-support) |

## Choosing what to test

### When is MockAgents useful?

Use it when a test needs a particular event on demand. For example, a refund assistant might receive an invalid order ID, wait too long for a tool or receive a plausible but incorrect refund amount. You can arrange each event and check whether the app asks for clarification, retries or blocks the refund.

### What does a passing test prove?

It proves the assertions you made for the inputs you supplied. A test that checks the message “Refund blocked” can still miss an accidental payment. Point the payment client at a test double and assert that it received **zero** calls. Use a separate evaluation with a real model to measure how often it chooses the right action.

### Can I use it offline and without a provider account?

Yes. After installation, local scenarios and strict replay work without a provider account. Supply dummy credentials if your SDK requires them on a local, single-user server. Install dependencies in advance and check every outbound client, including tools and fallback providers. For an offline CI job, block external network access and allow the local test services.

### Do I need to change my application or use a MockAgents SDK?

Usually you can keep your provider SDK and configure a test endpoint and credentials. If your app constructs clients internally, make the endpoint configurable. The [Python](sdk/python-sdk.md), [TypeScript](sdk/typescript-sdk.md) and [Go](sdk/go-sdk.md) helpers are optional. Start with a [drop-in recipe](guides/drop-in-recipes.md) for your stack.

### Is MockAgents open source?

Yes. The repository uses the [Apache 2.0 license](https://github.com/mockagents/mockagents/blob/main/LICENSE). Running local fixtures incurs no model-provider charges. Recording real upstream calls can incur charges.

## Getting started

### How do I run a first test on Windows, macOS or Linux?

[Install the CLI](getting-started/installation.md) and make sure `mockagents --version` works in a new terminal. On Windows, put the folder containing `mockagents.exe` on `PATH`. Check that `mockagents init --list-templates` includes `customer-support`. Choose a directory where `faq-demo` does not already exist.

```sh
mockagents init faq-demo --template customer-support
cd faq-demo
mockagents validate agents
mockagents test --agents-dir agents tests
mockagents start --agents-dir agents
```

The starter includes one support agent and six test cases. The suite runs in process. The last command starts the HTTP server and keeps the terminal busy. Leave it running for the next example.

### How do I know my client reached the right mock?

Save this as `check.py` and run `python check.py` in a second terminal. It uses only the Python 3 standard library. The example assumes the default local server and the unmodified starter above.

```python
import json
from urllib.request import Request, urlopen


def ask(text):
    body = {"model": "gpt-4o", "messages": [{"role": "user", "content": text}]}
    request = Request(
        "http://127.0.0.1:8080/v1/chat/completions",
        data=json.dumps(body).encode(),
        headers={"Content-Type": "application/json"},
    )
    with urlopen(request, timeout=5) as response:
        return json.load(response)["choices"][0]["message"]["content"]


assert "30 days" in ask("I want a refund")
assert "Ticket #4821" in ask("I want a refund. Can I speak to a human?")
print("Refund policy and human escalation both passed.")
```

The second request contains both `refund` and `human`. The `escalate` rule appears above `refund-policy` in `agents/support-agent.yaml`, so it wins. The ticket number is scripted. No ticket was created. Try the same pair through your application and compare the [interaction logs](guides/interaction-logs.md).

### Why does the workshop address fail when I open it from GitHub?

The website hosts the [workshop instructions](getting-started/workshop.md). An address beginning with `127.0.0.1` points to the computer running your browser. From the repository root, after the workshop prerequisites are installed, run `python demo/workshop/workshop.py`. Keep it running and open the address printed after **Workshop ready at** on that computer. If the port is busy, add `--port 7072`.

### Which interface should I open?

| Goal | What to run or open |
| --- | --- |
| Send model requests from your code | `mockagents start` serves the API on port `8080` by default. |
| Trace a request through a working application | The [workshop](getting-started/workshop.md) runs on port `7071` by default and prints its own API address. |
| Practice one feature at a time | The [hands-on labs](getting-started/labs/index.md) have their own setup and fixtures. |
| Manage agents and inspect calls visually | Start the [web console](guides/web-console.md) separately and point it at your API server. |

### Why is a command or field in the docs missing from my installation?

The website follows `main`. Compare `mockagents --version` and the command's `--help` output with the [changelog](https://github.com/mockagents/mockagents/blob/main/CHANGELOG.md). If a feature is under **Unreleased**, use the matching source revision or choose a feature supported by your installed version.

## Clients and routing

### Which base URL should I give my SDK?

For a server running on the same machine with default settings, use the following values. Change the host and port together if you moved the server.

| Client | Setting | Value |
| --- | --- | --- |
| [OpenAI](guides/providers/openai.md) | `base_url` | `http://127.0.0.1:8080/v1` |
| [Azure OpenAI](guides/providers/azure-openai.md) | `azure_endpoint` | `http://127.0.0.1:8080` |
| [Anthropic](guides/providers/anthropic.md) | `base_url` | `http://127.0.0.1:8080` |
| [Gemini](guides/providers/gemini.md) | `http_options.base_url` | `http://127.0.0.1:8080` |
| [Bedrock](guides/providers/bedrock.md) | `endpoint_url` | `http://127.0.0.1:8080` |
| [Ollama](guides/providers/ollama.md) | `host` | `http://127.0.0.1:8080` |

The SDK adds the endpoint path. For example, the OpenAI client should send chat requests to `/v1/chat/completions`. A doubled `/v1/v1/` in a request points to a base URL problem.

### Will every operation in my SDK work?

Check the [feature matrix](reference/feature-matrix.md) for the exact operation. For example, use Bedrock Converse and Ollama chat. A successful chat request tells you little about a separate embeddings, batch or streaming path. Exercise each operation your application uses.

### Which name do I send as the model?

Set your client's model to `spec.model`, such as `gpt-4o` in the starter. Use `metadata.name`, such as `support-agent`, for management operations and pipeline references. Compare `GET /v1/models` with `GET /api/v1/agents` to check what the server loaded.

### Why did a misspelled model still get a response?

An anonymous provider request can fall back to the only visible agent, even when the model name is wrong. Requests bound to a tenant skip that fallback. Give each fixture a distinct name and model, check the logged agent and use multiple visible agents when testing unknown-model errors. On a [shared server](guides/multi-tenancy.md), check which agents your key can see.

### How can I tell whether my application bypassed the mock?

Send a distinctive synthetic input through the application. Look for the request in the mock's logs and check the matched scenario. Then change the scripted reply, reload the fixture and confirm the application reacts. If nothing changes, inspect cached results, fallback clients and the endpoint actually passed to the SDK.

## Scenarios and state

### What goes in a fixture file?

A fixture describes the behavior you want to reproduce. Start with one YAML document per file, `apiVersion: mockagents/v1`, a `kind`, `metadata.name` and a `spec`. Use `Agent` for model replies and `TestSuite` for assertions. The [document kinds](reference/document-kinds.md) reference covers pipelines, protocol servers and retrieval services.

### Why did the wrong scenario match?

Rules run from top to bottom. The first matching scenario wins. Text conditions inspect the latest user message. Put specific cases above broader ones, then put a response without `match` last as the default. Try a prompt that matches both rules, as in the refund example, and one that matches neither.

### When should I use a substring, a regular expression or a template?

Use `content_contains` for a simple case-insensitive phrase. Use `content_regex` for a pattern such as an order number. Regex matching is case-sensitive unless you opt in with `(?i)`. Use a [response template](guides/response-templates.md) to include a value from the request in your reply. Validate changes with `mockagents validate agents`.

### Why did my edit have no effect?

Start with `mockagents start --agents-dir agents --watch`. Only top-level agent files are watched. An invalid edit leaves the previous agent running, so read the server warning. Restart after changing a pipeline, vector collection or search service. See [managing agents](guides/managing-agents.md).

### Why does every request look like turn one?

For chat requests, reuse the same `X-Session-Id` header for one conversation. Turns count requests to an agent. Sending several messages in one request still counts as one turn. Keep sending the history your client needs. The Responses API can also link turns using `previous_response_id` or a conversation. See the [state lab](getting-started/labs/state.md).

### How do I keep parallel tests independent?

Use a fresh [session ID](guides/sessions.md) per test. Fault counters, files and mutable collections can still be shared. Give each worker its own server, port and data directory when a test changes shared state or assumes that the next request will be the first.

## Tools and workflows

### Who actually runs a tool when the model requests it?

Your application decides whether to execute the call. In the support starter, ask about an order and inspect the requested `lookup_order` arguments. Validate the order ID, call a safe test implementation and return the result with the original call ID. Bound the number of iterations so a repeated request cannot create an endless loop. See [tool calling](guides/tool-calling.md).

### Why did the second tool request return 400?

Check that each result refers to a call the previous response actually made. With [strict tools](guides/strict-tools.md) enabled, an invalid exchange can fail before the next scenario runs. The [Stock dispatch exercise](getting-started/workshop.md) lets you compare a mismatched ID with a successful exchange.

### Should I use MCP, A2A or a pipeline?

| What your application does | How to exercise it |
| --- | --- |
| Discovers tools and calls them over the Model Context Protocol | Run [`mockagents mcp`](guides/mcp.md) with an `MCPServer` fixture. The default HTTP endpoint is `/mcp` on port `8081`. Stdio is also available. |
| Discovers another agent and follows its task | Run [`mockagents a2a`](guides/a2a.md) with an `A2AServer` fixture. Start with `/.well-known/agent-card.json` on port `8083`. |
| Runs a defined series of mock agents or selects a branch | Load a [pipeline](guides/pipelines.md) with `mockagents start` and call `POST /api/v1/pipelines/{name}/run`. |

### Why did my pipeline skip a step?

Check the node's `ref` against the agent name and inspect the previous node's output. In a graph, `when_contains` is case-sensitive. A router returning `Billing` can skip an edge looking for `billing`. Assert which nodes ran as well as the final answer.

### Can I test retrieval-augmented generation without a live database?

Yes. Seed a [vector collection](guides/vector-mock.md) with known records or script [search and reranking](guides/search-rerank.md). Check which document IDs reach the prompt, then test an empty result and a misleading top hit. Use real embeddings and a representative corpus to measure semantic relevance.

## Failures and recovery

### How can I make a retry test repeatable?

Set `spec.behavior.chaos.preset` to [`flaky`](guides/chaos.md). It returns 503 on the first two requests to the agent, then allows normal behavior. Count actual HTTP attempts. An SDK with automatic retries can return a successful reply on your first application call. Reload the agent or start a fresh server before repeating the test.

### How do I test a hallucination or a refusal?

Choose a fact your application can verify, such as an invoice total. Script a syntactically valid answer for ten times that amount and assert that payment stays blocked. Test a refusal and malformed JSON separately. Each requires a different response from the application. See [hallucination testing](guides/hallucination-testing.md) and the [structured output lab](getting-started/labs/structured.md).

### Why did my stream fail after an HTTP 200?

The status arrives before the stream finishes. For an OpenAI chat stream, check the finish reason and the final `[DONE]` marker on the wire. If your SDK consumes that marker, check its completion or error signal. Simulate an interruption and verify the app discards partial tool arguments. See [streaming](guides/streaming.md) and the [Realtime WebSocket guide](guides/realtime.md).

### Can a completed batch contain failed requests?

Yes. Read both the output and the error results. Match each row to its input by `custom_id`, check for missing or duplicate IDs and retry only eligible failures. The [batch lab](getting-started/labs/batch.md) walks through individual results.

### Can I estimate production latency or cost from these runs?

Use [load tests](guides/load-testing.md) to measure your application's concurrency, timeouts and backpressure under the delays you choose. Mock timings reflect those settings and the test environment. [Token counts and costs](guides/costs-and-quotas.md) are estimates. Compare against provider measurements before planning capacity or budgets.

## Testing and replay

### Which checks belong in CI?

| Check | What it tells you |
| --- | --- |
| `mockagents validate agents` | The CLI can load the fixture definitions. |
| `mockagents test --agents-dir agents tests` | The fixture or pipeline satisfies the assertions in your [test suites](guides/test-suites.md). |
| Your app's tests against the running server | Client configuration, parsing, retries and application actions work together. |
| [Contract diff](guides/contract-testing.md) | The change affects a declared behavior that consumers may depend on. |
| [Provider drift checks](guides/provider-drift.md) | The comparison shows where the SDK, provider and mock disagree on response structure. |

Pin the CLI version, wait for `GET /api/v1/ready` before application tests and fail the job on a nonzero test exit. Add `--format junit` to the suite command if your [CI system](getting-started/ci.md) collects JUnit reports.

### Should I write YAML or record traffic?

Write scenarios for errors or branches you want to control. Use a cassette (a file of recorded interactions) when a real exchange has a response shape you need to preserve. `mockagents record` contacts a real upstream. Use synthetic inputs, enable `--redact` and inspect the cassette for secrets and personal data before sharing it.

### How do I prevent a replay miss from calling a live service?

Run `mockagents replay --cassette cassette.jsonl --strict` with a reviewed cassette. Strict mode rejects upstream and record-on-miss settings and returns 503 for an unmatched request. Default replay returns 404 for a miss. Point the client at the replay server and disable application-level fallbacks too.

### Why did replay miss a request that looks identical?

Compare the request path and body with the recording. Look for changing fields such as `seed` or `temperature`. Use `--match-ignore` only for a top-level field that the test deliberately ignores. If redaction masked part of the recorded request, matching stays exact and this flag has no effect. See [record and replay](guides/record-replay.md).

## Deployment and data

### Why can my host reach the server but my container cannot?

Loopback inside a container refers to that container. On a shared Compose network, use the MockAgents service name and container port. For a server on the host, check whether your runtime supports `host.docker.internal` and whether the server listens on a reachable interface. Keep published ports private. See [Docker setup](getting-started/docker.md).

### Can several teams share one server?

Yes. Start with the [team server guide](getting-started/team-server.md). Default local mode allows management writes without authentication. Before sharing, restrict network access, use TLS, protect the console and enable multi-tenancy with `MOCKAGENTS_MULTI_TENANT=1`. Give each team a key with the least privileges it needs. Review the [security checklist](guides/security.md).

### Why can a request with an unknown key still get a model reply?

In [multi-tenant mode](guides/multi-tenancy.md), model requests with missing or unknown tenant credentials can reach shared agents as anonymous traffic. Use tenant-owned fixtures for private behavior and require authentication at the network boundary. Management routes enforce their own key and role checks.

### Are prompts and responses stored?

Interaction logs keep full bodies by default. Set `MOCKAGENTS_LOG_BODIES=none` before startup to omit bodies from new entries. The `sanitized` option masks selected patterns and can leave personal data visible. Querying with `fields=meta` only changes what you retrieve. Review existing logs, cassettes and CI artifacts separately.

### What survives a restart?

Keep fixture files and a writable [data directory](reference/configuration.md) on persistent storage if you need them after replacing a container. The default local interaction database is `.mockagents.db` in the working directory. Sessions and in-memory conversation state disappear on restart. Route a conversation to one replica. Even when you share the tenancy database through Postgres, each replica keeps its own interaction log and conversation state. See [deployment](guides/deployment.md) and [operations](guides/operations.md).

### How do I monitor a running server?

Use `GET /api/v1/health` for liveness and `GET /api/v1/ready` for readiness. Add a small request against a known fixture to catch a healthy server loaded with the wrong data. For trends, see [Prometheus metrics and tracing](guides/observability.md).

## Troubleshooting and support

### What should I check first when a request fails?

Check the server address, the actual request path and the response body. A status code can come from an intentional fault, a provider adapter or an access rule.

| Symptom | First check |
| --- | --- |
| Connection refused | Confirm the process is running on the host and port your client uses. |
| Only `example-agent` responds | Check the working directory and pass `--agents-dir agents` explicitly. |
| `400` or an unknown field | Validate the fixture and compare the request with the provider's expected format. |
| `401` or `403` | Check required provider headers, the tenant key and its role. Anthropic expects `x-api-key` even locally. |
| `404` | Check the SDK base URL, loaded model and replay matches. |
| `402` or `429` | Check [spend and rate limits](guides/costs-and-quotas.md), then any configured fault. |
| `503` | Check readiness, injected failures and strict replay misses. |

### Where can I see which rule answered?

On a local server, request `GET /api/v1/logs?limit=5&fields=meta`. You can also run `mockagents logs --since 10m` from the server's working directory. Find the entry by agent and time, then read `scenario_name`. In the starter, expect `escalate` for the second request. A value of `_fallback` means no scenario matched and there was no default. See [interaction logs](guides/interaction-logs.md) for filters and storage settings.

### Where can I get help or report a problem?

Check [troubleshooting](guides/troubleshooting.md) first. Ask usage questions in [Discussions](https://github.com/mockagents/mockagents/discussions). For a reproducible bug, [open an issue](https://github.com/mockagents/mockagents/issues/new/choose) with your CLI and SDK versions, a minimal synthetic fixture and a sanitized request. Explain what you expected and what happened. Report suspected vulnerabilities privately through the [security policy](https://github.com/mockagents/mockagents/blob/main/SECURITY.md).

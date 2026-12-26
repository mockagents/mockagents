# Troubleshooting

Start with two commands. They answer most questions:

```bash
mockagents validate                          # is my YAML right?
curl -s http://127.0.0.1:8080/api/v1/ready   # is the server up, with agents loaded?
```

Then look at the server log. Each request prints a `scenario matched` line with the agent,
the scenario, and the turn.

## Wrong answer

**I get `Mock response from <name>`.**
No scenario matched and the agent has no default. Add a scenario without `match`, or check
your rule against the *latest user message*. System prompts are not searched.

**A different scenario answers.**
The first match wins. Move the narrow scenario above the broad one. The log shows which one
matched.

**`turn_number: 2` never matches.**
Send an [`X-Session-Id`](sessions.md) header. Without it every request is turn 1.

**`content_regex` does not match, but the text is there.**
It is case-sensitive. Start the pattern with `(?i)`. In YAML, put patterns in single
quotes, so that `\d` stays `\d`.

**The wrong agent answers.**
Agents are chosen by the `model` in the request. Two agents with the same `spec.model`
clash, and the first name in the alphabet wins. `mockagents validate` warns about it.

**My edit has no effect.**
Start the server with `--watch`, and check the log for a validation warning: an invalid
file is ignored. Pipelines, search services, and vector collections need a restart.

**My agents are missing and only `example-agent` answers.**
The server found no `./agents` folder and serves its built-in example instead. The log says
`no agents directory found`. Start it in your project folder, or pass `--agents-dir`; a
folder given without the flag is ignored. Agents that you add to such a server are lost when
it stops.

## Errors

| Message | Cause and fix |
|---|---|
| `404 page not found` | Wrong base URL. OpenAI needs `/v1` at the end; Anthropic, Gemini, Bedrock, and Ollama must not have it |
| `404 page not found` with the Google SDK and a correct base URL | MockAgents 0.5.0 or older with version 3 of the SDK. Upgrade, or see [Gemini](providers/gemini.md#connect) |
| `agent not found: "gpt-4o" (available: [...])` | No agent has this `spec.model`. The list shows agent *names*; `GET /v1/models` lists the models |
| `401 authentication_error` from `/v1/messages` | Anthropic's API needs a key. Send any text as `x-api-key` |
| `401` from `/api/v1/...` | The server is in [multi-tenant mode](multi-tenancy.md). Send an API key |
| `403 role ... is insufficient` | The key's role is too low. The message names the one you need |
| `402 spend_quota_exceeded`, `429 rate_limit_exceeded` | The tenant hit its [quota](costs-and-quotas.md) |
| `unknown field "..."` | A misspelled or misplaced key. The error gives the line and a suggestion |
| `... is not supported on "tool_call_count"` (or another assertion type) | A test-suite assertion sets a field that its type does not use. Remove it, or use a [type that does](test-suites.md#assertions) |
| `no valid agent definitions found in ...` | The folder exists but holds no valid agent. Run `mockagents validate` on it |
| `agents directory "...": ... no such file or directory` | The folder that you named does not exist, or you used `--watch` without an `./agents` folder |
| `interaction logging disabled` | The data directory is not writable. Set `MOCKAGENTS_DATA_DIR` |
| `address already in use` | Another program uses the port. Use `--port`, or stop the other one |

## Connection

**The website opens, but a local address refuses the connection.**
The website hosts static guides. Start the [API](../getting-started/quickstart.md#3-start-the-mock-server)
or the [workshop](../getting-started/workshop.md) on your own machine and keep
that terminal open. Use the address printed by the process. On a second machine
or phone, loopback points back to that device. When `localhost` resolves to
IPv6 first, use `127.0.0.1` for the default IPv4 listener.

**Works with `curl` on the host, not from a container.**
Inside a container, `localhost` is the container. Use the service name in Compose, or
`host.docker.internal` with Docker Desktop if the host listener is reachable.
See [container networking](../getting-started/docker.md) before changing the bind address.

**Calls still reach the real provider.**
The environment variable was set after the client was created, or your framework builds its
own client. Pass the base URL in code. See [Framework testing](framework-testing.md).

**Requests hang or fail at random.**
Look for a `chaos` block in the agent, and for `--chaos-rate` or `MOCKAGENTS_CHAOS_RATE`.
Note that `chaos.enabled: false` does *not* switch off a block that has settings in it.
Remove the block.

## Tool calls

**My agent loops forever.**
The mock asks for the same tool again because the same scenario matches. Identical repeated
calls are dropped automatically, but calls whose arguments differ are not. Use a session and
`turn_number`. See [Tool calling](tool-calling.md).

**The simulated tool result is missing from the response.**
That is intended. Your code runs the tool; the `responses` in YAML are for test suites and
the log.

## Streaming

**All chunks arrive at once.**
A proxy is buffering. Turn that off, for example with `proxy_buffering off` in nginx. With
`curl`, use `-N`.

**`streaming.enabled: false` still streams.**
The client decides. See [Streaming](streaming.md).

## SDK helpers

**The Python or TypeScript SDK cannot find the binary.**
The SDKs do not search `PATH`. Set `MOCKAGENTS_BINARY` to the full path.

**The installer cannot find a matching release.**
An SDK built from source can be ahead of the published CLI. Set
`MOCKAGENTS_BINARY` to an [installed binary](../getting-started/installation.md#how-the-sdks-find-the-binary).

**The CLI reports no test suites.**
After `mockagents init`, run `mockagents test --agents-dir agents tests`
from the project root. The last argument selects the separate suite directory.

**Tests disturb each other.**
See [Run tests in parallel](sessions.md#run-tests-in-parallel).

## Still stuck?

Run the server with `--log-level debug` and look at the request in the
[interaction log](interaction-logs.md). To report a bug, open an
[issue](https://github.com/mockagents/mockagents/issues) with a small agent file, the
request, and the output of `mockagents --version`.

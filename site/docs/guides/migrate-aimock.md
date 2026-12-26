# Migrating from AIMock

If your tests use AIMock fixture files for LLM responses, `mockagents convert
aimock` turns the simple ones into a validated `kind: Agent` file: fixtures that
match on the user's message and return text, a refusal, or tool calls. Fixtures
that use other matchers are listed and left out, so you can port them by hand.

```bash
mkdir -p agents
mockagents convert aimock fixtures/support.json \
  --name support \
  --model gpt-4o \
  -o agents/support.yaml

mockagents validate agents/support.yaml
mockagents start --agents-dir agents
```

The output directory must already exist. An existing file is kept unless you pass
`--force`. Use `-o -` to see the generated YAML without writing a file.

## Prepare the fixture file

Three things in a valid AIMock file need changing first. The first two stop the
conversion with an error; the third can pass unnoticed:

1. **Remove fields the converter doesn't know.** One unknown field anywhere, such
   as `$comment`, `error`, `latency`, `reasoning`, `status`, or `embedding`, fails
   the whole file with `unknown field "…"`. Move fixtures that depend on those
   fields to a separate file and port them by hand.
2. **Write tool-call `arguments` as an object.** AIMock also accepts a JSON
   string; the converter doesn't.
3. **Add 1 to every `turnIndex`.** AIMock counts from 0 and MockAgents from 1, and
   the converter copies the number unchanged. `turnIndex: 0` is rejected, and any
   other value silently matches one turn too early.

## What converts

| AIMock fixture field | MockAgents field | Behavior |
|---|---|---|
| `match.userMessage: "text"` | `match.content_contains` | Literal text, compared without case |
| `match.turnIndex` | `match.turn_number` | Number copied as is; see step 3 |
| No `match` | A scenario without `match` | Becomes the default answer |
| `response.content` | `response.content` | An object becomes a JSON string |
| `response.refusal` | `response.refusal` | Copied |
| `response.toolCalls` | `response.tool_calls` | Names and argument objects copied. The tools are also declared in `spec.tools`, without a parameter schema |
| `response.finishReason` | `response.finish_reason` | Copied |

A fixture with any other matcher, including `toolName`, `toolCallId`, `context`,
`hasToolResult`, `sequenceIndex`, `model`, and `systemMessage`, is skipped with a
`skip:` line that names the field. The converter never turns one into a
catch-all scenario, because a test could then pass against the wrong response.

If every fixture is unsupported, the command fails and writes nothing. The
generated document goes through the same validator as `mockagents validate`.

!!! note "`turn_number` needs a session header"
    MockAgents counts turns per `X-Session-Id` request header. Without it, every
    request is turn 1. AIMock counts the assistant messages in the request
    instead, so multi-turn tests have to send that header, for example through
    the SDK client's default headers.

## Options

| Flag | Default | Description |
|---|---|---|
| `--name` | From the file name | Agent name |
| `--model` | `mock-agent` | Model your client requests |
| `--protocol` | `openai-chat-completions` | Also `anthropic-messages`, `google-gemini`, `ollama-chat`, `bedrock-converse` |
| `--output`, `-o` | `aimock-agent.yaml` | Output file, or `-` for stdout |
| `--force` | off | Overwrite an existing file |

Set `--model` to the model name your application sends. A request for a model no
agent has is answered with a 404.

## Point your client at MockAgents

For OpenAI-compatible clients, replace AIMock's URL with:

```bash
OPENAI_BASE_URL=http://127.0.0.1:8080/v1
OPENAI_API_KEY=mock
```

Your application code and SDK stay the same. Then work through the skipped
fixtures: write a scenario by hand where MockAgents has a
[matching rule](yaml-schema.md#match-rules), and keep the rest in the old suite.

## Troubleshooting

- **`decode AIMock fixtures: json: unknown field "…"`**: see step 1 above.
- **`turn_number must be >= 1`**: a fixture has `turnIndex: 0`; see step 3.
- **`no safely convertible AIMock fixtures`**: every fixture uses a matcher or a
  response type the converter doesn't support. The `skip:` lines say which.
- **An error that suggests `--force` although the file doesn't exist**: the output
  directory is missing. Create it first.

# Record & Replay

Record your application's real provider traffic once, then replay it forever:
same requests, same responses, with no network, no key, and no token cost. If you
already have a working flow, this is the quickest way to a deterministic test,
because you don't write any YAML.

```
record real traffic  ──►  replay offline  ──►  (optional) hand-write YAML for the cases you can't record
```

Recording works for these five endpoints, for OpenAI, Anthropic, and any
compatible API:

`/v1/chat/completions` · `/v1/messages` · `/v1/responses` · `/v1/embeddings` ·
`/v1/moderations`

Any other path, including Gemini, Bedrock, Ollama and `/v1/models`, gets a plain
404 from both commands. Use a [hand-written agent](yaml-schema.md) for those.

## 1. Record

Put MockAgents in front of the real API and run your app through the flow you
want to freeze:

```bash
mkdir -p fixtures
# Start recording against a real upstream
mockagents record \
  --upstream https://api.openai.com \
  --cassette fixtures/checkout-flow.jsonl \
  --api-key "$OPENAI_API_KEY" \
  --redact
```

In a second terminal, point your OpenAI client at the recorder. Use a dummy
client key and replace the final command with your application's entry point.

```bash
export OPENAI_BASE_URL=http://127.0.0.1:8080/v1
export OPENAI_API_KEY=mock
python run_checkout_flow.py
```

The result is a **cassette**: a JSON-lines file with one interaction per line,
which you can diff, review, and check in. Streaming responses are captured too.
Stop the recorder with Ctrl+C when the flow is done. Each interaction is saved as
it happens, so an interrupted session keeps everything recorded before it.

!!! warning "Always review a cassette before you commit it"
    API keys sent in headers are never stored. Request and response **bodies**
    are stored exactly as sent unless you pass `--redact`, and even then only
    known secret formats are masked. Prompts, names and email addresses stay
    in the file.

**Recording Anthropic:** `--api-key` is sent as `Authorization: Bearer`, which
Anthropic doesn't use for API keys. Leave the flag off and let your client send
its own `x-api-key`; the recorder forwards it and doesn't store it.

```bash
mockagents record --upstream https://api.anthropic.com \
  --cassette fixtures/claude-flow.jsonl --redact
```

### Redact secrets before they hit the cassette

`--redact` is **off by default**. It masks common secret formats in bodies before
an interaction is stored: `sk-*`, `key-*`, `Bearer` tokens, AWS `AKIA…`, GitHub
`ghp_/github_pat_…`, Slack `xox…`, Google `AIza…`, and JWTs. Add your own
formats with `--redact-pattern`, which also turns redaction on:

```bash
mockagents record \
  --upstream https://api.openai.com \
  --cassette fixtures/checkout-flow.jsonl \
  --api-key "$OPENAI_API_KEY" \
  --redact-pattern 'cust_[0-9]+'        # repeatable
```

Redaction rewrites JSON string *values* only, so it can't break the file or
rename a key. Replay still matches the original request, because the stored hash
is taken before redaction. Your application receives the unredacted response
while recording.

It has limits:

- Patterns look at one string value at a time. In a streamed response, a secret
  split across two chunks is not caught.
- Custom patterns don't apply to stream lines that aren't JSON.
- A stream that ends in the middle of an event, or has an event over 1 MiB, can't
  be redacted safely, so it is not stored. The recorder logs a warning and sends
  an `X-Mockagents-Record-Error` trailer.

## 2. Replay

Serve the cassette with no upstream, no key, and no network:

```bash
mockagents replay --cassette fixtures/checkout-flow.jsonl
```

Keep the same client settings for replay. OpenAI clients use
`http://127.0.0.1:8080/v1` and Anthropic clients use `http://127.0.0.1:8080`.

- Key order and whitespace in the request JSON don't matter. Everything else in
  the body has to match, unless you [ignore a field](#ignore-fields-that-vary).
- If the same request was recorded several times, the first replay gets the first
  recording, the second gets the second, and so on. After the last one, it
  repeats.
- Streams are replayed event by event, without the original delays.

Every response has an `X-Mockagents-Replay` header: `hit`, `hit-streaming`,
`miss`, or `miss-strict`.

### When a request doesn't match

An unknown request returns a 404 that shows what changed compared with the
closest recording for the same method and path:

```json
{
  "error": "no cassette match",
  "method": "POST",
  "path": "/v1/chat/completions",
  "hash": "3f2a91bc04e7",
  "nearest": {
    "hash": "7a1c3e9f2b05",
    "method": "POST",
    "path": "/v1/chat/completions",
    "similarity": 0.75,
    "diff": [
      {"field": "messages", "kind": "changed",
       "cassette_value": "...", "request_value": "..."}
    ]
  }
}
```

`diff` compares top-level fields: `changed`, `missing_in_request`, or
`extra_in_request`. It lists at most 25 fields and shortens long values.
`nearest` is left out when nothing was recorded for that path.

### Fail loudly with `--strict`

```bash
mockagents replay --strict --cassette fixtures/checkout-flow.jsonl
```

A miss returns **503** instead of 404, with the same body. `--strict` also
refuses to start with `--upstream`, `--api-key`, or a `--record-mode` other than
`none`, so a CI job can't reach a real provider by mistake.

Many SDKs retry a 503 by default, so a miss may show up as a few identical
requests before your test fails. Set the client's retries to 0 if that bothers
you.

### Ignore fields that vary

SDKs and frameworks may add or change fields such as `temperature`, `seed` or
`metadata`. Ignore them when matching:

```bash
mockagents replay \
  --cassette fixtures/checkout-flow.jsonl \
  --match-ignore temperature \
  --match-ignore seed
```

This works on top-level fields and changes nothing in the cassette. Repeated
requests still step through their recordings in order.

If redaction masked part of a recorded request, that request matches only
exactly, and `--match-ignore` has no effect on it.

### Record only what's missing: `--record-mode`

`replay` can fall through to the real API and record what it didn't have:

```bash
mockagents replay \
  --cassette fixtures/checkout-flow.jsonl \
  --record-mode new_episodes \
  --upstream https://api.openai.com \
  --api-key "$OPENAI_API_KEY" \
  --redact
```

| Mode | Known request | Unknown request | Use it to |
|---|---|---|---|
| `none` *(default)* | replay | 404 with diff | run fully offline |
| `new_episodes` | replay | forward and record | grow a cassette as new requests appear |
| `once` | replay | forward and record, but **only if the cassette was empty or missing at startup** | record a flow the first time, replay it forever after |
| `all` | forward and record | forward and record | record a whole session again |

`none` never needs `--upstream`, and neither does `once` with a filled cassette.

`new_episodes` and `once` don't store failures: a 4xx or 5xx response, or a
stream that breaks off, reaches your client but isn't written, so a flake can't
end up in your fixtures. `all`, like `mockagents record`, does store error
responses, and it ignores `--match-ignore`.

!!! warning "Record a flow again into a new file"
    `record` and `all` add to the end of an existing cassette and don't remove
    duplicates. The old recordings come first, so replay keeps serving them.
    Record into a new file, then replace the old one.

## Import an existing cassette

Convert recordings from another tool instead of recording again:

```bash
# A vcrpy (Python) YAML cassette
mockagents import vcr fixtures/openai.yaml -o cassette.jsonl --redact

# An OpenAI stored-completions JSONL export
mockagents import openai-stored-completions export.jsonl -o cassette.jsonl --redact

# Then serve it like any cassette
mockagents replay --cassette cassette.jsonl
```

- **`import vcr`** reads vcrpy's plain, base64 and gzip bodies, and request
  bodies stored as parsed JSON. It drops credential headers and keeps only POSTs
  to LLM endpoints. `--all` keeps every request, but replay still serves only the
  [five endpoints](#record-replay) above.
- **`import openai-stored-completions`** reads one JSON object per line: either
  `{"request": …, "response": …}` or a flat stored completion, from which it
  rebuilds the request. This is a format MockAgents defines, so a raw export may
  need small changes first. Lines with `messages` become chat completions; lines
  with only `input` become Responses API calls.

Both take `--redact` and `--redact-pattern`, which are off by default here too.
Anything skipped is printed with a reason. Importing **adds to** an existing
output file, so importing the same file twice stores everything twice.

## What to record, and what to write by hand

Record/replay freezes what your real flow does today. Some cases are awkward or
impossible to capture from a live provider: a specific tool call, a `429`, a
truncated stream, a malformed response. Write a small
[`kind: Agent`](yaml-schema.md) for those. Many suites replay the happy path and
hand-write the failures.

| Goal | Reach for |
|---|---|
| Freeze an existing real flow | **record → replay** |
| Test tool-call routing and scenarios | [A hand-written agent](testing-agents.md) |
| Inject 429, timeouts, disconnects | [Chaos](chaos.md) |
| Truncated or malformed streams | [Streaming faults](yaml-schema.md#specbehaviorstreaming) |

## CI

Commit the cassette and run `mockagents replay --strict` in your pipeline, for
example with the
[`setup-mockagents` action](https://github.com/mockagents/mockagents/tree/main/deploy/actions/setup-mockagents).

## Command flags

| Flag | `record` | `replay` | Default |
|---|---|---|---|
| `--cassette` | yes | yes | `cassette.jsonl` |
| `--upstream` | required | for recording modes | |
| `--api-key` | yes | yes | |
| `--port`, `-p` | yes | yes | `8080` |
| `--bind` | yes | yes | `127.0.0.1` |
| `--redact` | yes | yes | off |
| `--redact-pattern` | yes | yes | |
| `--match-ignore` | | yes | |
| `--record-mode` | | yes | `none` |
| `--strict` | | yes | off |

`--upstream` keeps a base path, so a compatible API below a prefix works too.

With `--api-key`, anyone who can reach the port can spend your key. Keep the
default `--bind` unless you trust the network.

## Limits and file format

| Limit | Value |
|---|---|
| Request body | 10 MiB (413 above it) |
| One response | 32 MiB |
| One cassette | 256 MiB or 100,000 interactions |
| Upstream | 10 s to connect, 120 s to the first response headers, 120 s for a non-streaming body |

- Cassettes are created readable by you only (mode 0600).
- Only a few harmless request headers are stored, such as `Content-Type` and
  `User-Agent`.
- Bodies that aren't JSON, such as an HTML error page from a gateway, are stored
  with a `request_body_encoding` or `response_body_encoding` of `text` (`base64`
  if they aren't UTF-8) and replayed as the original bytes.
- If the last line was cut off by a crash, it is skipped on load.
- A stream your own client gives up on halfway is never recorded. If the upstream
  breaks off, `record` without `--redact` stores the part that arrived.

## Troubleshooting

- **`cassette … is empty or does not exist`**: check the path. To record on the
  first run, use `--record-mode once` with `--upstream`.
- **Every run misses on `messages`**: something in the prompt changes, such as a
  date or a random id. Fix it in the test, or drop to a
  [hand-written agent](yaml-schema.md) that matches on part of the text.
- **401 while recording**: pass `--api-key` for OpenAI-style APIs. For Anthropic,
  leave it off and check that the client sends its key.
- **An old answer keeps coming back after recording again**: the new recordings
  were added after the old ones. Start with a new file.

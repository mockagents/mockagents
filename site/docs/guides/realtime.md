# Mocking the OpenAI Realtime API

Voice agents are hard to test: the OpenAI Realtime API is a WebSocket protocol
with dozens of event types, server-side voice-activity detection (VAD),
barge-in, and a tool-calling loop, and every real run costs audio-model tokens
and returns something different.

MockAgents implements the Realtime API (GA event names) over a real WebSocket at
`GET /v1/realtime`, driven by the same `kind: Agent` scenarios you already use
for the HTTP endpoints. The official `openai` SDKs connect to it unchanged. You
get the full streamed response (text, synthesized audio deltas, transcripts,
tool calls) with a deterministic transcript and zero cost.

This page is for you if your application opens a Realtime session. The mock
tests your event handling, turn-taking, and tool loop. It does not understand
speech: see [the note on audio](#audio-has-no-speech-to-text) before you design
your fixtures.

## Quickstart

The repo ships a ready-made voice agent,
[`examples/realtime-voice-agent.yaml`](https://github.com/mockagents/mockagents/blob/main/examples/realtime-voice-agent.yaml)
(shown abridged below; the full file also declares a `get_weather` tool used
later in this guide).
It's a **normal agent**: there is no realtime-specific `kind` or field. The
WebSocket surface selects the agent by **model name** (default model:
`gpt-realtime`, overridable with `?model=`). The scenario without a `match` is
the default:

```yaml
apiVersion: mockagents/v1
kind: Agent
metadata:
  name: realtime-voice-agent
spec:
  protocol: openai-chat-completions
  model: gpt-realtime          # the Realtime default model, matched on connect
  behavior:
    scenarios:
      - name: greeting
        match: { content_contains: "hello" }
        response:
          content: "Hi! Great to hear your voice — how can I help today?"
      - name: default
        response:
          content: "I heard you loud and clear. What would you like to do next?"
```

Save it as `agents/realtime-voice-agent.yaml`, start the server and connect:

```bash
mockagents start --agents-dir agents
# WebSocket URL: ws://127.0.0.1:8080/v1/realtime
```

=== "openai SDK (Python)"

    ```python
    # pip install "openai[realtime]"
    from openai import OpenAI

    client = OpenAI(
        api_key="mock",
        websocket_base_url="ws://127.0.0.1:8080/v1",
    )
    with client.realtime.connect(model="gpt-realtime") as conn:
        # A default GA session streams AUDIO output (audio deltas + an audio
        # transcript). Switch to text output so the text-delta filter below
        # actually fires:
        conn.session.update(session={"type": "realtime", "output_modalities": ["text"]})
        conn.conversation.item.create(item={
            "type": "message", "role": "user",
            "content": [{"type": "input_text", "text": "hello"}],
        })
        conn.response.create()
        for event in conn:
            if event.type == "response.output_text.delta":
                print(event.delta, end="")
            if event.type == "response.done":
                break
    ```

=== "Raw WebSocket (any language)"

    Connect to `ws://127.0.0.1:8080/v1/realtime?model=gpt-realtime` (offer the
    `realtime` subprotocol). The server greets you, then you drive it with
    client events, one JSON object per text frame:

    ```
    < {"type":"session.created", ...}
    < {"type":"conversation.created", ...}
    > {"type":"session.update","session":{"type":"realtime","output_modalities":["text"]}}
    < {"type":"session.updated", ...}
    > {"type":"conversation.item.create","item":{"type":"message","role":"user",
       "content":[{"type":"input_text","text":"hello"}]}}
    < {"type":"conversation.item.added", ...}
    < {"type":"conversation.item.done", ...}
    > {"type":"response.create"}
    < {"type":"response.created", ...}
    < {"type":"rate_limits.updated", ...}
    < ...
    < {"type":"response.output_text.delta","delta":"Hi! ", ...}
    < ...
    < {"type":"response.done", ...}
    ```

    Without the `session.update`, a default GA session streams audio output
    instead: `response.output_audio.delta` + `response.output_audio_transcript.delta`
    (there is no `output_text.delta` on an audio-modality response).

Every server event carries a unique `event_id`, and responses stream the GA
events in order: `response.created` → `rate_limits.updated` →
`response.output_item.added` → `response.content_part.added` →
`response.output_text.delta` (or `response.output_audio_transcript.delta` and
`response.output_audio.delta`) → the matching `*.done` events →
`response.done`.

### Audio has no speech-to-text

The mock has no STT model. Audio committed through the input buffer always
transcribes to the fixed placeholder **`[audio input]`**, so voice turns land on
whichever scenario matches that text (usually your default scenario). Match real
content by sending text items, or design your default scenario as the "voice
answer".

## Server VAD / turn detection

Turn detection is **on by default** (matching the GA API), with the standard
defaults:

```json
{"type": "server_vad", "threshold": 0.5, "prefix_padding_ms": 300,
 "silence_duration_ms": 500, "create_response": true, "interrupt_response": true}
```

Stream base64 PCM16 audio (24 kHz mono) with `input_audio_buffer.append` and
the mock's energy detector does the rest. The G.711 formats `audio/pcmu` and
`audio/pcma` work too, if you set them on the session.

- **Speech start**: when audio energy crosses the threshold, you get
  `input_audio_buffer.speech_started` (with `audio_start_ms` backed off by
  `prefix_padding_ms`).
- **Turn end**: after `silence_duration_ms` of quiet you get
  `input_audio_buffer.speech_stopped`, an automatic commit
  (`input_audio_buffer.committed` plus the conversation item), and an automatic
  model response unless you set `create_response: false`.
- **Barge-in**: if you start speaking while a response is streaming and
  `interrupt_response` isn't `false`, the in-flight response is cancelled:
  remaining deltas are dropped and `response.done` reports
  `status: "cancelled"` with reason `turn_detected`.

Configure it via `session.update` exactly as with the real API:

```json
{"type": "session.update", "session": {"audio": {"input": {"turn_detection": {
  "type": "server_vad", "threshold": 0.6, "silence_duration_ms": 800,
  "idle_timeout_ms": 6000}}}}}
```

- `turn_detection: null` disables VAD. You then commit manually with
  `input_audio_buffer.commit`.
- `idle_timeout_ms` (server_vad only): if no speech arrives for that long after
  a response, the server emits `input_audio_buffer.timeout_triggered` and a
  prompting response (the turn is recorded as `[silence]`). It fires once, then
  waits for new user activity.
- `type: "semantic_vad"` is accepted, but the mock doesn't analyze meaning. Its
  `eagerness` only picks a silence window: `high` 2 s, `medium` and `auto` 4 s,
  `low` 8 s.
- Invalid values are rejected with an `error` event
  (`invalid_value` + a `param` path like
  `session.audio.input.turn_detection.threshold`).

!!! note "Manual commits need ≥ 100 ms of audio"
    Like the real API, a client `input_audio_buffer.commit` on an empty or
    sub-100 ms buffer returns an `error` event with code
    `input_audio_buffer_commit_empty`. VAD-initiated commits are exempt.

## Tool calls over the WebSocket

Give a scenario `tool_calls` and the realtime surface streams them as
`function_call` output items, the same loop your production voice agent runs:

```yaml
- name: weather
  match: { content_contains: "weather" }
  response:
    content: "Let me check that for you."
    tool_calls:
      - name: get_weather
        arguments: { location: "NYC" }
```

The response emits `response.function_call_arguments.delta` chunks, then
`response.function_call_arguments.done` and the completed item (with `call_id`,
`name`, `arguments`). Your client answers with a `function_call_output` item
and asks for the follow-up. Send these as two separate WebSocket messages.
Replace the example call ID with the ID received from the server.

```json
{"type": "conversation.item.create", "item": {"type": "function_call_output",
 "call_id": "call_123", "output": "{\"temperature\": 72}"}}
```

```json
{"type": "response.create"}
```

When a `function_call_output` is the last item in the conversation, the mock
leaves out a tool call identical to the one just answered. Standard SDK tool
loops therefore **converge** instead of spinning, while a different follow-up
call (a multi-step chain) still goes out. If you add a new user message after
the tool output, matching starts over and the scenario's tool call is sent
again.

A scenario's `raw_arguments` works here too, streaming malformed argument JSON
to test your parser.

## Ephemeral keys (`client_secrets`)

Browser clients shouldn't hold your real API key, so the Realtime API mints
short-lived ephemeral keys. The mock implements both generations:

```bash
# GA endpoint: returns {"value": "ek_...", "expires_at": ..., "session": {...}}
curl -X POST http://127.0.0.1:8080/v1/realtime/client_secrets \
  -H "Content-Type: application/json" \
  -d '{"session": {"type": "realtime", "audio": {"output": {"voice": "marin"}}}}'

# Legacy beta endpoint: returns the session object with a nested client_secret
curl -X POST http://127.0.0.1:8080/v1/realtime/sessions \
  -H "Content-Type: application/json" -d '{"model": "gpt-realtime"}'
```

GA keys default to a **600 s** expiry (`expires_after.seconds`, clamped to
10–7200); legacy `/sessions` keys expire after 60 s, as in the real API.

The session payload you send to `client_secrets` is **remembered**: connecting
with that `ek_` key seeds the session configuration before `session.created`,
so a browser client needs no `session.update`. The legacy `/sessions` endpoint
does not remember it; a client using that key starts with the defaults.

!!! note "Read the configuration from `session.created`"
    The `session` object in the `client_secrets` response always shows
    `transcription` as null, and shows `turn_detection` as null unless you sent
    one. The connected session does use what you minted.

Use the key either way a browser can:

- `Authorization: Bearer ek_...` header, or
- the browser WebSocket subprotocol:
  `Sec-WebSocket-Protocol: realtime, openai-insecure-api-key.ek_...`

## Transcription sessions

Connect with `?intent=transcription` for an input-only transcription session,
then choose a transcription model. Without one, committed audio produces no
transcription events:

```json
{"type": "session.update", "session": {"type": "transcription",
 "audio": {"input": {"transcription": {"model": "gpt-4o-transcribe"}}}}}
```

Or mint a client secret that already holds the model, and connect with that key:

```bash
curl -X POST http://127.0.0.1:8080/v1/realtime/client_secrets \
  -H "Content-Type: application/json" \
  -d '{"session": {"type": "transcription", "audio": {"input": {"transcription": {"model": "gpt-4o-transcribe"}}}}}'
```

Committed audio then produces
`conversation.item.input_audio_transcription.delta` and `.completed` events with
`usage`. The `gpt-4o-transcribe*` models stream word deltas and report token
usage; `whisper-1` emits a single delta and reports duration. The text is always
the `[audio input]` placeholder. `response.create` on a transcription session is
rejected, as on the real API.

## Strict mode

By default the mock is lenient about `session.update` field spellings, so both
GA and older beta clients work. Set:

```bash
MOCKAGENTS_REALTIME_STRICT=1 mockagents start --agents-dir agents
```

and any `session.update` field outside the GA schema (e.g. beta-era top-level
`voice`, `modalities`, `turn_detection`) is rejected with an `error` event:
`invalid_request_error`, code `unknown_parameter`, and `param` naming the
offending path, such as `session.voice`. Use it to catch clients still sending beta shapes before a
production migration.

## Quota, logging, and tenancy

Realtime interactions are logged (protocol `openai-realtime`, one row per
response, tool-call counts and scenario names but **no conversation content**)
and count against [per-tenant quotas](management-api.md) in multi-tenant mode.
Because an established WebSocket can't return an HTTP 429, an over-quota
generation surfaces as a `response.done` with `status: "failed"`.

A browser page can connect only from an origin the server allows. Set
`--cors-origins` (or `MOCKAGENTS_CORS_ORIGINS`) if yours is refused.

## Limits

These are fixed; no flag changes them. The first three protect the server from
connections that carry no tenant API key, which in ordinary single-tenant use
means **every** connection, including your own tests:

| Limit on unauthenticated connections | Value | What you see |
|---|---|---|
| New connections per client IP | Bursts of 4, then 1 per second | HTTP 429 with `Retry-After: 1` |
| Concurrent sessions | 6 | HTTP 503 "Realtime session capacity exceeded" |
| Client events per connection | Bursts of 100, then 50 per second | `error` with code `rate_limit_exceeded`, then the socket closes (1008) |

Keep a parallel test suite within them: share a session where you can, cap the
number of workers, and send audio in larger chunks (100 ms or more each) rather
than hundreds of tiny ones as fast as possible.

These apply to every session:

| Limit | Value |
|---|---|
| Session length | 60 minutes, then an `error` with code `session_expired` and a normal close |
| One client event | 4 MiB |
| Buffered input audio | 2 MiB |
| Session configuration | 512 KiB |
| Retained conversation state | 6 MiB |

## Troubleshooting

- **Code `conversation_already_has_active_response`**: you sent
  `response.create` while a default-conversation response was streaming. Wait
  for `response.done`, or cancel first with `response.cancel`.
- **My audio never triggers VAD**: the energy detector needs real signal, and
  silence or near-silence stays below the threshold. Lower
  `turn_detection.threshold`, or verify you're sending base64 PCM16 at 24 kHz.
- **Voice turns hit the wrong scenario**: audio always transcribes to
  `[audio input]`; content matching only works for text items.
- **The loop re-runs the same tool forever**: the `function_call_output` must be
  the last item before the next `response.create`. A user message added after it
  matches the scenario again and re-issues the call.
- **`error` after `session.update`**: check `error.param` for the exact field
  path. Under `MOCKAGENTS_REALTIME_STRICT=1` also check for beta-era field
  spellings.
- **Handshake returns 429 or 503 in a busy test suite**: you hit the connection
  [limits](#limits). Reduce parallelism, or retry after a second.
- **No transcription events**: an `intent=transcription` session needs a
  transcription model; see [Transcription sessions](#transcription-sessions).

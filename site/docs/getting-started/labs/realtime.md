# Verify a Realtime WebSocket turn

A call center displays a live transcript. Verify its text event handling before connecting a microphone. Allow 6 minutes. You need [the practice server](setup.md) on port 8180 and Node.js 24+.

## Connect and exchange events

In terminal B at the repository root, save the following as `.mockagents-lab/turn.mjs`. Node supplies the WebSocket client.

```javascript
const socket = new WebSocket("ws://127.0.0.1:8180/v1/realtime?model=gpt-realtime")
const send = event => socket.send(JSON.stringify(event))
const timeout = setTimeout(() => {
  console.error("No response.done within 10 seconds")
  process.exit(1)
}, 10000)
let text = ""
socket.onmessage = ({ data }) => {
  const event = JSON.parse(data)
  console.log(event.type)
  if (event.type === "error") throw new Error(event.error.message)
  if (event.type === "session.created") {
    send({ type: "conversation.item.create", item: {
      type: "message", role: "user",
      content: [{ type: "input_text", text: "hello" }]
    } })
    send({ type: "response.create", response: { output_modalities: ["text"] } })
  }
  if (event.type === "response.output_text.delta") text += event.delta
  if (event.type === "response.done") {
    clearTimeout(timeout)
    console.log(event.response.status, text)
    if (event.response.status !== "completed" || !text) process.exitCode = 1
    socket.close()
  }
}
```

```sh
node .mockagents-lab/turn.mjs
```

Expect `session.created`, one or more text deltas, then `response.done` and a greeting starting with `Hi!`. If text is empty, inspect the output modality. Audio and text have different delta events.

## Switch scenarios

Replace `hello` with `order update` and run again. Expect the default reply beginning `I heard you loud and clear`. Compare the two rules in `.mockagents-lab/agents/realtime-voice-agent.yaml`.

This tests event ordering and text assembly. The audio fixture uses a placeholder transcript. See [Realtime](../../guides/realtime.md) for audio, interruptions and tool results, or [HTTP streaming](streaming.md) for server-sent events.

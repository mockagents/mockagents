# Prevent a partial bulletin from going public

An HTTP 200 can precede a broken event stream. Determine whether a status message is complete before displaying it. Allow 7 minutes.

[Start the practice server](setup.md) on `8180`. In a second terminal at the repository root, run the following command and paste each Python block at the prompt.

```sh
python -i demo/workshop/labs/client.py
```

## Inspect a complete stream

```python
good = chat("Draft", model="workshop-bulletin", stream=True)
print(good.body)
assert good.status == 200
assert good.body.rstrip().endswith("data: [DONE]")
```

Find the text deltas, the choice whose `finish_reason` is `stop` and the final `[DONE]` line. These markers belong to OpenAI Chat Completions. Other adapters use different framing.

## Interrupt the writer

```python
cut = chat("Draft", model="workshop-interrupted", stream=True)
frames = [json.loads(line[6:]) for line in cut.body.splitlines() if line.startswith("data: {")]
pieces = [f["choices"][0]["delta"].get("content", "") for f in frames]
print(cut.status, pieces)
assert cut.status == 200 and len([p for p in pieces if p]) == 3
assert not any(f["choices"][0].get("finish_reason") for f in frames)
assert "[DONE]" not in cut.body
```

The teaching client reads the whole response for inspection. To see incremental parsing, leave Python with `exit()` and run the Go client.

```sh
go run ./demo/workshop/incident cut --port 8180
```

The decision must be `withheld`. The trace can include partial text for diagnosis. The public summary must keep the last known good bulletin.

## Try a variation

In `.mockagents-lab/agents/interrupted.yaml`, find `truncate_after_chunks`. Remove that line in the copy, restart the practice server and repeat. The stream should now finish. Restore the line and restart. If the fault never occurs, compare the chunk size with the message length. The response must be long enough to reach the cut.

[Streaming controls](../../guides/streaming.md) · [Time a stream](load.md) · [Realtime WebSocket events](realtime.md)

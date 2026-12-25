# Delegate a weather task over A2A

Your coordinator needs to discover a remote agent and track a task across requests. Use the local Agent2Agent (A2A) fixture to test both steps. Allow 7 minutes.

[Prepare the practice files](setup.md) once. Run these commands from the repository root.

## Run the agent and discover its card

```sh
./mockagents a2a --agents-dir .mockagents-lab/a2a --port 8183
```

In another terminal start the helper and paste the Python blocks in order.

```sh
python -i demo/workshop/labs/client.py
```

```python
card = request("/.well-known/agent-card.json", port=8183).body
print(card["name"], card["skills"])
assert card["name"] == "Weather Agent"
```

Use the known loopback endpoint for this exercise. The card describes capabilities. The local fixture controls the answer.

## Send a task, then retrieve it

```python
def rpc(number, method, params):
    return request("/", {"jsonrpc": "2.0", "id": number, "method": method, "params": params}, port=8183)

msg = {"role": "user", "messageId": "m1", "parts": [{"kind": "text", "text": "weather"}]}
task = rpc(1, "message/send", {"message": msg}).body["result"]
print(task["id"], task["artifacts"])
assert task["status"]["state"] == "completed"
saved = rpc(2, "tasks/get", {"id": task["id"]}).body["result"]
assert saved["id"] == task["id"] and saved["status"]["state"] == "completed"
```

Look for a temperature of 22 in the artifact. Keep the blank line after the function. The numbers 1 and 2 correlate the two JSON-RPC exchanges. Only the returned task ID identifies the work to retrieve.

## Handle a lost task

```python
unknown = rpc(3, "tasks/get", {"id": "missing-lab-task"})
assert "error" in unknown.body
print(unknown.body["error"])
```

Check the JSON-RPC error before reading `result`. If the successful lookup fails, verify that both calls went to the same process. Stop it with Ctrl+C. Continue with [streamed tasks and cancellation](../../guides/a2a.md) or [in-process pipelines](pipelines.md).

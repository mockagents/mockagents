# Capture a local exchange and replay it offline

Turn a shipping lookup into a repeatable HTTP fixture. Prove that the same response is available after stopping the upstream. Allow 8 minutes. Use only this synthetic request. Redaction can miss sensitive data.

## Record one interaction

Start [the practice server](setup.md) in terminal A. In terminal B at the repository root, use an unused cassette filename. The upstream must be your local port 8180.

```sh
./mockagents record --upstream http://127.0.0.1:8180 --cassette .mockagents-lab/parcel.jsonl --port 8182 --redact
```

In terminal C start the helper and paste the first block. Keep this Python session for the replay.

```sh
python -i demo/workshop/labs/client.py
```

```python
path = "/v1/chat/completions"
payload = {"model": "parcel", "messages": [{"role": "user", "content": "track PK-42"}]}
original = request(path, payload, port=8182)
assert answer(original) == "Parcel PK-42 is in transit."
```

Look for a record in `.mockagents-lab/parcel.jsonl`. Inspect the recorded request and response before sharing any cassette. Leave this file in the ignored directory.

## Shut off the upstream

Stop the recorder in B and the practice server in A with Ctrl+C. Start replay in B.

```sh
./mockagents replay --cassette .mockagents-lab/parcel.jsonl --port 8182 --strict
```

Back in terminal C, repeat the request, then change one value.

```python
played = request(path, payload, port=8182)
assert answer(played) == answer(original)
payload["messages"][0]["content"] = "track PK-99"
miss = request(path, payload, port=8182)
assert miss.status == 503
print(miss.body)
```

The first response comes from the cassette. Strict replay rejects the new prompt without forwarding it. If the first request misses, compare the model, body and path with the recording. If the second succeeds, check for an older recording in the file.

Stop replay and restart the practice server for the next lab. For VCR imports, matching options and supported OpenAI and Anthropic routes see [record and replay](../../guides/record-replay.md).

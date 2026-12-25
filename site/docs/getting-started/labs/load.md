# Measure when the first visible text arrives

A status page feels slow. Separate the initial wait from the time it takes to finish the message. Allow 6 minutes. Run this bounded experiment only against the [practice server](setup.md).

## Measure one request at a time

In the repository root, save the following as `.mockagents-lab/timing.py`. Read lines as they arrive so that buffering the entire response cannot hide the first token.

```python
import http.client
import json
import time

def measure(model):
    payload = {"model": model, "stream": True, "messages": [{"role": "user", "content": "Draft"}]}
    conn = http.client.HTTPConnection("127.0.0.1", 8180, timeout=30)
    started = time.monotonic()
    first = None
    try:
        conn.request("POST", "/v1/chat/completions", json.dumps(payload), {"Content-Type": "application/json"})
        response = conn.getresponse()
        assert response.status == 200
        for line in response:
            if line.strip() == b"data: [DONE]":
                assert first is not None
                print(model, "first %.3fs, total %.3fs" % (first, time.monotonic() - started))
                return
            if first is None and line.startswith(b"data: {"):
                choice = json.loads(line[6:])["choices"][0]
                if choice["delta"].get("content"):
                    first = time.monotonic() - started
        raise ValueError("Incomplete response")
    finally:
        conn.close()

measure("workshop-bulletin")
for _ in range(3):
    measure("load-target-model")
```

```sh
python .mockagents-lab/timing.py
```

Expect four complete measurements. Total time must be at least the initial wait. Look for variation across runs. The messages differ in length, so avoid comparing total time as a speed benchmark.

## Explain the variation

Open `.mockagents-lab/agents/load-target-agent.yaml`. The configured median first-token delay is 350 ms and the median inter-token delay is 20 ms. These are distribution targets. Three samples cannot establish percentiles.

Change only the first model to `workshop-interrupted`. Expect `Incomplete response`. Count these separately when reporting latency. Restore the model before repeating. For a longer controlled test see [k6 and Locust](../../guides/load-testing.md) and [observability](../../guides/observability.md).

# Trace a request and reload its rule

A support team changed its shipping message. Verify the active definition, the resulting response and the server's own observations. Allow 8 minutes.

[Start the practice server](setup.md) on `8180`. In a second terminal at the repository root, run the following command and paste each Python block at the prompt.

```sh
python -i demo/workshop/labs/client.py
```

## Verify the current definition

```python
assert request("/api/v1/health").status == 200
assert request("/api/v1/ready").status == 200
path = "/api/v1/agents/parcel-desk"
before = request(path)
print(before.headers["ETag"], before.body["spec"]["model"])
assert answer(chat("track PK-42")) == "Parcel PK-42 is in transit."
```

Health checks whether the process responds. Readiness checks whether it can accept work. Inspect the readiness body if it returns 503.

## Reload a single agent

In `.mockagents-lab/agents/parcel.yaml`, change only `is in transit` to `has arrived` and save. Use the registered agent name in the management path.

```python
assert request(path + "/reload", method="POST").status == 200
after = request(path)
assert before.headers["ETag"] != after.headers["ETag"]
assert answer(chat("track PK-42")) == "Parcel PK-42 has arrived."
```

The ETag identifies the current revision. A file watcher may already have picked up the change. If the revision stayed the same, check the file path and the reload response. Validate the YAML again if loading failed.

## Compare the log with the counters

```python
rows = request("/api/v1/logs?agent=parcel-desk&fields=meta&limit=2").body
print([(r["scenario_name"], r["response_status"], r["latency_ms"]) for r in rows])
metrics = request("/metrics").body
print([line for line in metrics.splitlines() if 'agent="parcel-desk"' in line])
assert "mockagents_ready 1" in metrics
```

Look for `tracking` and HTTP 200. The log records individual calls asynchronously. The Prometheus counters summarize traffic since startup. Metadata-only logging omits bodies and makes the cost estimate zero.

## Restore the starting point

Undo the text edit and save, then reload again.

```python
assert request(path + "/reload", method="POST").status == 200
assert answer(chat("track PK-42")) == "Parcel PK-42 is in transit."
```

To see the same calls visually, try the [console exercise](console.md). Continue with [management API](../../guides/management-api.md), [log filters](../../guides/interaction-logs.md) or [Prometheus and OpenTelemetry](../../guides/observability.md).

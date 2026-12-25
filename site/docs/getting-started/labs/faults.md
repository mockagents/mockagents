# Bound retries when a service is overloaded

A checkout service returns two temporary errors before it can draft an update. Your client has three attempts. Prove that it recovers and that it stops at the budget. Allow 7 minutes.

[Start the practice server](setup.md) on `8180`. In a second terminal at the repository root, run the following command and paste each Python block at the prompt.

```sh
python -i demo/workshop/labs/client.py
```

## Rearm the fixture and observe recovery

```python
reload_path = "/api/v1/agents/flaky-startup/reload"
assert request(reload_path, method="POST").status == 200
first = chat("status", model="flaky-startup-model")
second = chat("status", model="flaky-startup-model")
third = chat("status", model="flaky-startup-model")
assert [first.status, second.status, third.status] == [503, 503, 200]
print(first.body, answer(third))
```

In `.mockagents-lab/agents/flaky-then-healthy-agent.yaml`, find `fail_first: 2`. The counter belongs to that running fixture. A new Python process or a fresh session ID alone will not rearm it.

## Observe the boundary

```python
assert chat("status", model="flaky-startup-model").status == 200
assert request(reload_path, method="POST").status == 200
assert chat("status", model="flaky-startup-model").status == 503
```

These probes make individual calls so you can see every attempt. A production client also needs a deadline, backoff, cancellation and a decision about whether retrying could repeat a side effect.

## Make a retry budget fail

Exit Python. Switch to the workshop's independent Go example. It uses a different overloaded agent called `incident-degraded`.

```sh
go run ./demo/workshop/incident retry --port 8180
go test ./demo/workshop/incident -run TestRetryLimit -count=1
```

On a fresh fixture, expect two 503s, then a completed stream. The test uses a local server that keeps failing. It asserts three attempts for 503, only one for 400 and no bulletin on exhaustion. To repeat the interactive example, restart the practice server or reload `incident-degraded`.

## If the result differs

An immediate success often means someone consumed the counter or an SDK retried internally. Compare the [interaction log](operations.md) to your own attempt count. [Chaos and fault injection](../../guides/chaos.md) · [Check an interrupted stream](streaming.md)

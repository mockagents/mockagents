# Recover through a backup without releasing an incomplete decision

**Goal:** verify a fallback across two model selectors while rejecting incomplete
streams. The [faults lab](../labs/faults.md) and Incident desk workshop already
demonstrate two temporary failures followed by recovery on the same agent. Here
the primary never recovers; an independent backup takes over at a bounded
attempt count.

**Time:** 15 minutes. **Track:** v0.5.0 and main. [Setup](index.md#setup-once).

## Run it

```sh
python demo/workshop/feature-guides/run.py chaos --bin ./mockagents --track main
```

Expected:

```text
Chaos: 503, 503 → fallback 200 HOLD; truncated HTTP 200 withheld
chaos: PASS
1/1 passed
```

## Build the failure policy

The runner starts one private process with three definitions:

| Fixture | Selector | Controlled behavior |
| --- | --- | --- |
| `unavailable.yaml` | lab-unavailable | 503 with rate 1.0 on every call |
| `provider.yaml` | lab-advice | Complete SSE decision HOLD |
| `interrupted.yaml` | lab-interrupted | HTTP 200, stream truncated after 3 single-word chunks |

Open `chaos()` in the runner. It tries the primary exactly twice and then
uses the backup exactly once. There is no hidden SDK retry or backoff in this
test. The third model is a separate exercise: its missing finish marker must
prevent the app from using the partial decision.

A real service needs a global deadline, per-attempt timeout, cancellation,
jittered backoff and explicit transient/permanent error classification.
Only retry an idempotent operation (or one protected by an idempotency key).
This local exercise limits the attempt count and each HTTP connection timeout;
it is not a production retry library or a wall-clock SLO benchmark.

## Failure exercise

In a disposable fixture copy, change the primary's `status_code` to 400.
The automated run should fail because 400 is not the modeled temporary failure
and the scenario's retry expectations are violated. In your application policy,
a permanent 400 should stop rather than fall back blindly. Restore the
primary. Next, remove `truncate_after_chunks` from the interrupted fixture;
the partial-stream oracle must fail because the stream now completes.
Restore it.

## Acceptance and troubleshooting

An immediate successful primary suggests a wrong model or missing fault
configuration. If the truncated stream is complete, make sure the response is
longer than three chunks, and streaming is enabled in both fixture and request.
The tests assert the bounded sequence, fallback completion and nonpublication
of incomplete output. They do not benchmark backoff or concurrency.

Continue with [fault precedence and seeded decisions](../../guides/chaos.md),
[latency/load](../labs/load.md) and [provider completion](providers.md).
For a connector-specific extension use MCP/A2A operation rates and a forced
fault header on configured actions. Agent chaos is separate from connector
chaos; global policy does not invent fault actions.

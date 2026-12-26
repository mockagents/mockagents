# Turn a completed stream into a strict offline regression

**Goal:** freeze a streaming decision and prove request changes cannot silently
contact a provider. Unlike the [basic replay lab](../labs/replay.md), this
project checks the full stream, canonical JSON matching, strict-miss provenance
and cassette immutability.

**Time:** 15 minutes. **Track:** v0.5.0 and main. [Setup](index.md#setup-once).

## Run it

```sh
python demo/workshop/feature-guides/run.py replay --bin ./mockagents --track main
```

Expected:

```text
Replay: hit-streaming with reordered JSON; changed model 503 miss-strict; cassette unchanged
replay: PASS
1/1 passed
```

## Trace the lifecycle

Open `replay()` in the runner; it executes the following equivalent workflow
with dynamically allocated ports and a new temporary cassette.

```text
client → recorder → local MockAgents upstream → SSE HOLD
                     (stop both processes)
client → strict replay → cassette → SSE HOLD
client (changed model) → strict replay → 503 miss-strict
```

The recorder is started with `--upstream http://127.0.0.1:<port>`,
`--cassette <scratch>/synthetic.jsonl`, `--redact` and loopback bind. It has
no provider key. The script checks exactly one JSONL line has been recorded,
then stops the recorder and mock upstream before starting replay with
`--strict` (no upstream or record-on-miss).

| Probe | Expected |
| --- | --- |
| Original streaming request | Complete OpenAI SSE, HOLD |
| Same JSON with reordered top-level keys | `X-Mockagents-Replay: hit-streaming`, same completed content |
| Changed model | HTTP 503, `X-Mockagents-Replay: miss-strict` |
| Compare cassette bytes | Identical before and after replay |

Replay does not preserve stream pacing. Comparing application-visible text and
completion is more robust than comparing random IDs, timestamps or durations.

## Failure exercise

In a disposable checkout, change the replayed model on the supposed hit to
`unrecorded`. The run must fail, not treat another cassette as a hit. Restore
it. Modify replay startup to add an upstream while keeping `--strict`; the
CLI must reject that configuration (do not point it at any external URL).
This extra startup-negative exercise is not part of the baseline.

## Acceptance and troubleshooting

A 503 from strict replay is a missing fixture, not a signal to call a paid
provider. Compare path, model, messages and stream flag. Do not ignore meaningful
fields merely to force a match. Check cassettes manually before retention:
redaction is best effort, split secrets and personal text may remain. The
runner creates only synthetic content and destroys the cassette, and its
upstream is stopped: this verifies local behavior, not OS-level egress denial.

See [record and replay](../../guides/record-replay.md) for the five supported
OpenAI/Anthropic-style endpoints, ignore fields and supported imports; other
provider routes need hand-written mocks. For production CI, deny outbound
network after setup as defense in depth, and disable SDK retries for strict
misses.

# Build a coordinator that waits for remote task completion

**Goal:** a room-booking coordinator must request clarification, track the same
remote task, support cancellation and avoid publishing partial results. The
[task basics lab](../labs/a2a.md) covers discovery and completed-task retrieval;
here the client handles nonterminal and terminal states.

**Time:** 20 minutes. **Track:** main only in this course. A2A is present in
v0.5.0, but the release binds the standalone listener to all interfaces and
lacks `--bind`. The local-only runner skips it; do not expose it for the sake
of completing a lesson. See [setup](index.md#setup-once).

## Run it

```sh
python demo/workshop/feature-guides/run.py a2a --bin ./mockagents --track main
```

Expected:

```text
A2A: input-required → completed; terminal rejects -32602; canceled; bare message; 4 SSE events
a2a: PASS
1/1 passed
```

## Read the fixture

`fixtures/delegation.yaml` declares an `A2AServer`, with a booking skill and
four deterministic response branches. The word `reserve` returns a task in
`input-required`. A follow-up containing `Paris` yields a structured draft
and completed status. `ping` is a bare Message. Other input is rejected.
No real booking or external service is involved.

## Follow the state transitions

| Action | Expected application state |
| --- | --- |
| GET `/.well-known/agent-card.json` | Verify known service and card |
| `message/send` ("reserve") | `input-required`, ask the user for city |
| `message/send` ("Paris", original taskId) | Same task ID, completed, structured confirmation=draft |
| Continue completed task | JSON-RPC error -32602; do not create duplicate reservation |
| Create another nonterminal task then `tasks/cancel` | Canceled; no commitment |
| `message/send` ("ping") | Bare Message, not a Task |
| `message/stream` ("Paris") | Task, working status, artifact, final completed status |

Open `a2a()` in `run.py`. Inspect `messageId`, `taskId`, JSON-RPC `id`
and the typed `kind` in the result. A stream artifact without its final
status is not a successful workflow. `completed` here means a mock task has
completed, not that a reservation has been paid for or confirmed.

## Failure exercise

In a disposable copy of the runner, pass a made-up task ID to the second call.
Expect failure, typically JSON-RPC -32001. Restore the ID. Then change the
"Paris" fixture to `state: failed`; the result still has an HTTP 200 envelope,
but the run must fail. Restore it and rerun. To extend the exercise, add a test
for a mismatched `contextId`; it should return -32602. That extension is not
part of the automated baseline.

## Acceptance and troubleshooting

The assertions require the same task ID, valid typed draft, cancellation and
all four stream event kinds; the runner only accepts terminal completed SSE.
If continuation unexpectedly starts a new task, inspect whether `taskId` was
inside the message, not a top-level RPC parameter. If `--bind` is unknown,
check the binary version. Do not use card URLs as trusted arbitrary outbound
destinations in a production orchestrator.

See [A2A reference](../../guides/a2a.md) for exact supported version, task
retention and fault injection. Production trust, distributed agents, push
notifications and live reservations are outside this exercise.

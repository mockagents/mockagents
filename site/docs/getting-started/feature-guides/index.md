# Build reliable agent integrations

The [developer workshop](../workshop.md) teaches an application request from input
to result. The [24 hands-on labs](../labs/index.md) teach individual MockAgents
operations. These follow-on projects focus on **application acceptance criteria**:
what a client must do before it can safely use a response or ship a change.
Each runs real requests or CLI commands against a disposable local MockAgents
process, including a negative path that must be detected.

## Choose a challenge

| Project | You will prove | Prerequisite lab | Time |
| --- | --- | --- | --- |
| [MCP context lifecycle](mcp.md) | Resource and prompt resolution, stale session recovery | [MCP](../labs/mcp.md) | 15 min |
| [A2A coordinator](a2a.md) | Clarification, continuation, cancellation and terminal SSE | [A2A](../labs/a2a.md) | 20 min |
| [Scoped RAG](rag.md) | Only authorized evidence goes to generation | [Retrieval](../labs/retrieval.md), [search](../labs/search.md) | 20 min |
| [Provider boundaries](providers.md) | Native completion markers and a Gemini route migration | [Provider APIs](../labs/providers.md) | 20 min |
| [Offline stream replay](replay.md) | Exact request identity and a strict miss with no upstream | [Replay](../labs/replay.md) | 15 min |
| [Resilient fallback](chaos.md) | Bounded primary attempts, independent backup, no partial commit | [Faults](../labs/faults.md) | 15 min |
| [Consumer release gate](contracts.md) | Contract breakage versus a behavior-only regression | [Contracts](../labs/contracts.md) | 20 min |
| [Tenant isolation](tenants.md) | Private model routing, log and audit access, key revocation | [Team access](../labs/teams.md) | 25 min |

## Availability

The guide files, scenario definitions and runner are part of the
main-source learning experience, not part of the **v0.5.0** binary release.
Most exercises also run with the published v0.5.0 binary, using this source
checkout solely for fixtures. The [release page](https://github.com/mockagents/mockagents/releases/tag/v0.5.0)
is the reference for published binaries; a successful merge to main is not a
release. The [changelog](https://github.com/mockagents/mockagents/blob/main/CHANGELOG.md)
distinguishes unreleased changes.

| Track | Scope |
| --- | --- |
| Published v0.5.0 | MCP, RAG, provider v1beta and stream probes, replay, chaos, basic contract comparison, tenant access; see the contract limitation. |
| Main source | All of the above plus loopback-only A2A and Gemini `/v1` alias; detects the stricter contract schema change. |

The A2A protocol itself is released, but v0.5.0 binds its standalone server to
all interfaces, so this localhost-only course deliberately skips that exercise
on the release track. No npm, PyPI, Docker Hub or Homebrew publication is assumed.
Use a checksum-verified binary or a source build.

## Setup once

Work from a checkout containing these new files. On a disposable workstation or
CI runner, build the current source using the Go toolchain pinned in `go.mod`.
Python 3.10+ is the only client requirement; the runner uses the standard library.
Initial checkout and module downloads need internet access. All exercises use
loopback with synthetic data; no live model, provider SDK, credentials or external
database is needed.

```sh
go mod download
go build -o mockagents ./cmd/mockagents
./mockagents --version
./mockagents validate demo/workshop/feature-guides/fixtures
python demo/workshop/feature-guides/run.py all --bin ./mockagents --track main
```

On Windows use `go build -o mockagents.exe ./cmd/mockagents` and
`--bin ./mockagents.exe` (the CLI uses the explicitly supplied absolute binary).
For the release track, download the correct v0.5.0 asset from Releases, verify
it against the published `checksums.txt`, extract it and run:

```sh
python demo/workshop/feature-guides/run.py all --bin /path/to/mockagents --track release
```

Do not label a release binary as main to force main-only tests. A single release
A2A invocation exits nonzero with a skip reason; the full release run permits that
one documented skip. The contract guide explains a release limitation counted
separately from the other passing assertions.

## How the projects run

The [runner and fixtures](https://github.com/mockagents/mockagents/tree/main/demo/workshop/feature-guides)
are separate from the existing practice server and workshop. Each project creates
its own temporary directory, copies only the required fixtures, chooses ephemeral
loopback ports, starts and stops its own processes, and removes its scratch data.
It does not change the original YAML, the workshop's persistent history, or your
existing tenant database. Never point it at production. Keep the terminal private
even though only disposable keys are created.

For each lesson, run the command, open the referenced function in `run.py`, then
trace requests and the asserted decisions. For a mutation exercise work in a
temporary copy of the checkout, not a shared branch. A broken assertion must
exit nonzero; undo the mutation and verify the passing baseline again. A port
race or timed-out readiness is a failure, not a pass: check the port and binary
then rerun. Use the [troubleshooting guide](../../guides/troubleshooting.md) for
installation issues.

## Validate on every change

```sh
python -m unittest discover -s demo/workshop/feature-guides -p "test_*.py" -v
python demo/workshop/feature-guides/run.py all --bin ./mockagents --track main --report feature-guide-results.json
```

The unit checks cover incomplete and malformed stream frames, terminal markers,
non-success HTTP, raw retrieval evidence and fail-closed document filtering. The JSON report includes the binary version and SHA-256, outcome and duration
for every project (or a documented skip reason). There are no API keys, cassettes,
database files or prompts in it. A nonzero exit fails CI. Do not use the release
results as evidence for the main track. See [test suites](../../guides/test-suites.md)
for in-process fixture checks and [CI](../ci.md) for other regression gates.


## Unpublished release-candidate qualification

Release engineering can use the same projects against an exact prepared
candidate archive, rather than a development build. The candidate must match
its declared version, extracted binary SHA-256 and source commit; all eight
projects must pass, with no skips or compatibility allowances. The release
workflow validates the archive manifest and repeats the suite on the five
supported binary platforms. See [release qualification](https://github.com/mockagents/mockagents/blob/main/docs/RELEASING.md)
for the read-only workflow and evidence format. The current public quickstart
remains pinned to v0.5.0 until a release is actually published.

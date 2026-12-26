# MockAgents developer workshop

**[How the workshop uses MockAgents](HOW_MOCKAGENTS_WORKS.md)** walks through a real tool call, maps all 12 exercises to platform behavior and shows how to inspect the server's own interaction logs. You can also expand **How does the workshop use MockAgents?** above the application cards.

[Read the workshop guide online](https://mockagents.github.io/mockagents/getting-started/workshop/) or [start the workshop locally](#start-here). The interactive exercises run on your computer.

For more practice, the [hands-on labs](https://mockagents.github.io/mockagents/getting-started/labs/) use a separate server. The [first request](https://mockagents.github.io/mockagents/getting-started/labs/setup/) walks through setup, a matching rule and a fallback. Running these labs requires a source checkout. The staged classroom copy contains only the workshop.

Start with a working application, predict a failure, run it and inspect what crossed the wire. The UI and the CLI use the same three clients. The browser shares one local MockAgents server across all 12 exercises. **Live server** shows the running agents, matched scenarios, pipeline routes, injected faults and token counts. CLI checks use a fresh process per exercise. No provider accounts, API keys, telemetry services, Docker, pip packages or npm installs are needed for the exercises.

| Application | User decision | Learn | Open the project |
| --- | --- | --- | --- |
| Invoice desk | Can these invoice amounts be trusted? | Files, batch polling, JSON schema, refusals, error reconciliation | [Python](invoices/README.md) |
| Stock dispatch | Can this order be picked? | Strict function schemas, malformed arguments, multi-turn tool IDs and stock checks | [TypeScript](dispatch/README.md) |
| Incident desk | Can we share this update? | Conditional pipeline, node sequence, bounded retries and interrupted SSE | [Go](incident/README.md) |

## Start here

Clone the repository and run from its root with Python 3.10+, Node.js 24+ and the Go toolchain selected by `go.mod`. Use `python3` instead of `python` if that is the name on your machine.

```sh
git clone https://github.com/mockagents/mockagents.git
cd mockagents
go mod download
python demo/workshop/workshop.py
```

Keep the terminal open. On the same computer, open the URL after `Workshop ready at`, usually `http://127.0.0.1:7071/`. The URL after `MockAgents API at` is for API requests. If port 7071 is busy, add `--port 7072` to the launch command and use the new URL.

Choose **Invoice desk → An extra zero**. Predict whether the batch will fail, select **Run scenario**, then expand **Collect output and errors** and **Compare with the ledger**. The request succeeded, but INV-103 came back as 42000 cents against an expected 4200. A green check means the application caught the discrepancy.

- **Exercise** provides the question, expected evidence and a follow-up experiment.
- **Fixture** shows one relevant YAML file as it was when the page loaded. Open the project guide to see the client and any companion fixtures.
- **Terminal** gives both the managed command and the standalone client command. The classroom copy uses its bundled binaries with `--prebuilt`. The source version's standalone commands assume `mockagents` is on PATH. The launcher builds its own or accepts `--binary /path/to/mockagents`.
- **Live server** opens the dashboard. Start with **Incident desk → Recover from overload** and run it twice. Look for two runs with `503 → 503 → 200`. Filter the interaction log by `incident-degraded` to see six calls. The launcher reloads just that agent before each retry drill.
- **Reset** clears the page's progress and traces. Reloading the page also clears them. The server and its interaction log stay available until you stop the workshop with Ctrl+C.

## Choose how much to keep

| Command after `python demo/workshop/workshop.py` | Behavior |
| --- | --- |
| No arguments | Reuse one local server on an available port. Discard its temporary state on shutdown. |
| `--mock-port 18080 --data-dir ../my-lab` | Use a stable API address and keep SQLite interaction metadata under `../my-lab/workshop-state`. Restart with the same directory to see earlier interactions. Use a separate directory per learner. |
| `--isolated` | Use a fresh server for each UI run. The live dashboard is hidden. |
| `run incident retry` or `check` | Always use isolated servers for repeatable terminal checks. |

The dashboard refreshes every 2.5 seconds while visible. **Pause updates** freezes polling and **Refresh** takes a new snapshot. The interaction log shows up to 100 recent entries from MockAgents, with body logging disabled and a 2,000-row retention setting. Workshop runs show the last 50 client summaries in this process. Scores, summaries, counters and fixture edits are outside the log retention guarantee. Use a fresh directory for a clean history.

Open [the platform walkthrough](HOW_MOCKAGENTS_WORKS.md) for API commands, expected results and the mapping from each client to its fixtures.

The launcher builds both Go binaries from cached sources with module downloads disabled. A cold development machine needs a one-time toolchain and module setup. Run `go mod download` on a connected build machine before going offline, or use the staged classroom copy below. First build time depends on the cache. Running one client independently only needs its language runtime and a compatible MockAgents server.

## Run without a browser

```sh
python demo/workshop/workshop.py run invoices mismatch
python demo/workshop/workshop.py run dispatch orphan
python demo/workshop/workshop.py run incident cut
python demo/workshop/workshop.py check
```

A single run emits JSON with the decision, summary, events, elapsed milliseconds and pass status. The full check first validates the fixtures, runs the three YAML suites and then exercises all clients over HTTP. Expect **8 fixture cases and 12 application scenarios**. A failed check or unexpected host error returns a nonzero exit code. Compare decisions, IDs within one run, and event order. Generated IDs and elapsed times vary.

## Deploy on a classroom machine

For a source checkout on a prepared development machine, the start command above is sufficient. For a classroom without Go or a module cache, use a build machine with the **same operating system and CPU architecture**, Python, Node and the cached Go dependencies.

1. Run `python demo/workshop/stage.py ../mockagents-classroom` from the repository root. Pick a new directory outside the repository. Existing destinations are refused. Wait for the staged checks and the ready message.
2. Copy that directory intact to the classroom machine, preserving executable permissions. It contains the local binaries, workshop materials, fixtures and notices. Only Python 3.10+ and Node 24+ are required on that machine. Keep a separate copy per learner.
3. From the staged root run `python demo/workshop/workshop.py check --prebuilt` and then `python demo/workshop/workshop.py --prebuilt`. Add `--port 7072` if needed. Use the printed loopback URL. The Terminal panel uses the staged executable paths.
4. Stop with Ctrl+C. The launcher cleans up the shared mock and temporary fixtures on shutdown. A directory selected with `--data-dir` remains. Restore a learner’s edited fixtures from the original classroom copy. Go source edits require a new build on the instructor machine.

This is a local training setup. The UI has no accounts. Tabs connected to the same launcher share a server and run history. Keep it on loopback. Only run trusted source or staged copies. Use synthetic data. Manual `mockagents start` sessions can write SQLite logs to the current directory, so use a disposable working directory or set `MOCKAGENTS_DATA_DIR` to a scratch folder for those sessions.

## Teach a 45-minute session

| Minutes | Instructor action | Learner proves |
| --- | --- | --- |
| 0–5 | Start the workshop and run the clean invoice. | Find the input, returned values and final decision. Explain the difference between a canned response and the client’s own checks. |
| 5–15 | Run mismatch, refusal and partial. | Locate one business error, one refusal and one invalid request. Name the file or field that distinguishes them. |
| 15–25 | Run all four dispatch cases. | Trace the same ID across two turns, identify where broken arguments stop, and explain why a 400 differs from an empty bin. |
| 25–35 | Compare both alert routes, overload and stream cutoff. | Count pipeline nodes and HTTP attempts. Show why an HTTP 200 alone cannot certify a complete stream. |
| 35–45 | Choose one project’s practice task. Change a copy, predict the failure, rerun, restore and verify. | Demonstrate a failing check, explain the fix and show a green rerun. |

For a five-minute demo, show **An extra zero**, **A mismatched ID** and **An interrupted bulletin**. Ask the group which layer catches each problem before running it. The answers are the ledger check, MockAgents strict tool validation and the stream consumer.

## Troubleshooting

| Symptom | Action |
| --- | --- |
| Module lookup disabled or Go toolchain unavailable | Prepare the Go cache on the build machine, or use the staged folder with `--prebuilt`. |
| Browser returns 403 | Use the printed URL with `127.0.0.1` and the correct port. Open the page directly. |
| An attempt unexpectedly succeeds immediately | Standalone fault counters survive client restarts. Restart the mock server or use the managed command. |
| The wrong reply appears | Serve only that project’s `fixtures` directory. Check its model name, scenario order and turn conditions. |
| The fixture tab still shows an older edit | Restart the workshop and reload the page. The live server takes a private copy of the fixtures at startup. |
| A check fails after an edit | Expand the trace, compare the decision with `catalog.json`, restore the changed copy and repeat. Restart the launcher to rebuild Go or reload the catalog. |

## Maintainer checks from a source checkout

```sh
python -m unittest discover -s demo/workshop/tests -v
python demo/workshop/tests/live.py
go test ./demo/workshop/... -count=1
python demo/workshop/workshop.py check
node demo/workshop/tests/browser.cjs
```

The live integration check exercises the shared process twice, verifies retained metadata and checks cleanup. The optional last command uses the existing `gui/` development installation of Playwright and axe-core with installed Chrome. Set `WORKSHOP_BROWSER=msedge` for Edge. It checks the live registry, retry history, agent filter, all lessons, fixture and terminal views, trace expansion, reset, keyboard navigation, accessibility and desktop/mobile widths. These test packages are unnecessary for learners.

To add an exercise, implement a generated-input case in a client, add a distinct fixture and suite assertion where applicable, then register its goal, expected decision and practice question in [catalog.json](catalog.json). Update the coverage expectations and rerun the checks. The launcher accepts only registered app/case pairs.

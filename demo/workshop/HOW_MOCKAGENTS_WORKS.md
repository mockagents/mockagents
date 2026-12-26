# How the workshop uses MockAgents

[Read the workshop guide online](https://mockagents.github.io/mockagents/getting-started/workshop/) or follow the stock check below. The table shows what happens at each step, even if you haven't started the workshop.

To run the exercises, start the Python workshop on your computer. It serves the browser UI on port `7071` by default and starts MockAgents on a second port with nine agents and one pipeline. Each exercise runs a client against that same server. Open **Live server** to see the API address, loaded fixtures and recent interactions.

The easiest way to see the difference is to give the model a valid stock result with the wrong tool call ID. You can see exactly who made the mistake, who detected it and why the exercise passed.

## See a platform decision in the browser

1. [Start the workshop](README.md#start-here) or use the [classroom instructions](README.md#deploy-on-a-classroom-machine). Open the URL after `Workshop ready at` in your terminal, usually `http://127.0.0.1:7071/`. Select **Stock dispatch → A mismatched ID**.
2. Open **Fixture**. In [stock.yaml](dispatch/fixtures/stock.yaml), find `metadata.name: stock-desk`, `model: workshop-stock` and `strict_tools: { level: strict }`. The first identifies the agent in the management API. The second selects it in a Chat Completions request. The third tells MockAgents to reject a broken tool exchange.
3. Return to **Exercise**, select **Run scenario**, then expand the three entries under **Run trace**.

| Trace entry | What to inspect | Who did it |
| --- | --- | --- |
| **Request a stock check** | The client requests three PACK-7 units using `request.model = workshop-stock`. The first reply has `status = 200`. Find `json.choices[0].message.tool_calls[0].id`. | MockAgents matches the first-turn `check` scenario and asks for `check_stock`. It supplies a call ID. |
| **Read the local inventory** | Compare `expected_call_id` with `result.tool_call_id`. The latter says `call_unrelated`. | The TypeScript client looks up eight units in its local map and deliberately introduces a bad ID. |
| **Return the tool result** | In `request.messages`, compare the assistant's original ID with the tool result. Inspect `status = 400` and `json.error.type = invalid_request_error`. | MockAgents validates the incoming message history. The client handles the rejection and issues no pick ticket. |

**Why does a 400 pass?** The scenario asks whether the system rejects an unrelated result. The client reports `rejected`. The workshop compares it with the expected decision in [catalog.json](catalog.json). The green check means the guard worked.

**Control run.** Select **Pick from stock**. Both IDs now match within the run. MockAgents returns HTTP 200 twice. The client checks the final reply against its own stock count and reports `pick`. Generated IDs change between runs.

## Follow a single run

```mermaid
sequenceDiagram
    participant Browser
    participant Workshop as Python workshop
    participant Client as Sample client
    participant MA as MockAgents
    Workshop->>MA: Start once with all workshop fixtures
    Browser->>Workshop: POST /run/dispatch/orphan
    Workshop->>MA: GET /api/v1/ready
    MA-->>Workshop: 200 ready
    Workshop->>Client: Start Node with case and port
    Client->>MA: POST /v1/chat/completions
    MA-->>Client: 200 and check_stock call
    Client->>Client: Look up PACK-7 and change the ID
    Client->>MA: POST /v1/chat/completions with wrong ID
    MA-->>Client: 400 invalid_request_error
    Client-->>Workshop: Decision and trace
    Workshop-->>Browser: Check passed, decision rejected
    Browser->>Workshop: GET /platform
    Workshop->>MA: Read registry and interaction metadata
    MA-->>Workshop: Agent and log entries
    Workshop-->>Browser: Dashboard with client summaries
```

- **Browser.** [workshop.js](web/workshop.js) loads `GET /catalog` and submits `POST /run/{app}/{case}`. The browser network panel shows those requests. The sample client's provider traffic happens in another process. The outer workshop request can return 200 even when a simulated provider call returned 400 or 503.
- **Launcher.** In [workshop.py](workshop.py), `Workshop.__init__` validates each fixture directory. The `server()` context manager copies the three projects' YAML (excluding test suites) into a private directory, launches `mockagents start`, waits for readiness and passes the chosen port to the client. With `--prebuilt` the executable is `demo/workshop/bin/mockagents.exe` on Windows. The source launcher can build the binary or accept its path with `--binary`.
- **MockAgents.** The server loads the workshop agents and pipeline. It handles protocol requests, scenario matching, strict tool checks, graph execution, fault injection or streaming as configured. The simulated responses come from fixtures. No provider credentials or external model are involved.
- **Client and grading.** The language-specific client makes the business decision and emits a JSON report. `Workshop.run()` compares the decision with the catalog and checks additional invoice and incident evidence. **Run trace** contains client-selected details. The platform's interaction log is a separate record.

## Read the live dashboard

Select **View activity on the live server** after a run. The workshop reads fixed loopback routes in [monitor.py](monitor.py). It supplies no general-purpose API proxy.

| Display | Where it comes from | What to check |
| --- | --- | --- |
| Status and address | `GET /api/v1/ready` and the launcher | The same API port remains active as you change applications. |
| Registered agents | `GET /api/v1/agents` and `GET /api/v1/pipelines` | Find `stock-desk`, its model and fixture. Find the three agents and two edges in `incident-routing`. |
| Interaction log | `GET /api/v1/logs?limit=100&fields=meta` | Filter by `stock-desk`. Look for `check` and HTTP 200 followed chronologically by 400. Rejection before matching can leave the scenario blank. The table shows newest entries first. |
| Workshop runs | The clients' JSON evidence, summarized in memory | Find `dispatch / orphan` and `200 → 400`. Compare completed batch lines, graph nodes, fault evidence and each app's decision. |

**Try a fault twice.** Choose **Incident desk → Recover from overload**. Before each run the launcher calls `POST /api/v1/agents/incident-degraded/reload` so the configured first two attempts fail again. Expect `triage → lead`, two 503s and then 200. The server log includes separate pipeline nodes marked **Node**. Log writes are asynchronous, so use **Refresh** if an entry is still pending. The client trace gives the exact order of attempts.

**Read the token count.** A run sums the `prompt_tokens` and `completion_tokens` fields that clients received from successful batch lines, dispatch replies or the final stream usage frame. The numbers simulate provider usage. They exclude internal pipeline calls and replies without usage. An interrupted stream can show a dash.

**Check an invoice batch.** MockAgents processes batch lines internally, so invoice results appear in **Workshop runs**. The **HTTP sequence or batch result** column uses the job's completed and failed counts for invoices. A line rejected before execution has no HTTP status. In **A failed batch line**, expect **1 of 2 completed · 1 failed**. Open **Poll the batch** for the job ID and **Collect output and errors** for the rejected invoice. In **An extra zero**, both lines complete and the ledger still catches the wrong amount.

**Verify persistence.** Start from the repository root with the following command. Add `--prebuilt` in a staged copy.

```sh
python demo/workshop/workshop.py --mock-port 18080 --data-dir ../my-lab
```

Run the stock exercise, then inspect the same server directly in a second terminal.

```sh
curl "http://127.0.0.1:18080/api/v1/agents"
curl "http://127.0.0.1:18080/api/v1/logs?limit=10&fields=meta"
```

Stop with Ctrl+C and repeat the startup command from the same directory. The interaction metadata remains. The browser score, client summaries and fail-first counter start over. Without `--data-dir`, shutdown removes temporary state. The `--isolated` option and CLI `run` and `check` start a fresh mock per case. No existing server on port 8080 is required.

## Watch MockAgents directly in two PowerShell windows

Keep the workshop page open. This exercise runs the **same TypeScript client and the same fixture** against a second server that you control. The Windows examples assume you staged the classroom copy at `C:\workspace\MockAgents-Live`. Substitute your own location. If using a source checkout, switch to its `demo\workshop` directory in both windows and replace `.\bin\mockagents.exe` with your local MockAgents executable.

### Window 1 · Start the API server

Use a fresh PowerShell window with the default local configuration. Port 18081 is just for this exercise. If occupied, pick another free port and change it in both windows.

```powershell
Set-Location 'C:\workspace\MockAgents-Live\demo\workshop'
$env:MOCKAGENTS_DATA_DIR = Join-Path $env:TEMP ("stock-lab-" + [guid]::NewGuid())
New-Item -ItemType Directory -Path $env:MOCKAGENTS_DATA_DIR | Out-Null
$env:MOCKAGENTS_LOG_BODIES = 'none'
.\bin\mockagents.exe start --host 127.0.0.1 --port 18081 --agents-dir .\dispatch\fixtures
```

Leave this window running. It uses a new scratch directory for local logs, with request and response body storage disabled.

### Window 2 · Confirm the fixture, run both cases and inspect the logs

```powershell
Set-Location 'C:\workspace\MockAgents-Live\demo\workshop'
$port = 18081
$api = "http://127.0.0.1:$port/api/v1"
(Invoke-RestMethod "$api/ready").status
(Invoke-RestMethod "$api/agents") |
    Format-Table name, model, protocol, scenario_count, tool_count
(Invoke-RestMethod "$api/agents/stock-desk").spec.behavior.strict_tools
```

Expect `ready`, then `stock-desk`, model `workshop-stock`, protocol `openai-chat-completions`, six scenarios, one tool and strict validation. These values come from the running server.

```powershell
$valid = node .\dispatch\app.mts available --port $port | ConvertFrom-Json
$wrong = node .\dispatch\app.mts orphan --port $port | ConvertFrom-Json
$valid.decision
$wrong.decision
$wrong.events[1].data | ConvertTo-Json -Depth 6
$wrong.events[2].data.json.error | ConvertTo-Json
```

The decisions should be `pick` and `rejected`. Now query **MockAgents itself**. Log writes are asynchronous. If fewer than four rows appear, rerun this last command after a moment.

```powershell
(Invoke-RestMethod "$api/logs?limit=10") |
    Sort-Object id |
    Format-Table id, agent_name, scenario_name, response_status, tool_calls_count, request_path
```

With a fresh server and the two commands above, the observed sequence is as follows.

| Client run | Turn | MockAgents scenario | HTTP | Tool calls | Meaning |
| --- | --- | --- | --- | --- | --- |
| available | 1 | check | 200 | 1 | Ask the client for inventory |
| available | 2 | confirm | 200 | 0 | Accept the tool result and respond |
| orphan | 1 | check | 200 | 1 | Ask again in a new session |
| orphan | 2 | No matched scenario | 400 | 0 | Reject the bad ID before choosing a reply |

All four rows identify `stock-desk` and `/v1/chat/completions`. Add `session_id` to the selected columns to see the two pairs. A session ID groups the two requests. A tool call ID connects the specific function request and its result.

Stop the additional API server with **Ctrl+C** in Window 1. The temporary log directory remains under the path printed by `$env:MOCKAGENTS_DATA_DIR` in that window. The workshop on 7071 is independent.

## What MockAgents contributes to all 12 exercises

### Invoice desk · Python

[app.py](invoices/app.py) uploads two JSONL requests with `POST /v1/files`, starts a job with `POST /v1/batches`, polls `GET /v1/batches/{id}` and fetches the result files with `GET /v1/files/{id}/content`. MockAgents processes the valid rows internally through the Chat Completions handler using [extractor.yaml](invoices/fixtures/extractor.yaml). The example simulates extraction by invoice ID. Python owns the ledger and joins results by `custom_id`.

| Exercise | MockAgents behavior | Client decision |
| --- | --- | --- |
| Two matching invoices | Returns 6400 and 2850 cents for INV-101 and INV-102. | `matched` after checking both against the ledger. |
| An extra zero | The `extra-zero` rule returns 42000 cents for INV-103. The batch has zero failed requests. | `mismatch` because the ledger says 4200. |
| A restricted document | The `restricted` rule returns a refusal for INV-104. | `refused` before parsing a payment amount. |
| A failed batch line | The client targets embeddings on one line of a chat batch. MockAgents puts that line in the error file. | `invalid-request` while retaining the good invoice. |

### Stock dispatch · TypeScript

[app.mts](dispatch/app.mts) sends Chat Completions requests to `POST /v1/chat/completions` with the same `X-Session-Id` across turns. The YAML defines which call to propose. The actual inventory lookup in this application reads a local TypeScript map. Changing the fixture's example tool response alone does not change that map.

| Exercise | MockAgents behavior | Client decision |
| --- | --- | --- |
| Pick from stock | `check` requests PACK-7, then `confirm` recommends picking. | `pick` because eight units cover three. |
| An empty bin | `empty-bin` requests PACK-9, then `backorder` responds. | `backorder` because zero units are available. |
| Broken tool arguments | `broken-json` supplies an incomplete JSON string in a successful HTTP response. | `blocked` with zero local lookups and no second request. |
| A mismatched ID | Strict validation rejects the wrong tool call ID on turn two. | `rejected` after the 400. |

### Incident desk · Go

[main.go](incident/main.go) first calls `POST /api/v1/pipelines/incident-routing/run`. MockAgents executes [the graph](incident/fixtures/pipeline.yaml). The [router](incident/fixtures/router.yaml) emits a label that selects an edge. Go chooses the writer model and requests a separate server-sent event stream through `POST /v1/chat/completions`.

| Exercise | MockAgents behavior | Client decision |
| --- | --- | --- |
| Checkout outage | `PAGE` selects `triage → lead`. The bulletin stream finishes. | `lead` with a complete draft. |
| Elevated latency | `WATCH` selects `triage → monitor`. The other branch stays idle. | `monitor` with a complete digest. |
| Recover from overload | [degraded.yaml](incident/fixtures/degraded.yaml) sets `fail_first: 2`. The writer returns 503, 503, 200. | Go retries only the writer with 50 ms and 100 ms pauses. One pipeline run, final decision `lead`. |
| An interrupted bulletin | [interrupted.yaml](incident/fixtures/interrupted.yaml) cuts the HTTP 200 stream after three text chunks. | `withheld` because the stop reason and final `[DONE]` marker are missing. |

The **Fixture** tab shows one relevant file per exercise. Multiple files work together, especially for the incident graph. Restart the launcher and refresh the page after editing a fixture. The default server uses its startup copy throughout the session. Restart a manually launched server after changing its fixtures or to reset its fail-first counter.

## Test the fixture separately from the application

From the Windows classroom root, run these commands individually.

```powershell
Set-Location 'C:\workspace\MockAgents-Live'
.\demo\workshop\bin\mockagents.exe test --agents-dir .\demo\workshop\dispatch\fixtures .\demo\workshop\dispatch\fixtures\suite.yaml
python .\demo\workshop\workshop.py run dispatch orphan --prebuilt
python .\demo\workshop\workshop.py check --prebuilt
```

- The first command checks three rules in the [stock suite](dispatch/fixtures/suite.yaml). It exercises the mock definition without running Node.
- The second runs the actual Node client with a private MockAgents server. Inspect `events`, `decision` and `passed`.
- The third validates all fixtures, runs eight YAML cases and executes the 12 application scenarios. A normal click in the browser runs only the selected application scenario.

The current workshop covers these three integrations. For example, it does not start an MCP server, an A2A server, a vector database exercise or the full MockAgents web console. See the [instructor guide](README.md) for independent projects and classroom setup.

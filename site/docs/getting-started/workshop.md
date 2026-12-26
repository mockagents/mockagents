# Developer workshop

See which rule matched a request, why a tool call failed and how an application recovered.
Each exercise runs an actual client against MockAgents on your computer. All inputs and
model replies are synthetic. You can run the exercises without a provider account or API key.

[Browse the workshop on GitHub](https://github.com/mockagents/mockagents/tree/main/demo/workshop)

Want to change a rule or try another protocol? The [hands-on labs](labs/index.md)
use a separate practice server. For application-level acceptance checks beyond the workshop,
try the [integration projects](feature-guides/index.md). Continue from [Invoice desk](labs/batch.md),
[Stock dispatch](labs/tools.md) or [Incident desk](labs/pipelines.md).

## Start the workshop

Install Git, Python 3.10 or later, Node.js 24 or later, and the Go toolchain selected
by the repository's `go.mod`. The first setup downloads the source and Go modules.
After setup, the labs run offline. Use `python3` if needed.

```sh
git clone https://github.com/mockagents/mockagents.git
cd mockagents
go mod download
python demo/workshop/workshop.py
```

Keep the terminal open. On the same computer, open the URL after `Workshop ready at`,
usually `http://127.0.0.1:7071/`. The URL after `MockAgents API at` is for API requests.
If the workshop port is occupied, add `--port 7072` to the launch command and use the new URL.

## Follow your first request

1. Choose **Stock dispatch → A mismatched ID**. Open **Fixture** and find `strict_tools`.
2. Select **Exercise → Run scenario**. In **Run trace**, compare the ID MockAgents
   assigned with the ID returned by the TypeScript client.
3. Open **Live server** and filter by `stock-desk`. Look for a 200 followed by a 400.
   The newest interaction is at the top. The application rejected the unsafe pick,
   so the exercise passed.
4. Return to **Exercises** and run **Pick from stock**. Compare the two successful
   requests with the rejected exchange.

## Pick a learning path

| Independent project | Practice | Inspect in the dashboard |
| --- | --- | --- |
| [Invoice desk · Python](https://github.com/mockagents/mockagents/tree/main/demo/workshop/invoices) | Process a JSONL batch and catch a tenfold amount error, a refusal or a failed line. | Client summaries include batch failures and simulated token counts. Internal batch lines can be absent from the server log. |
| [Stock dispatch · TypeScript](https://github.com/mockagents/mockagents/tree/main/demo/workshop/dispatch) | Check stock, validate arguments and carry a tool call ID across turns. | Compare HTTP status, agent and matched scenario. |
| [Incident desk · Go](https://github.com/mockagents/mockagents/tree/main/demo/workshop/incident) | Follow a conditional pipeline, retry an overload and withhold a partial bulletin. | Compare `triage → lead` with `triage → monitor`. Run **Recover from overload** twice and verify `503 → 503 → 200` each time. |

## Keep history or start clean

The workshop shares one server until you press Ctrl+C. The dashboard reads interaction
metadata from MockAgents and shows the latest 50 client reports from this session.
**Reset** clears browser progress. To preserve interaction metadata between sessions,
stop the launcher and restart it with the same directory each time.

```sh
python demo/workshop/workshop.py --mock-port 18080 --data-dir ../my-lab
```

Use only synthetic data. Keep the workshop and its API on loopback, with a separate
working directory per learner. To start a new server per exercise, use `--isolated`.
The terminal checks always run in isolation.

```sh
python demo/workshop/workshop.py run incident retry
python demo/workshop/workshop.py check
```

Expect eight fixture checks and twelve application scenarios. For a guided session, see the
[45-minute instructor guide and offline setup](https://github.com/mockagents/mockagents/blob/main/demo/workshop/README.md)
and [how the workshop uses MockAgents](https://github.com/mockagents/mockagents/blob/main/demo/workshop/HOW_MOCKAGENTS_WORKS.md).

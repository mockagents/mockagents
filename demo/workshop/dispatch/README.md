# Stock dispatch · TypeScript

A store requests three units. The model proposes a tool call and the client reads an in-memory inventory. Only the exact requested SKU is allowed. A second model request carries the original call ID and the result. The client checks the recommendation before printing a pick or backorder decision. There are no warehouse writes.

## Launch independently

Use Node.js 24+ and a local MockAgents binary. No npm install is required. In this directory, start a loopback server in a clean terminal and use another for the commands below.

```sh
mockagents start --host 127.0.0.1 --port 8080 --agents-dir fixtures
```

```sh
node app.mts available
node app.mts empty
node app.mts malformed
node app.mts orphan
```

Both commands accept `--port`. Stop MockAgents with Ctrl+C. Every request sequence uses a fresh session ID. See [the client](app.mts) and [the strict tool fixture](fixtures/stock.yaml).

| Case | Expected decision | Evidence |
| --- | --- | --- |
| available | pick | PACK-7 has eight units. The assistant asks once, then confirms the pick. |
| empty | backorder | PACK-9 has zero units. This is a successful lookup. |
| malformed | blocked | The first reply has broken JSON. The tool receives zero calls. |
| orphan | rejected | The lookup succeeded, but the client returns an unrelated call ID. The server returns HTTP 400. |

## Practice a two-turn contract

Run `mockagents test --agents-dir fixtures fixtures/suite.yaml`. The suite checks which call the mock proposes. The local inventory in the client supplies the actual result over HTTP. The configured fixture tool responses are used in the declarative runner.

In a disposable client copy, reduce PACK-7 to two units and run `available`. The script should exit nonzero because the canned pick disagrees with inventory. Change the second-turn fixture for PACK-7 to recommend a backorder, restart and verify the decision is now `backorder`. Restore both copies before running the default checks. Explain why matching the call ID cannot prove that a pick is safe.

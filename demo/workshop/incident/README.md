# Incident desk · Go

An operator receives a checkout alert. A native [MockAgents graph](fixtures/pipeline.yaml) chooses a specialist. The [Go client](main.go) sends the specialist’s text to a streaming writer, then verifies the completion signals before showing a bulletin. No alert is sent.

## Launch independently

From this directory use a local MockAgents binary and the Go toolchain selected by the repository. Start the server and client in separate terminals.

```sh
mockagents start --host 127.0.0.1 --port 8080 --agents-dir fixtures
```

```sh
go run . outage
go run . latency
go run . retry
go run . cut
```

Both commands accept `--port` after the command or case name. Stop the server with Ctrl+C. **Restart the server before repeating retry.** The fail-first counter belongs to the agent and survives a new client connection. The guided workshop automatically reloads the degraded agent before each retry drill. CLI checks start fresh servers.

| Case | Expected decision | Evidence |
| --- | --- | --- |
| outage | lead | The PAGE edge selects triage → lead and the writer finishes. |
| latency | monitor | Only the WATCH edge fires. No incident lead runs. |
| retry | lead | One pipeline run, writer responses 503 → 503 → 200, bounded pauses of 50 and 100 ms. |
| cut | withheld | Three text chunks arrive. No stop reason or final marker reaches the client. |

## Practice a stream failure

Use `mockagents test --agents-dir fixtures fixtures/suite.yaml` for the graph and `go test . -count=1` for stream and retry tests. The management endpoint runs the graph. A separate Chat Completions call streams the bulletin.

In a disposable fixture copy, remove `truncate_after_chunks` from [the interrupted writer](fixtures/interrupted.yaml). Restart and rerun `cut`. Confirm the client now sees both a stop reason and a final marker. Restore the cutoff. Try increasing the chunk size to five words. The short bulletin now finishes before the fault can fire. This is why the workshop verifies the observed chunk count and terminal markers.

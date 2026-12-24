# Managing agents on a running server

There are four ways to change what a server serves without restarting it. Pick one per
environment, so you always know where the truth is.

| Way | Good for | Source of truth |
|---|---|---|
| [`--watch`](#edit-files-with-watch) | Writing mocks on your machine | Your files |
| [`mockagents add` and `rm`](#add-and-remove-from-the-command-line) | CI, a shared or remote server | The server |
| [Management API](#use-the-api) | Your own tools | The server |
| [Web console](web-console.md) | People who do not write YAML | The server |

An AI assistant can also manage agents over MCP; see
[`mockagents mcp --manage`](mcp.md).

## Edit files with `--watch`

```bash
mockagents start --watch
```

Save a file and the agent reloads in well under a second.

- **An invalid file is ignored.** The previous version keeps serving and the log shows a
  warning with the reason. If an edit seems to have no effect, look there first.
- Deleting or renaming a file removes its agent.
- Only the top folder is watched, and only `kind: Agent`. Restart the server after you
  change a pipeline, a search service, or a vector collection.

## Add and remove from the command line

```bash
mockagents add new-agent.yaml              # fails if the name exists
mockagents add new-agent.yaml --replace    # create or overwrite
mockagents rm new-agent --keep-file        # stop serving, keep the file
mockagents rm new-agent --yes              # stop serving and delete the file
```

These talk to `http://localhost:8080`. For another server, use `--server` and
`--api-key`, or set `MOCKAGENTS_SERVER` and `MOCKAGENTS_API_KEY`.

!!! warning "`rm` deletes the file on the server"
    That includes a file you wrote by hand. Use `--keep-file` to keep it.

The server validates the agent with the same rules as `mockagents validate`, and rejects
it with a list of errors if it is not valid. A successful `add` is live at once and
saved in the server's agents directory, so it survives a restart.

The server therefore needs **write access** to that directory. With a read-only mount,
such as `:ro` in Docker or a ConfigMap in Kubernetes, `add` fails with `HTTP 500` and
nothing changes.

## Use the API

```bash
# Read an agent as YAML
curl -s http://localhost:8080/api/v1/agents/new-agent -H 'Accept: application/yaml'

# Create or replace it
curl -s -X PUT http://localhost:8080/api/v1/agents/new-agent \
  --data-binary @new-agent.yaml

# Remove it
curl -s -X DELETE 'http://localhost:8080/api/v1/agents/new-agent?keep_file=true'
```

### Do not overwrite each other

A plain PUT overwrites whatever is there. When several people or jobs write to one
server, send back the `ETag` you read. The server answers `412` if the agent has changed
since:

```bash
ETAG=$(curl -sI -X GET http://localhost:8080/api/v1/agents/new-agent \
  | awk 'tolower($1) == "etag:" { print $2 }' | tr -d '\r')
curl -s -o /dev/null -w '%{http_code}\n' -X PUT \
  http://localhost:8080/api/v1/agents/new-agent \
  -H "If-Match: $ETAG" --data-binary @new-agent.yaml
```

Send `If-None-Match: *` to create an agent only if it does not exist yet.

## In a test

Tests can add the agent they need and remove it afterwards. Give each test its own model
name, and tests can run in parallel against one server:

```python
def test_refund(mock_server):
    agent = load_yaml("refund.yaml")
    agent["metadata"]["name"] = agent["spec"]["model"] = f"refund-{uuid4().hex[:8]}"
    requests.put(f"{mock_server}/api/v1/agents/{agent['metadata']['name']}", json=agent)
```

## Related

[Management API](management-api.md) · [CLI reference](cli-reference.md) ·
[Multi-tenancy](multi-tenancy.md) for who may change what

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
- Deleting a file removes its agent. So does renaming it to something that is not
  `.yaml`, `.yml`, or `.json`.
- The agents folder must exist. Only its top level is watched, and only `kind: Agent`.
  Restart the server after you change a pipeline, a search service, or a vector collection.

## Add and remove from the command line

`new-agent.yaml` is any agent file whose `metadata.name` is `new-agent`:

```bash
mockagents add new-agent.yaml              # fails if the name exists
mockagents add new-agent.yaml --replace    # create or overwrite
```

Then use one of these to remove it:

```bash
mockagents rm new-agent --yes              # stop serving and delete the file
mockagents rm new-agent --keep-file        # stop serving until the next restart
```

These talk to `http://127.0.0.1:8080`. For another server, use `--server` and
`--api-key`, or set `MOCKAGENTS_SERVER` and `MOCKAGENTS_API_KEY`.

!!! warning "`rm` deletes the file on the server"
    That includes a file you wrote by hand. Use `--keep-file` to keep it.

The server validates the agent with the same rules as `mockagents validate`, and rejects
it with a list of errors if it is not valid. A successful `add` is live at once and
saved in the server's agents directory, so it survives a restart.

The server therefore needs **write access** to that directory. With a read-only mount,
such as `:ro` in Docker or a ConfigMap in Kubernetes, `add` and `rm --yes` fail with
`HTTP 500` and nothing changes. `rm --keep-file` still works there.

A server that was started without an agents directory runs on its built-in example agent and
keeps added agents in memory only. The answer then says `"persisted":false`.

## Use the API

```bash
# Read an agent as YAML
curl -s http://127.0.0.1:8080/api/v1/agents/new-agent -H 'Accept: application/yaml'

# Create or replace it
curl -s -X PUT http://127.0.0.1:8080/api/v1/agents/new-agent \
  --data-binary @new-agent.yaml

# Remove it
curl -s -X DELETE 'http://127.0.0.1:8080/api/v1/agents/new-agent?keep_file=true'
```

### Do not overwrite each other

A plain PUT overwrites whatever is there. When several people or jobs write to one
server, send back the `ETag` you read. The server answers `412` if the agent has changed
since:

```bash
ETAG=$(curl -sI -X GET http://127.0.0.1:8080/api/v1/agents/new-agent \
  | awk 'tolower($1) == "etag:" { print $2 }' | tr -d '\r')
curl -s -o /dev/null -w '%{http_code}\n' -X PUT \
  http://127.0.0.1:8080/api/v1/agents/new-agent \
  -H "If-Match: $ETAG" --data-binary @new-agent.yaml   # 200, or 412 if it changed
```

Send `If-None-Match: *` to create an agent only if it does not exist yet.

## In a test

Tests can add the agent they need and remove it afterwards. Give each test its own model
name, and tests can run in parallel against one server:

```python title="test_new_agent.py"
from uuid import uuid4

import pytest
import requests
import yaml

SERVER = "http://127.0.0.1:8080"


@pytest.fixture
def model():
    with open("new-agent.yaml") as f:
        agent = yaml.safe_load(f)
    name = f"test-{uuid4().hex[:8]}"
    agent["metadata"]["name"] = agent["spec"]["model"] = name
    url = f"{SERVER}/api/v1/agents/{name}"
    requests.put(url, json=agent).raise_for_status()
    yield name
    requests.delete(url).raise_for_status()


def test_answers(model):
    body = {"model": model, "messages": [{"role": "user", "content": "hi"}]}
    assert requests.post(f"{SERVER}/v1/chat/completions", json=body).ok
```

## Related

[Management API](management-api.md) · [CLI reference](cli-reference.md) ·
[Multi-tenancy](multi-tenancy.md) for who may change what

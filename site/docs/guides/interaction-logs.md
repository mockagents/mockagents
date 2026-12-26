# Interaction logs

The server records each call to a model endpoint: which agent and scenario answered, how
long it took, and the bodies. When a test fails, this is the quickest way to see what your
app really sent.

Not recorded are search, vector database, file, and token-count requests, the management
API, and the separate `mcp` and `a2a` servers. The text of **streamed answers** is not
stored either; the request is.

## Read the log

=== "Command line"

    ```bash
    mockagents logs --since 10m
    mockagents logs --agent shop --limit 20
    mockagents logs --session demo-1 --output json
    ```

    The command reads the database file, so run it on the same machine as the server, from
    the same folder or with the same `MOCKAGENTS_DATA_DIR`. It also works after the server
    has stopped.

=== "API"

    ```bash
    curl -s 'http://127.0.0.1:8080/api/v1/logs?limit=5&fields=meta' | jq
    curl -s http://127.0.0.1:8080/api/v1/logs/1 | jq
    ```

    `fields=meta` leaves out the bodies. You can also filter with `agent`, `session_id`,
    `session_prefix`, `since`, and `until`. You get 50 entries unless you set `limit`, which
    can be up to 1000; use `offset` for older ones.

=== "Live"

    ```bash
    curl -N http://127.0.0.1:8080/api/v1/logs/stream
    ```

    A stream of server-sent events, one for each request.

=== "Console"

    Open **Logs** and switch on **Live**. See [Web console](web-console.md).

## Debug with it

**"Why did I get this answer?"** Look at `scenario_name`. `_fallback` means that no
scenario matched and the agent has no default. Otherwise an earlier scenario matched
first.

**"What did my app send?"** Open the entry and read `request_body`.

**"What happened in this conversation?"** Send an `X-Session-Id` header, then filter by
session.

You can check these in a test too. This one uses the `shop` agent from
[Test suites](test-suites.md#write-one):

```python title="check_log.py"
import json
import time
import urllib.request
import uuid

from openai import OpenAI

base = "http://127.0.0.1:8080"
session = f"test-{uuid.uuid4().hex[:8]}"
client = OpenAI(base_url=f"{base}/v1", api_key="mock")
client.chat.completions.create(
    model="shop",
    messages=[{"role": "user", "content": "where is my order?"}],
    extra_headers={"X-Session-Id": session},
)

time.sleep(0.5)  # entries are written in the background
with urllib.request.urlopen(f"{base}/api/v1/logs?session_id={session}") as reply:
    entry = json.load(reply)[0]
assert entry["agent_name"] == "shop"
assert entry["scenario_name"] == "order"
assert "where is my order?" in entry["request_body"]
```

## Decide what is stored

By default the log keeps full request and response bodies **without redaction**. If your
prompts hold personal data or secrets, change that before you start the server:

| `MOCKAGENTS_LOG_BODIES` | Stores |
|---|---|
| `full` (default) | Everything, up to 1 MiB for each body |
| `sanitized` | Bodies with three patterns masked: `sk-…`, `key-…`, and `Bearer …`. Other kinds of keys, names, and other personal data stay readable |
| `none` | No bodies. Agent, scenario, status, and timing are kept. Costs read as zero |

Limit the size with `MOCKAGENTS_LOG_MAX_ROWS=10000`, which keeps the newest rows. There is
no limit by default.

## Clear it

```bash
curl -s -X DELETE http://127.0.0.1:8080/api/v1/logs
```

```json
{ "deleted_count": 12 }
```

This deletes all entries. Filters such as `agent` are ignored.

## Where it is

The log is a SQLite file, `.mockagents.db`, in `MOCKAGENTS_DATA_DIR` or the folder you
started the server from. Add `.mockagents*.db*` to `.gitignore`.

In [multi-tenant mode](multi-tenancy.md) the API needs a key, each tenant sees and
clears only its own rows, and clearing needs the admin role. `mockagents logs` reads the
file directly and shows all of them.

If the database cannot be opened, the server starts anyway, logs `interaction logging
disabled`, and the log routes return `503`.

## Related

[Observability](observability.md) for metrics and traces ·
[Costs and quotas](costs-and-quotas.md) · [Security](security.md)

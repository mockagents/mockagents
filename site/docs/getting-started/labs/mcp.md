# Connect a weather tool over MCP

Test a travel assistant's Model Context Protocol (MCP) client. Discover what the server offers, call one tool and handle a missing argument. Allow 10 minutes.

[Prepare the practice files](setup.md) once. Run these commands from the repository root.

## Start the dedicated HTTP server

```sh
./mockagents mcp --agents-dir .mockagents-lab/mcp --port 8181
```

Keep it running. In another terminal start the helper and paste the Python blocks in order.

```sh
python -i demo/workshop/labs/client.py
```

## Negotiate a session

```python
version = "2025-11-25"
params = {"protocolVersion": version, "capabilities": {}, "clientInfo": {"name": "desk", "version": "1"}}
headers = {"Accept": "application/json"}
def mcp(message):
    return request("/mcp", {"jsonrpc": "2.0", **message}, port=8181, headers=headers)

start = mcp({"id": 1, "method": "initialize", "params": params})
assert start.status == 200
headers["Mcp-Session-Id"] = start.headers["Mcp-Session-Id"]
headers["MCP-Protocol-Version"] = start.body["result"]["protocolVersion"]
assert mcp({"method": "notifications/initialized"}).status == 202
```

Keep the blank line after the function in interactive Python. If a session expires, repeat initialization with fresh headers.

## Discover the available tools, resources and prompts

```python
for i, kind in enumerate(["tools", "resources", "prompts"], 2):
    result = mcp({"id": i, "method": kind + "/list"}).body["result"]
    print(result[kind])

```

Find `get_forecast`, `mock://weather/today` and `greet`. Check the tool schema for its required city.

## Separate a tool failure from an HTTP failure

```python
call = {"method": "tools/call", "params": {"name": "get_forecast", "arguments": {"city": "tokyo"}}}
ok = mcp({"id": 5, **call})
assert ok.body["result"]["content"][0]["text"] == "Tokyo: sunny, 22C"
call["params"]["arguments"] = {}
bad = mcp({"id": 6, **call})
assert bad.status == 200 and bad.body["result"]["isError"]
```

Ask for the missing city before offering travel advice. Stop the dedicated server with Ctrl+C. For stdio, completions and further examples see [MCP](../../guides/mcp.md). Compare with [model tool calling](tools.md) and [agent delegation](a2a.md).

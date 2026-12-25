# Rehearse access limits and a depleted budget

Give a shipping team read access, then reproduce a permission failure, rate limiting and an exhausted budget. Allow 12 minutes. Use a disposable server and synthetic traffic only.

[Prepare the practice files](setup.md) once. Run these commands from the repository root.

## Start an isolated team server

Use a **new terminal** and let the server create a fresh `.mockagents-lab/team` directory. If it already exists, stop the old server and use a fresh practice directory. Never point this exercise at shared data. Save this fictional price list as `.mockagents-lab/prices.yaml`.

```yaml
prices:
  - model: parcel
    prompt_per_1k_usd: 1
    completion_per_1k_usd: 2
```

Full body logging enables this estimate and retains request content. Use it only for these synthetic messages and this private directory.

=== "Windows PowerShell"

    ```powershell
    $env:MOCKAGENTS_MULTI_TENANT = "1"
    $env:MOCKAGENTS_DATA_DIR = "$PWD/.mockagents-lab/team"
    $env:MOCKAGENTS_LOG_BODIES = "full"
    $env:MOCKAGENTS_PRICING = "$PWD/.mockagents-lab/prices.yaml"
    ./mockagents start --host 127.0.0.1 --port 8184 --agents-dir .mockagents-lab/agents
    ```

=== "macOS or Linux"

    ```sh
    export MOCKAGENTS_MULTI_TENANT=1
    export MOCKAGENTS_DATA_DIR="$PWD/.mockagents-lab/team"
    export MOCKAGENTS_LOG_BODIES=full
    export MOCKAGENTS_PRICING="$PWD/.mockagents-lab/prices.yaml"
    ./mockagents start --host 127.0.0.1 --port 8184 --agents-dir .mockagents-lab/agents
    ```

## Create a tenant and a viewer

Start the helper in a separate terminal at the repository root. Never print the key or the key-creation response. Keep the blank line after the function definition when entering the block in Python.

```sh
python -i demo/workshop/labs/client.py
```

```python
from pathlib import Path
keyfile = Path(".mockagents-lab/team/bootstrap-admin.key")
admin = {"Authorization": "Bearer " + keyfile.read_text().strip()}
def api(path, body=None, *, auth, method=None):
    return request("/api/v1/" + path, body, headers=auth, method=method, port=8184)

tenant = api("tenants", {"name": "shipping"}, auth=admin).body["id"]
prefix = "tenants/" + tenant
key = api(prefix + "/keys", {"name": "reader", "role": "viewer"}, auth=admin).body["plaintext"]
viewer = {"Authorization": "Bearer " + key}
assert api("agents", auth=viewer).status == 200
assert api("agents/parcel-desk/reload", auth=viewer, method="POST").status == 403
```

The key determines the tenant and role. Use the platform key only for administration. A viewer may read definitions but cannot reload one.

## Distinguish a burst from a depleted budget

Paste the two model calls together. The bucket starts with one request and refills in ten seconds.

```python
quota = prefix + "/quota"
assert api(quota, {"rate_per_sec": 0.1, "rate_burst": 1}, auth=admin, method="PUT").status == 200
payload = {"model": "parcel", "messages": [{"role": "user", "content": "track PK-42"}]}
pair = [request("/v1/chat/completions", payload, port=8184, headers=viewer) for _ in range(2)]
assert [r.status for r in pair] == [200, 429]
print(pair[1].headers.get("Retry-After"))
```

Wait a moment for the log, then inspect the estimate. If it stays zero, confirm the pricing path, exact model name and body logging setting.

```python
cost = api("costs", auth=viewer).body["total_cost_usd"]
print(cost)
assert cost > 0.001
assert api(quota, {"monthly_spend_usd": 0.001}, auth=admin, method="PUT").status == 200
blocked = request("/v1/chat/completions", payload, port=8184, headers=viewer)
assert blocked.status == 402 and blocked.body["error"]["type"] == "spend_quota_exceeded"
```

The second PUT replaces the rate limit with a spend cap below current estimated usage. Back off for a 429. Escalate a 402 to the budget owner. No provider charges occur.

Exit Python, stop the dedicated server, close its terminal and discard only the disposable `.mockagents-lab/team` directory, including its key and logs. Keep all practice data private.

[Roles, audit and OIDC](../../guides/multi-tenancy.md) · [Spend rules](../../guides/costs-and-quotas.md) · [Sharing safely](../../guides/security.md)

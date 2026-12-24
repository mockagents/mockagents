# Run a team server

By default MockAgents is a local tool: one user, no login, management API open to
anyone who can reach the port. To share one server between teams, switch on
**multi-tenant mode**. Each team gets a tenant, keys with roles, limits, and an
audit trail.

This page sets one up locally in about ten minutes, so you can see how the parts
fit. [Multi-tenancy](../guides/multi-tenancy.md) has the details, and
[Deployment](../guides/deployment.md) covers running it for real.

You need the `mockagents` binary, `curl`, [`jq`](https://jqlang.org/), and a
folder with [at least one agent](first-agent.md).

## 1. Start in multi-tenant mode

```bash
mkdir -p data
export MOCKAGENTS_MULTI_TENANT=1
export MOCKAGENTS_DATA_DIR="$PWD/data"
mockagents start
```

On the first start the server creates a `default` tenant and one **platform key**,
which can do everything. The key is written to a file that only you can read. The
log shows the path and never the key:

```text
MockAgents multi-tenant mode enabled.
Bootstrap platform key (prefix mak_25eca229) written to:
  /home/you/project/data/bootstrap-admin.key
Read it once, store it in your password manager, then delete the file.
```

In a second terminal, load it into a variable and check that it works:

```bash
export PLATFORM_KEY=$(cat data/bootstrap-admin.key)
curl -s http://localhost:8080/api/v1/identity \
  -H "Authorization: Bearer $PLATFORM_KEY" | jq '{mode, role}'
```

```json
{ "mode": "multi_tenant", "role": "platform" }
```

Store the key somewhere safe and delete the file. The server keeps only a hash,
so it cannot show you the key again.

## 2. Create a tenant for a team

```bash
TENANT=$(curl -s http://localhost:8080/api/v1/tenants \
  -H "Authorization: Bearer $PLATFORM_KEY" \
  -d '{"name":"payments"}' | jq -r .id)
echo "$TENANT"
```

## 3. Give the team a key

```bash
TEAM_KEY=$(curl -s "http://localhost:8080/api/v1/tenants/$TENANT/keys" \
  -H "Authorization: Bearer $PLATFORM_KEY" \
  -d '{"name":"payments-ci","role":"editor"}' | jq -r .plaintext)
```

The plaintext is returned once, in this response. Hand it over through your
secret manager.

| Role | Can |
|---|---|
| `viewer` | Read agents, logs, costs, and pipelines; run pipelines |
| `editor` | Also create, replace, delete, and reload the team's agents |
| `admin` | Also manage the team's keys, read the audit log, and purge logs |
| `platform` | Also manage all tenants, their keys, and their quotas. It cannot read another tenant's agents or logs. Created only at first start |

## 4. Let the team add its own agent

As the team, save this file and upload it:

```yaml title="payments-bot.yaml"
apiVersion: mockagents/v1
kind: Agent
metadata:
  name: payments-bot
spec:
  protocol: openai-chat-completions
  model: payments-bot
  behavior:
    scenarios:
      - name: default
        response:
          content: "Hello from the payments team."
```

```bash
mockagents add payments-bot.yaml --server http://localhost:8080 --api-key "$TEAM_KEY"
```

The agent belongs to the `payments` tenant. Other tenants cannot see it.

## 5. Call it

Model endpoints do not *require* a key, so existing SDK code keeps working. The
key decides **which agents a request can see**. Use the team key as the SDK's API
key:

```bash
curl -s http://localhost:8080/v1/chat/completions \
  -H "Authorization: Bearer $TEAM_KEY" \
  -d '{"model":"payments-bot","messages":[{"role":"user","content":"hi"}]}' \
  | jq -r '.choices[0].message.content'
```

```text
Hello from the payments team.
```

Without a valid tenant key, a request sees only shared agents: those in the
agents directory with no `metadata.tenant_id`. If there is exactly one of those, it
answers for any model name.

## 6. Set limits

Only the platform key can set a tenant's quota:

```bash
curl -s -X PUT "http://localhost:8080/api/v1/tenants/$TENANT/quota" \
  -H "Authorization: Bearer $PLATFORM_KEY" \
  -d '{"rate_per_sec":20,"rate_burst":40,"monthly_spend_usd":50}'
```

Requests above the rate get `429` with `Retry-After`. Once the estimated spend
for the month reaches the cap, requests get `402`. The PUT replaces the whole
quota, and a field you leave out means *unlimited*.

Only models with a price add to the spend. A made-up name such as `payments-bot` costs
nothing until you [set a price for it](../guides/costs-and-quotas.md#set-your-own-prices).

## 7. See who did what

```bash
curl -s "http://localhost:8080/api/v1/audit?limit=5" \
  -H "Authorization: Bearer $PLATFORM_KEY" | jq -r '.[] | "\(.kind)\t\(.actor.role)\t\(.target)"'
```

You should see `agent.created` by the editor key, and `api_key.created` and
`tenant.created` by the platform key.

## Before you share it

- Put TLS in front of the server. It speaks plain HTTP.
- Bind it on purpose. `--host 0.0.0.0` makes it reachable from other machines.
- Decide what gets logged. Request and response bodies are stored by default. Set
  `MOCKAGENTS_LOG_BODIES=sanitized` or `none` to change that.
- Persist and back up the data directory. It holds the tenants and key hashes.

[Security](../guides/security.md) has the full checklist, and the
[web console](../guides/web-console.md) gives teams a UI for all of this.

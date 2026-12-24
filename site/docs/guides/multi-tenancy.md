# Multi-tenancy

In multi-tenant mode one server is shared by several teams. Each team is a
**tenant** with its own agents, keys, logs, and limits.

New here? [Run a team server](../getting-started/team-server.md) walks through the
setup with real commands. This page explains how it works. The
[control-plane guide](https://github.com/mockagents/mockagents/blob/main/docs/guides/multi-tenant.md)
goes deeper into revocation, audit, and metrics scraping.

## Turn it on

```bash
MOCKAGENTS_MULTI_TENANT=1 mockagents start
```

On first start the server creates the `default` tenant and one platform key, written
to `<data dir>/bootstrap-admin.key`. To choose the key yourself, for example from a
secret store, set it before that first start:

```bash
export MOCKAGENTS_BOOTSTRAP_KEY="mak_$(openssl rand -hex 4)_$(openssl rand -hex 24)"
```

There is exactly one platform key. The API never creates another, so look after it.
[Operations](operations.md#recovering-a-lost-platform-key) explains recovery.

## Two kinds of request

**Management API** (`/api/v1/...`): every call needs a key, except health and
readiness. The role decides what is allowed.

**Model endpoints** (`/v1/chat/completions` and the rest): a key is optional. It
decides which agents are visible:

| Request | Sees |
|---|---|
| With a valid tenant key | That tenant's agents and shared agents |
| With no key, or an unknown one | Shared agents only |

If a tenant agent and a shared agent have the same model, the tenant's own agent
answers.

The server reads the key from `Authorization: Bearer ...`, `x-api-key`, `api-key`, or
`x-goog-api-key`, in that order, and uses the first one it finds. An unknown key is not
an error: the request is treated as anonymous. So check what your SDK sends:

| SDK | How to pass the tenant key |
|---|---|
| OpenAI, Azure OpenAI, Anthropic | As the API key |
| Google GenAI | As the API key. Also set the [API version](providers/gemini.md#connect) to `v1beta` |
| Ollama | `Client(host=..., headers={"Authorization": "Bearer ..."})` |
| boto3 for Bedrock | Not possible with AWS credentials: a signed request is anonymous |

A key in the URL (`?key=...`), which Google's REST API accepts, is ignored on purpose:
URLs end up in proxy and access logs. Send the `x-goog-api-key` header instead.

!!! warning
    Because model endpoints accept anonymous calls, put anything confidential in
    tenant agents, not in shared ones, and do not expose the server to the internet.

## Roles

Each role includes the ones before it.

| Role | Adds |
|---|---|
| `viewer` | Read agents, pipelines, logs, costs, and quota; run pipelines; rotate or burn its own key |
| `editor` | Create, replace, delete, and reload agents; validate config; list keys |
| `admin` | Create, rotate, change, and delete the tenant's keys; read the audit log; clear logs |
| `platform` | Manage tenants and quotas, save pipelines, read `/metrics` |

Give CI jobs and applications `viewer` keys. They need no more to call models.

## Who owns an agent

- A file in the agents directory is **shared** unless it sets `metadata.tenant_id`.
- An agent added through the API or console belongs to the caller's tenant. Its file
  name starts with the tenant id.
- The platform key belongs to the `default` tenant. It can manage every tenant, but it
  adds agents to `default`, and it cannot read another tenant's agents, logs, or costs.
- In this mode the API cannot create or change shared agents. Edit the files instead.

```yaml
metadata:
  name: payments-bot
  tenant_id: ten_5d108d0bf5c9f038
```

## Keys

`$ADMIN_KEY` is a key with the `admin` role, `$TENANT` is its tenant's id, and `$KEY_ID`
is an id from the list:

```bash
API=http://localhost:8080/api/v1
AUTH="Authorization: Bearer $ADMIN_KEY"

curl -s "$API/tenants/$TENANT/keys" -H "$AUTH"                        # list
curl -s "$API/tenants/$TENANT/keys" -H "$AUTH" \
  -d '{"name":"ci","role":"viewer"}'                                  # create
curl -s -X PATCH "$API/keys/$KEY_ID" -H "$AUTH" -d '{"role":"editor"}'   # change role
curl -s -X POST "$API/keys/$KEY_ID/rotate" -H "$AUTH"                 # new secret, same id
curl -s -X DELETE "$API/keys/$KEY_ID" -H "$AUTH"                      # revoke
```

With the platform key, add `?tenant=$TENANT` to the last three. Without it, a key of
another tenant is `404`.

Anyone can handle their own key: `POST /keys/me/rotate` returns a new secret, and
`POST /keys/me/burn` disables the key without showing one. Use *burn* when a key has
leaked and you want it dead now.

Secrets are stored as bcrypt hashes. A key is shown only when it is created or
rotated.

## Limits

Set a request rate and a monthly spend cap for each tenant. See
[Costs and quotas](costs-and-quotas.md).

## Single sign-on

With an OpenID Connect provider, people sign in to the console with their work account
instead of a key.

1. Register an application with your provider. The redirect URL is
   `https://<your host>/auth/callback`.
2. Create the tenants, and note their ids.
3. Start the server with these settings:

    ```bash
    export MOCKAGENTS_MULTI_TENANT=1
    export MOCKAGENTS_OIDC_ISSUER=https://login.example.com
    export MOCKAGENTS_OIDC_CLIENT_ID=mockagents
    export MOCKAGENTS_OIDC_CLIENT_SECRET=...        # from your secret store
    export MOCKAGENTS_OIDC_REDIRECT_URL=https://mock.example.com/auth/callback
    export MOCKAGENTS_OIDC_DOMAIN_MAP=example.com=ten_5d108d0bf5c9f038
    ```

4. Check the log for `SSO/OIDC login enabled`. If one of the first four OIDC settings
   is missing, SSO stays off and the log does not say so.
5. Set `MOCKAGENTS_SSO_ENABLED=1` for the console. Put a reverse proxy in front that
   serves both under **one address**: `/auth/` goes to the MockAgents server, the pages
   go to the console. The sign-in button and the session cookie depend on it.

`MOCKAGENTS_OIDC_DOMAIN_MAP` maps an email domain to a tenant **id**. A person's account
is created at first sign-in with the role in `MOCKAGENTS_OIDC_DEFAULT_ROLE`, which is
`viewer` unless you change it. Changing the setting later does not change existing
people. [Configuration](../reference/configuration.md#sso-oidc)
has every setting.

## Where the data lives

Tenants, keys, quotas, and spend are in SQLite in the data directory. For several
replicas that share them, set `MOCKAGENTS_TENANCY_DSN` to a Postgres URL. Logs, sessions,
and agents stay with each replica; see
[Operations](operations.md#running-more-than-one-replica).

## Limits of the isolation

Tenants separate teams that trust the same operator. They are not a boundary against
hostile users:

- All tenants share one process, its memory, and its data directory.
- The request-rate limit is counted per process.
- Deleting a tenant revokes its keys but leaves its agent files and log rows behind.
- No key can read log rows from *anonymous* traffic. Use the database file for those.

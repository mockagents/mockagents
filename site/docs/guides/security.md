# Security

MockAgents is a development tool. Its defaults suit a laptop, not a public address. This
page lists what is open by default and what to change before you share a server.

To report a vulnerability, follow the
[security policy](https://github.com/mockagents/mockagents/blob/main/SECURITY.md). Please do
not open a public issue.

## What a default server allows

| Default | Consequence |
|---|---|
| Listens on `127.0.0.1` | Only your machine can connect |
| No login | Anyone who can connect can read logs, and change or delete agents and **their files** |
| Any API key is accepted by model endpoints | Fine for tests. It is not access control |
| Bodies are logged in full | Prompts and answers are on disk in `.mockagents.db` |
| Browser pages from any origin may call it | A web page you visit could reach your local server |

## Checklist for a shared server

- [ ] Switch on [multi-tenant mode](multi-tenancy.md), so that the management API needs a
      key.
- [ ] Keep the server on a private network. Model endpoints still accept anonymous calls
      and answer them from shared agents.
- [ ] Put TLS in front of it.
- [ ] Set `--cors-origins` to the origins you use.
- [ ] Set `MOCKAGENTS_LOG_BODIES` to `sanitized` or `none`, and `MOCKAGENTS_LOG_MAX_ROWS`.
- [ ] Take the bootstrap key from a secret store, or delete `bootstrap-admin.key` after
      you have saved it.
- [ ] Give applications and CI `viewer` keys.
- [ ] Mount the agents directory read-only if nobody should change agents remotely.
- [ ] Restrict access to the data directory, and back it up.

Leave these off unless you need them:

| Option | Why |
|---|---|
| `--engine-endpoint` | Adds an endpoint without authentication or quota |
| `mockagents mcp --manage` | Its tools can change agents, and have no authentication. It refuses non-local addresses unless you add `--allow-remote-manage` |
| `--host 0.0.0.0`, `--bind 0.0.0.0` | Opens the server to the network. `mcp` and `a2a` never ask for a key |

## Real provider keys

You need one in two cases only: [recording](record-replay.md) and
[live drift checks](provider-drift.md).

- `mockagents start` never contacts a provider. Use a dummy key such as `mock`.
- When you record, **redaction is off by default**. Add `--redact` and read the cassette
  before you commit it.
- Keep real keys out of CI jobs that use mocks. A request that slips past the mock then
  fails instead of costing money.

## Data at rest

| File | Holds |
|---|---|
| `.mockagents.db` | Requests, with bodies unless you turn them off |
| `.mockagents-audit.db` | Who changed what, with IP addresses |
| `.mockagents-tenancy.db` | Tenants, bcrypt hashes of keys, quotas |
| `bootstrap-admin.key` | The platform key **in clear text**, if the server generated it |

They are not encrypted. Add `.mockagents*` and `bootstrap-admin.key` to `.gitignore`.

Deleting a tenant removes its keys but not its agent files or log rows. Remove those
yourself if you must erase a team's data.

## Verify what you download

Release archives come with SHA-256 checksums, and the SDK launchers check them before they
run a downloaded binary. [Installation](../getting-started/installation.md) shows how to
check one by hand.

## Agent files from outside

Review an agent file before you load it, as you would a script. Templates cannot read
files or use the network, but a file can carry very large responses or somebody else's
data, and a cassette is a recording of real traffic.

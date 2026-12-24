# Security

MockAgents is a development tool. Its defaults suit a laptop, not a public address. This
page lists what is open by default and what to change before you share a server.

To report a vulnerability, follow the
[security policy](https://github.com/mockagents/mockagents/blob/main/SECURITY.md). Please do
not open a public issue.

## What a default server allows

| Default | Consequence |
|---|---|
| Listens on `127.0.0.1` | Only your machine can connect. **The Docker image listens on all addresses**, so publish its port as `127.0.0.1:8080:8080` |
| No login | Anyone who can connect can read logs, and change or delete agents and **their files** |
| Any API key is accepted by model endpoints | Fine for tests. It is not access control |
| Bodies are logged in full | Prompts and answers are on disk in `.mockagents.db` |
| The [web console](web-console.md) listens on all addresses | It has the same rights as anyone who can connect to the server. Start it with `--hostname 127.0.0.1` |
| Browser pages from any origin may call it | A web page you visit can read your logs and change your agents while the server runs |

## Checklist for a shared server

- [ ] Switch on [multi-tenant mode](multi-tenancy.md), so that the management API needs a
      key.
- [ ] Keep the server on a private network. Model endpoints still accept anonymous calls
      and answer them from shared agents. Anonymous callers can also store files and vectors,
      and they all see each other's.
- [ ] Put TLS in front of it, and set `MOCKAGENTS_TRUSTED_PROXIES` as shown in
      [Deployment](deployment.md#a-single-host). Otherwise one client with a wrong key can lock
      everybody out, and the audit log shows the proxy's address.
- [ ] Set `--cors-origins` to the origins you use. It decides which web pages may *read*
      answers. It is not access control and does not replace multi-tenant mode.
- [ ] Set `MOCKAGENTS_LOG_BODIES=none` if prompts are confidential. `sanitized` masks only
      text that looks like `sk-...`, `key-...`, or `Bearer ...`. Names, email addresses, and
      other kinds of keys stay readable, MockAgents' own `mak_...` keys included.
- [ ] Set `MOCKAGENTS_LOG_MAX_ROWS`, so that old requests are deleted.
- [ ] Take the bootstrap key from a secret store, or delete `bootstrap-admin.key` after
      you have saved it.
- [ ] Give applications and CI `viewer` keys.
- [ ] Mount the agents directory read-only if nobody should change the files remotely. A
      caller who may delete agents can still take one out of service until the next restart.
- [ ] Restrict access to the data directory, for example with `chmod 700`, and back it up. The
      databases in it are readable by every user of the machine.

Leave these off unless you need them:

| Option | Why |
|---|---|
| `--engine-endpoint` | Adds an endpoint without authentication or quota |
| `mockagents mcp --manage` | Its tools can change agents, and have no authentication. It refuses non-local addresses unless you add `--allow-remote-manage` |
| `--host 0.0.0.0`, `--bind 0.0.0.0` | Opens the server to the network. `mcp`, `a2a`, `record`, and `replay` never ask for a key |
| `--api-key` on `record` and `replay` | Anyone who can reach the port can spend your real key |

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
| `.mockagents-tenancy.db` | Tenants, bcrypt hashes of keys, quotas, and with SSO the email addresses of the people who signed in |
| `bootstrap-admin.key` | The platform key **in clear text**, if the server generated it |

They are not encrypted. Add `.mockagents*.db*` and `bootstrap-admin.key` to `.gitignore`.

Deleting a tenant removes its keys but not its agent files or log rows. Remove those
yourself if you must erase a team's data.

## Verify what you download

Release archives come with SHA-256 checksums, and the SDK launchers check them before they
run a downloaded binary. [Installation](../getting-started/installation.md) shows how to
check one by hand. Releases are not signed, so this finds a damaged or swapped file, not a
compromised release.

## Agent files from outside

Review an agent file before you load it, as you would a script. Templates cannot read
files or use the network, but a file can carry very large responses or somebody else's
data, and a cassette is a recording of real traffic.

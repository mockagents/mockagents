# Prove tenant routing, least privilege and revocation

**Goal:** verify two teams using the same model selector without leaking
the other's definitions, logs or audit events. The [team lab](../labs/teams.md)
covers rate and spend limits in one tenant. This project rehearses multi-team
scope and key revocation, using a disposable database.

**Time:** 25 minutes. **Track:** v0.5.0 and main. [Setup](index.md#setup-once).

## Run it

```sh
python demo/workshop/feature-guides/run.py tenants --bin ./mockagents --track main
```

Expected:

```text
Tenants: anonymous private selector HTTP 200; cross-agent/log 404; viewer 403; scoped audit; revoked key 401
tenants: PASS
1/1 passed
```

An anonymous selector for an unknown private model may instead return 404 if
multiple/no shared agents are visible. With one visible shared agent the
server can fall back to that shared definition. Do not mistake a 200 for
tenant authentication.

## Set the trust boundary

The runner uses a new temporary data directory, `MOCKAGENTS_MULTI_TENANT=1`,
`MOCKAGENTS_LOG_BODIES=none` and loopback. It reads the bootstrap key from
the server-created file, creates support and finance tenants, and generates
editor and viewer credentials for each. It uses them only in memory: no key
or key-creation response is printed. Tenant identity derives from the bearer
credential, not an asserted tenant ID provided by a client.

```text
platform key → create tenant + keys
support editor → private-a (model tenant-advice, SUPPORT ONLY)
finance editor → private-b (model tenant-advice, FINANCE ONLY)
support viewer → own response and log metadata only
finance viewer → own response and log metadata only
anonymous → shared lab-advice (HOLD), no private definitions
```

Open `tenants()` in the runner. Each editor uses POST `/api/v1/agents`;
the server attributes ownership using the authenticated tenant. Both viewers
select `tenant-advice` on the Chat endpoint.

| Probe | Assertion |
| --- | --- |
| Each viewer GET identity | Actual tenant ID and viewer role |
| Same model selector with two valid keys | SUPPORT ONLY vs FINANCE ONLY |
| Other tenant's agent detail | 404 |
| Each agent list and unfiltered log list | Own private definitions and log rows, no foreign private data |
| Own log detail with body logging off | Request/response bodies absent |
| Valid support key + claimed finance tenant header | Support response; claimed ID ignored |
| Viewer attempts agent create | 403 |
| Anonymous management listing | 401 |
| Anonymous private model request | 404 or only shared HOLD |
| Each own metadata log list; other tenant's log detail | Own tenant/agent only; 404 for cross-read |
| Support admin reads agent.created audit | Support event only, finance absent |
| Viewer reads audit | 403 |
| Support viewer burns own key | 204; identity now 401; revoked key cannot retrieve private provider response; finance viewer remains functional |

Log persistence is asynchronous; the check polls a bounded time before
declaring a failure. Audit and interaction logs serve different purposes.
Body logging is disabled in this lesson: it is not a spend-accounting check.

## Failure exercise

In a disposable copy of the runner, swap the viewer keys in the routing
checks. The test must fail the identity or expected content assertion.
Restore the key. Change one editor key to its viewer key before agent creation;
expect 403 and a failed baseline, then restore and rerun.
No shared server, real credentials or external identity provider is needed.

## Acceptance and troubleshooting

A model endpoint can return shared content for a missing or invalid tenant
key, even though management returns 401. Verify both identity and data scope.
If a log is absent, wait for the asynchronous worker; do not weaken scope
checks by using the platform credential to read every tenant's logs. The
platform role can inspect cross-tenant audit events, but not other tenants'
agent/log details. Budgets, OIDC, PostgreSQL tenancy and replica behavior are
not tested here. These tenants trust one operator and share a process; this
is not an isolation boundary against hostile users. Never expose this server
publicly, and use separate processes for stronger isolation.

See [Multi-tenancy](../../guides/multi-tenancy.md), [security](../../guides/security.md),
[quota and cost](../../guides/costs-and-quotas.md) and [operations](../../guides/operations.md).

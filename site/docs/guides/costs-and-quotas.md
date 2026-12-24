# Costs and quotas

MockAgents estimates what your traffic would have cost with a real provider. In
multi-tenant mode it can also limit how much each tenant uses.

Nobody is charged for anything here. The point is to spot an expensive loop in a test
run, and to rehearse what happens when a budget runs out.

## See the estimate

```bash
curl -s http://localhost:8080/api/v1/costs | jq '{total_cost_usd, by_model}'
```

| Parameter | Meaning |
|---|---|
| `agent` | Only this agent |
| `since`, `until` | RFC 3339 times, for example `2026-01-31T00:00:00Z` |
| `limit` | How many of the newest log rows to add up. Default 1000 |

The **Costs** page of the [console](web-console.md) shows the same numbers. When more
rows exist than `limit`, the total covers only the newest ones.

### How it is calculated

Cost = estimated tokens × price of the model. Tokens are words × 1.3, not a real
tokenizer, so expect the right order of magnitude and no more.

Two kinds of request count as zero:

- **streamed responses**, which appear under `(unknown)`;
- requests whose bodies were not logged (`MOCKAGENTS_LOG_BODIES=none`).

### Set your own prices

Common OpenAI, Anthropic, and Gemini models have built-in prices. Anything else costs
`$0`, including a made-up `spec.model`. Add prices in a file:

```yaml title="pricing.yaml"
prices:
  - model: support-bot
    prompt_per_1k_usd: 0.003
    completion_per_1k_usd: 0.015
fallback:
  model: "(unknown)"
  prompt_per_1k_usd: 0
  completion_per_1k_usd: 0
```

```bash
MOCKAGENTS_PRICING=pricing.yaml mockagents start
```

If the file cannot be read, the server logs a warning and uses the built-in prices.

## Limit a tenant

Quotas need [multi-tenant mode](multi-tenancy.md) and apply to requests with a tenant
key.

```bash
curl -s -X PUT "http://localhost:8080/api/v1/tenants/$TENANT/quota" \
  -H "Authorization: Bearer $PLATFORM_KEY" \
  -d '{"rate_per_sec": 5, "rate_burst": 10, "monthly_spend_usd": 25}'
```

| Field | Meaning | When exceeded |
|---|---|---|
| `rate_per_sec` | Requests per second | `429 rate_limit_exceeded` with `Retry-After` |
| `rate_burst` | Requests allowed at once. Defaults to the rate, at least 1 | |
| `monthly_spend_usd` | Estimated spend per calendar month (UTC) | `402 spend_quota_exceeded` |

`0` or a missing field means *no limit*. The PUT replaces the whole quota, so always send
all three.

A tenant sees its own limits and usage with any key:

```bash
curl -s http://localhost:8080/api/v1/quota -H "Authorization: Bearer $TEAM_KEY"
```

To give every tenant a default, set `MOCKAGENTS_DEFAULT_RATE_PER_SEC`,
`MOCKAGENTS_DEFAULT_RATE_BURST`, and `MOCKAGENTS_DEFAULT_MONTHLY_SPEND_USD` before you
start the server.

### Good to know

- The cap is checked before a request and spend is added after it, so concurrent
  requests can go slightly over.
- Streamed responses do not add to the spend and so never reach the cap.
- Each request in a batch counts separately.
- Token counting, files, and the management API are not limited.

## Rehearse a budget failure

To see how your app reacts to `429` without tenants, use `chaos.rate_limit` in the
agent. It is simpler and works on a default server. See [Chaos](chaos.md).

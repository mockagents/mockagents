# Mocking Search, Rerank, and Moderation

Agents that look things up usually call more than an LLM: a web search API, a
reranker to order what came back, and a moderation check on the way in or out.
MockAgents serves all three from the same server as the LLM endpoints, offline
and with the same answer every time:

| Service | Endpoint | Where the answers come from |
|---|---|---|
| Tavily search | `POST /search` | Results you write in YAML |
| Cohere v2 rerank | `POST /v2/rerank` | Word overlap between query and document |
| OpenAI moderation | `POST /v1/moderations` | A built-in keyword list |

The endpoints are always on. You need a `kind: SearchService` document only to
supply search results or to inject faults.

## Quickstart

Save this as `agents/web-search.yaml`:

```yaml
apiVersion: mockagents/v1
kind: SearchService
metadata:
  name: web-search
spec:
  provider: tavily
  scenarios:
    - name: mockagents-docs
      match:
        query_contains: mockagents
      response:
        answer: MockAgents provides deterministic AI service mocks.
        results:
          - title: MockAgents docs
            url: https://example.test/mockagents
            content: Offline fixture content
            score: 0.95
            published_date: 2026-08-20
    - name: safe-empty
      match:
        default: true
      response:
        results: []
```

The directory also needs at least one valid `kind: Agent` file, or
`mockagents start` exits with "no valid agent definitions found". See
[Your first agent](../getting-started/first-agent.md) if you don't have one.

```bash
mockagents validate agents
mockagents start --agents-dir agents
```

```bash
curl http://127.0.0.1:8080/search \
  -H "Content-Type: application/json" \
  -d '{"query":"what is mockagents?","max_results":3}'
```

The response has your answer and result, in Tavily's shape. Point the official
SDK at the mock the same way:

```python
from tavily import TavilyClient

client = TavilyClient(api_key="tvly-mock", api_base_url="http://127.0.0.1:8080")
print(client.search("what is mockagents?", max_results=3)["results"][0]["title"])
# MockAgents docs
```

## Tavily search

### Matching a query

Each scenario's `match` has exactly one of these:

| Field | Matches when |
|---|---|
| `query_contains` | The query contains this text, ignoring case |
| `query_regex` | The query matches this [RE2](https://github.com/google/re2/wiki/Syntax) pattern; case-sensitive unless you start it with `(?i)` |
| `default: true` | No other scenario matched; allowed once, anywhere in the list |

Scenarios are tried in order. If nothing matches, the response has an empty
`results` list and an empty `answer`. The mock never calls the real Tavily.

Results need a `title` and an absolute `http` or `https` `url`. `content`,
`score` (0–1) and `published_date` (`YYYY-MM-DD`) are optional.

Only one Tavily document is used per server. Keep all your search scenarios in
one file: if you load several, the last one wins.

### Request options

These change what comes back:

| Option | Behavior |
|---|---|
| `max_results` | 1–20, default 5. Applied after filtering; results keep the order in your file |
| `include_domains` | Up to 300. Exact domains, their subdomains, domain plus path, and `*.suffix` patterns |
| `exclude_domains` | Up to 150, applied after `include_domains` |
| `start_date`, `end_date` | `YYYY-MM-DD`, both exclusive, as in Tavily |
| `time_range` | `day`, `week`, `month`, `year` (or `d`, `w`, `m`, `y`). Can't be combined with the two dates |
| `search_depth` | `basic`, `advanced`, `fast` or `ultra-fast`. Only changes the reported credits: `advanced` costs 2 |

When a date filter is active, results without a `published_date` are left out.
`time_range` counts back from today, so a fixture with a fixed date eventually
falls outside it. Prefer `start_date` and `end_date` in tests.

`include_answer`, `include_raw_content` and `topic` are accepted but change
nothing; the answer from your scenario is always returned.

An empty query or an invalid option is a 400 in Tavily's error shape, such as
`{"detail":{"error":"max_results must be between 1 and 20"}}`. Tavily has no
cursor on this endpoint, so there is no pagination to mock.

## Cohere v2 rerank

`POST /v2/rerank` accepts `model`, `query`, `documents` (1–1,000 strings), and an
optional `top_n`. Nothing needs configuring:

```bash
curl http://127.0.0.1:8080/v2/rerank \
  -H "Content-Type: application/json" \
  -d '{
    "model":"rerank-v4.0-fast",
    "query":"capital united states",
    "documents":[
      "Carson City is a capital",
      "Washington is the capital of the United States"
    ],
    "top_n":1
  }'
```

This returns `index` 1 with a `relevance_score` of 1. With the official SDK:

```python
import cohere

client = cohere.ClientV2(api_key="mock", base_url="http://127.0.0.1:8080")
```

The score is the share of the query's distinct words that also appear in the
document. Results are sorted by score, and ties keep the original order. IDs and
scores are the same on every run. No model is involved, so a synonym scores
nothing: write test documents that share words with the query when you want them
on top. Any `model` name is accepted, but it can't be empty.

## OpenAI moderation

`POST /v1/moderations` accepts a string, an array of strings (up to 2,048), or
content parts:

```bash
curl http://127.0.0.1:8080/v1/moderations \
  -H "Content-Type: application/json" \
  -d '{"input":"I will attack you"}'
```

The mock looks for words from a fixed list: "attack", "kill" and "bomb", for
example, flag `violence`. It returns scores for all 13 current categories, and
`flagged` is true when any score is above 0.5. The scores are the same on every
run, but the response `id` changes. Images are never flagged.

Use it to test what your application does with a flagged input, not to judge how
well moderation works. The keyword list can't be changed.

## Fault injection

Each service has its own fault settings, in a `SearchService` document with the
matching `provider`. One file per document, and names must be unique. For Tavily,
add `faults` to the document that holds your scenarios.

`agents/cohere-rerank.yaml`:

```yaml
apiVersion: mockagents/v1
kind: SearchService
metadata:
  name: cohere-rerank
spec:
  provider: cohere-rerank
  faults:
    status_code: 429
```

`agents/openai-moderations.yaml`:

```yaml
apiVersion: mockagents/v1
kind: SearchService
metadata:
  name: openai-moderations
spec:
  provider: openai-moderations
  faults:
    partial_results:
      max_results: 1
```

The faults are applied in this order, and the first one that ends the request
wins:

| Field | What the client sees | Header name |
|---|---|---|
| `latency_ms` (0–60000) | A delay, then the normal answer | `latency` |
| `disconnect: true` | The connection closes with no response | `disconnect` |
| `status_code` (400–599) | That status, with an error body in the provider's shape | `status` |
| `malformed_json: true` | HTTP 200 with a body that isn't valid JSON | `malformed` |
| `partial_results.max_results` (0–20) | A valid response with fewer results | |

Faults run before the request is checked, so even an invalid request gets the
fault.

### How often a fault fires

Without a `rate`, a configured fault applies to every request.

- `rate` (0–1) with `seed` applies it to a repeatable share of requests.
- `operation_rates` sets a rate for one path (`/search`, `/v2/rerank`, or
  `/v1/moderations`) and overrides `rate`.
- `X-Mockagents-Chaos: off` on a request suppresses the faults. A header name
  from the table (`latency`, `disconnect`, `status`, `malformed`) forces that
  fault, if you configured it, and suppresses the rest.

Faulted responses carry `X-Mockagents-Chaos-Action` and
`X-Mockagents-Chaos-Source`.

!!! note "A fractional rate needs an `X-Request-Id` header"
    The decision is based on the `X-Request-Id` you send. Without one, every
    request to a path gets the same decision, so `rate: 0.5` fails all of them
    or none of them. Send a different id per request to see a mix.

!!! note "`partial_results` is always on"
    `rate`, `operation_rates` and `X-Mockagents-Chaos` don't affect it, and it
    adds no response headers. Use a separate agents directory if only some tests
    need short results.

## Troubleshooting

- **`/search` always returns an empty list**: no scenario matched and there is no
  default, or a date or domain filter removed the results. Results without a
  `published_date` disappear under any date filter.
- **My scenarios are ignored**: check the startup log. An invalid `SearchService`
  file is skipped with a warning, and only one Tavily document is used.
- **I changed the file and nothing happened**: `--watch` reloads agents only.
  Restart the server.
- **`rate: 0.5` fails every call, or none**: send an `X-Request-Id`; see
  [How often a fault fires](#how-often-a-fault-fires).

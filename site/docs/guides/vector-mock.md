# Mocking Vector Databases

MockAgents serves in-memory **Qdrant**, **Pinecone**, and **Chroma v2** style
vector APIs on the same server as the LLM endpoints. You declare a few points in
YAML, send your real retrieval code at the mock, and get the same ranked results
on every run, with no vector service to start and no network calls.

Use it to test the retrieval half of a RAG application: how your code builds
queries and filters, reads the results, and copes with empty or short pages. It
is a test double, not a small vector database. It covers a subset of each API
(listed below), and it does not create embeddings for you.

If you are replacing an existing in-process fake, start with
[Migrating from separate vector-service doubles](migrate-vector-doubles.md).

## Quickstart

Save this as `agents/support-docs.yaml`:

```yaml
apiVersion: mockagents/v1
kind: VectorCollection
metadata:
  name: support-docs
spec:
  dimension: 3
  metric: cosine
  points:
    - id: refund-policy
      vector: [1, 0, 0]
      metadata:
        team: support
    - id: billing-guide
      vector: [0, 1, 0]
      metadata:
        team: finance
```

The directory also needs at least one valid `kind: Agent` file, or
`mockagents start` exits with "no valid agent definitions found". Any agent
will do; [Your first agent](../getting-started/first-agent.md) shows a minimal one.

```bash
mockagents validate agents
mockagents start --agents-dir agents
```

Query the collection through the Qdrant-style route:

```bash
curl -X POST http://127.0.0.1:8080/collections/support-docs/points/search \
  -H "Content-Type: application/json" \
  -d '{
    "vector":[1,0,0],
    "limit":5,
    "score_threshold":0.5,
    "filter":{"must":[{"key":"team","match":{"value":"support"}}]}
  }'
```

```json
{"result":[{"id":"refund-policy","payload":{"team":"support"},"score":1,"version":0}],"status":"ok","time":0}
```

The same fixture answers the other two profiles, so pick the one your
application already speaks:

| Your code uses | Base URL for the mock |
|---|---|
| Qdrant | `http://127.0.0.1:8080` |
| Pinecone | `http://127.0.0.1:8080/pinecone/{index}` |
| Chroma v2 | `http://127.0.0.1:8080/api/v2/tenants/default_tenant/databases/default_database` |

## Declare fixtures

Put `VectorCollection` documents anywhere under `--agents-dir`, one per file.

| Field | Description |
|---|---|
| `metadata.name` | Collection name (Qdrant and Chroma) and index name (Pinecone) |
| `metadata.tenant_id` | Load the collection only for that tenant, in multi-tenant mode |
| `spec.dimension` | Vector length, 1–65,536 |
| `spec.metric` | `cosine`, `dot`, or `euclidean` |
| `spec.points[]` | `id` (string or non-negative integer), `vector`, optional `metadata` |
| `spec.faults` | See [Return a partial page](#return-a-partial-page) |

`mockagents validate` catches duplicate ids, unknown metrics, non-finite values,
and vectors of the wrong length. `mockagents start` skips an invalid collection
with a warning and serves the rest.

!!! warning "Write numeric metadata with a decimal point"
    A whole number in YAML, such as `priority: 3`, never matches a filter for
    `3` sent over HTTP. Write `priority: 3.0` instead. Strings, booleans and
    fractional numbers match as you'd expect, and so do numbers you upsert over
    HTTP.

Collections are read at startup. `--watch` reloads agents only, so restart the
server after you change a collection file.

## Create collections at runtime

Use the provider's own write calls when changing data is part of what you test.
For Qdrant:

```bash
curl -X PUT http://127.0.0.1:8080/collections/docs \
  -H "Content-Type: application/json" \
  -d '{"vectors":{"size":3,"distance":"Cosine"}}'

curl -X PUT 'http://127.0.0.1:8080/collections/docs/points?wait=true' \
  -H "Content-Type: application/json" \
  -d '{"points":[
    {"id":"refund","vector":[1,0,0],"payload":{"team":"support"}},
    {"id":"billing","vector":[0,1,0],"payload":{"team":"finance"}}
  ]}'
```

An upsert batch is atomic: one vector of the wrong length rejects the whole
batch. All data lives in memory and is gone after a restart. In multi-tenant
mode each tenant sees only its own collections.

## How results are ranked

Ranking uses the exact distance to every point. The closest match comes first,
and equal scores are ordered by point id, with integer ids before string ids.
The number you get back follows each provider's convention:

| `metric` | Qdrant `score` | Pinecone `score` | Chroma `distances` |
|---|---|---|---|
| `cosine` | Cosine similarity | Cosine similarity | `1 - similarity` |
| `dot` | Dot product | Dot product | `1 - dot product` |
| `euclidean` | The distance; **lower** is closer | `1 / (1 + distance)`; higher is closer | The squared distance |

Qdrant's `score_threshold` follows the same rule: it is a minimum score for
Cosine and Dot, and a **maximum distance** for Euclid, where a negative value is
rejected.

Filters test equality and compare types, so `"3"` and `3` are different values.
Conditions are combined with AND; two that contradict each other return an empty
result.

## Qdrant routes

| Route | Purpose |
|---|---|
| `PUT /collections/{collection}` | Create a collection (`Cosine`, `Dot`, or `Euclid`) |
| `GET /collections/{collection}` | Inspect dimensions, metric, and point count |
| `DELETE /collections/{collection}` | Delete a collection |
| `PUT /collections/{collection}/points` | Atomic upsert |
| `POST /collections/{collection}/points` | Fetch points by id, with the body `{"points": ["refund"]}` |
| `POST /collections/{collection}/points/delete` | Delete points by id, with the body `{"points": ["refund"]}` |
| `POST /collections/{collection}/points/search` | Vector search with equality filters |

`limit` is required on a search. A filter needs a `must` list of
`{"key": ..., "match": {"value": ...}}` conditions.

**Not supported:** `/points/query`, `/points/scroll`, listing or checking for
collections, named and sparse vectors, and deleting by filter.

!!! warning "Current `qdrant-client` versions can't search the mock"
    `query_points` calls `/points/query`, which returns 404. The older
    `client.search` works; it was tested with qdrant-client 1.12 and has since
    been removed from the library. `retrieve` always comes back empty, because
    the client sends `ids` where the mock reads `points`, and `get_collection`
    fails to parse the shorter response. Creating, upserting, and deleting work.
    With a current client, call `/points/search` over plain HTTP in tests.

## Pinecone routes

Pinecone normally identifies an index through its own hostname. MockAgents
serves every index on one port, so `/pinecone/{index}` stands in for that host:

```python
from pinecone import Pinecone

index = Pinecone(api_key="mock").Index(host="http://127.0.0.1:8080/pinecone/support-docs")
index.query(vector=[1, 0, 0], top_k=2, include_metadata=True)
```

| Route | Purpose |
|---|---|
| `POST /pinecone/{index}/vectors/upsert` | Upsert string-id vectors into a namespace |
| `POST /pinecone/{index}/query` | Query with `topK`, equality filters, values, and metadata options |
| `GET /pinecone/{index}/vectors/fetch` | Fetch repeated `ids` query parameters |
| `POST /pinecone/{index}/vectors/delete` | Delete ids, or a whole namespace with `deleteAll` |
| `POST /pinecone/{index}/describe_index_stats` | Dimensions, metric, totals, and namespace counts |

- The empty namespace is the declarative collection itself. Other namespaces are
  created by their first upsert, with the index's dimension and metric. Querying
  one that doesn't exist yet is a 404.
- Filters accept a plain value or `$eq`. Other operators, including `$in`,
  `$and` and `$or`, are a 400.
- Metadata and values are returned only when you ask for them, as in the real
  API.
- There is no control plane. Create the index with a `VectorCollection` file, or
  through the Qdrant or Chroma create route.

**Not supported:** querying by `id`, sparse vectors, `update`, and listing ids.

The official Python SDK (11.1) was tested against these routes with `query`,
`upsert`, `fetch`, `delete` and `describe_index_stats`.

## Chroma v2 routes

Chroma's paths carry a tenant and a database:

`/api/v2/tenants/{tenant}/databases/{database}/collections`

The `default_tenant` / `default_database` pair shares its collections with the
Qdrant and Pinecone profiles. Any other pair is separate from them.

| Route, below `/collections` | Purpose |
|---|---|
| `GET` and `POST` on `/collections` itself | List, or create (optionally `get_or_create`) |
| `GET` / `DELETE` `/{collection}` | Inspect or delete |
| `POST /{collection}/add` | Add records; an id that already exists is a 400 |
| `POST /{collection}/upsert` | Add or replace records |
| `POST /{collection}/query` | Search; `n_results` defaults to 10 |
| `POST /{collection}/get` | Read records by id or `where` |
| `POST /{collection}/delete` | Delete by `ids` (required) |
| `GET /{collection}/count` | Count records |

`GET /api/v2/heartbeat` and `GET .../databases/{database}/collections_count`
also work.

- The collection id is the same as its name.
- The space defaults to `l2`. Set it with
  `"configuration": {"hnsw": {"space": "cosine"}}`; `ip` is the third choice.
- A new collection learns its dimension from the first valid batch. A bad first
  batch doesn't fix the dimension.
- `where` supports equality only. `where_document` is ignored.
- You must send embeddings. The mock can't compute them from `documents` or
  `query_texts`.
- `query` returns documents, metadatas and distances, plus embeddings and URIs
  if you add them to `include`. `get` always returns every column.

!!! warning "The official `chromadb` client can't connect"
    `HttpClient` first calls identity and tenant routes that the mock doesn't
    serve, and stops with a 404 (tested with chromadb-client 1.5.9). Use this
    profile from code that talks to Chroma's HTTP API itself.

## Return a partial page

To see how your application handles a page that is shorter than it should be,
truncate the results on purpose:

```yaml
spec:
  faults:
    partial_results:
      max_results: 1
```

Filtering and ranking happen first, then the list is cut to `max_results`
(0–1,000). A value of 0 gives an empty page. This is the only fault a vector
collection supports; there are no injected timeouts or HTTP errors here.

When matches were dropped, the response carries these headers. A response that
wasn't cut has none of them:

| Header | Value |
|---|---|
| `X-Mockagents-Vector-Partial` | `true` |
| `X-Mockagents-Chaos-Action` | `partial` |
| `X-Mockagents-Chaos-Source` | Why it fired, e.g. `configured`, `seeded-rate`, `operation-rate`, `request-force` |

By default the fault applies to every query. Limit it with:

- `faults.rate` (0–1) with `faults.seed`: the same request gets the same
  decision on every run.
- `faults.operation_rates`: a rate per request path, such as
  `/collections/support-docs/points/search: 1`, which overrides `rate`. Use it
  to fault one profile and leave the others healthy.
- `X-Mockagents-Chaos: off` or `partial` on one request, which overrides both.
  `partial` only has an effect if the collection declares `partial_results`.

!!! note "A fractional rate needs an `X-Request-Id` header"
    The decision is based on the `X-Request-Id` you send. Without one, every
    request to a path gets the same decision, so `rate: 0.5` cuts all of them or
    none of them. Send a different id per request to see a mix.

## Errors

| Status | When |
|---|---|
| 400 | Invalid JSON, wrong dimension, unsupported filter, or a result limit outside 1–1,000 |
| 404 | Unknown collection, index, or namespace |
| 409 | Qdrant: creating a collection that exists. Chroma answers 400 for this |
| 413 | Request body too large |
| 507 | The memory limit is reached (see below) |

Bodies use the provider's shape: `status.error` for Qdrant, `code` and `message`
for Pinecone, and `error` and `message` for Chroma. Two details differ from the
real services. Invalid JSON always comes back in the Qdrant shape, and
Pinecone's `code` is `INVALID_ARGUMENT` even on a 404, so check the HTTP status.

Fields the mock doesn't know are ignored rather than rejected. For example, a
Qdrant `must_not` next to a `must` has no effect. If a filter seems to do
nothing, check that this page lists it.

## Limits

| Limit | Value |
|---|---|
| Vector length | 65,536 |
| Results per query | 1,000 |
| Data in one response | 8 MiB |
| Collections | 32, or 64 per tenant in multi-tenant mode |
| Points | 100,000 in all your collections together |
| Memory | 32 MiB, or 48 MiB per tenant, shared with uploaded files and stored conversations |

Memory usually runs out first. A 1,536-dimension point takes about 12 KB, so
roughly 2,600 of them fit. Short vectors are easier to read in a fixture and
test your code just as well.

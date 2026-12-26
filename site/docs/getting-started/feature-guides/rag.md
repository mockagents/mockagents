# Enforce evidence scope before generating a RAG answer

**Goal:** prevent a support assistant from using finance-only policy text.
The [retrieval lab](../labs/retrieval.md) checks vector shapes and partial
results, and [the RAG demo](https://github.com/mockagents/mockagents/tree/main/demo/rag-agent)
checks empty/low-score evidence and fabricated citations. This project adds a
**document-access boundary** before generation. It is a toy application policy,
not MockAgents authentication or a production RAG security mechanism.

**Time:** 20 minutes. **Track:** v0.5.0 and main. [Prepare the runner](index.md#setup-once).

## Run it

```sh
python demo/workshop/feature-guides/run.py rag --bin ./mockagents --track main
```

Expected:

```text
RAG: private top hit excluded; 30 days / REVIEW / ABSTAIN; no generation on denied evidence
rag: PASS
1/1 passed
```

## Study the fixtures

`policies.yaml` defines a three-dimensional cosine VectorCollection. The
finance-only document `private-refund` is the nearest neighbor to [1,0,0]
and says 90 days. The support document `public-return` is less similar and
says 30 days. The `decision.yaml` agent uses a deterministic wrong-claim
scenario, not an LLM. All text is fictional.

## Follow the request path

```text
verified application role → vector equality filter → verify payload audience
    → pass only permitted policy text to mock model → compare exact policy
    → answer / review / abstain
```

The Qdrant-compatible HTTP subset receives:

```json
{
  "vector": [1, 0, 0],
  "limit": 2,
  "filter": {"must": [{"key": "audience", "match": {"value": "support"}}]}
}
```

The runner first proves the fixture is adversarial by checking the unfiltered
top hit. It queries again with `audience=support` and checks the raw returned IDs and
audiences **before** applying the client-side guard. This detects a broken server
filter even if the client would independently remove private results. The application's test identity is a constant, not a
user-selected filter. Generation only receives permitted policy values.

| Evidence and model outcome | Decision |
| --- | --- |
| Allowed support evidence + "30 days" | 30 days |
| Allowed support evidence + "90 days" | REVIEW |
| Finance-only result sent to application | ABSTAIN before generation |
| Query for unknown audience | Empty results |

The runner independently checks mixed-scope evidence, denied-only evidence and
empty results. It compares the two permitted outbound request payloads with
actual interaction logs from the disposable mock (full body capture is enabled
**only for this synthetic exercise**). No private policy text is sent to
generation, and the denied/empty branches do not make model calls. The scratch
logs are destroyed, and no prompt bodies are included in the JSON report. Exact value comparison is
appropriate for this deliberately tiny policy domain; it is not general factual
verification.

## Failure exercise

In a disposable copy of `run.py`, replace `select_authorized` with
`return hits`. The final test must fail: untrusted retrieval entered the
generation stage. Restore the predicate. In a disposable runner copy, disable
the `q["filter"]` assignment in `search()`; the raw retrieval assertion must
fail even though client-side filtering would exclude the private result. Restore
the assignment. Then alter the permitted document
audience to finance in the fixture; verify an empty support retrieval fails
the expected-answer check. Restore the document and rerun.

## Acceptance and troubleshooting

If the wrong document ranks first even with the filter, inspect the exact
payload keys and the supported equality filter shape. This is an HTTP subset,
not real vector-database authorization. Do not use these deterministic vectors
to assess embedding relevance. Connect real identity and document ACLs in your
app, enforce authorization at storage and retrieval, and treat retrieved
content as untrusted. This example does not prove isolation in a real vector
store, semantic grounding, or resistance to prompt injection.

See [VectorMock](../../guides/vector-mock.md), [Tavily and Cohere](../../guides/search-rerank.md),
[search and guardrails](../labs/search.md) and [Multi-tenancy](tenants.md).

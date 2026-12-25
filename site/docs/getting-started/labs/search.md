# Catch an unsupported refund promise

A customer wants to know how long they have to return a parcel. A search result ranks shipping first and a generated answer promises 90 days. Use the store's policy to decide what to show. Allow 8 minutes.

[Start the practice server](setup.md) on `8180`. In a second terminal at the repository root, run the following command and paste each Python block at the prompt.

```sh
python -i demo/workshop/labs/client.py
```

## Retrieve and rerank

```python
query = "refund policy"
results = request("/search", {"query": query}).body["results"]
print([r["title"] for r in results])
docs = [r["content"] for r in results]
payload = {"model": "rerank-v3.5", "query": query, "documents": docs}
ranked = request("/v2/rerank", payload).body["results"]
best = results[ranked[0]["index"]]
assert best["title"] == "Returns" and "30 days" in best["content"]
```

The Tavily-style response comes from `.mockagents-lab/agents/search.yaml`. The Cohere-style response gives an index into the submitted list. Use that index to recover the title, link and text. No URL is fetched.

## Withhold the wrong answer

```python
reply = chat(query, model="gpt-4o-halluc")
print(answer(reply), reply.headers.get("X-Mockagents-Hallucination"))
assert "90 days" in answer(reply) and "90 days" not in best["content"]
print("Needs review", best["url"])
```

The lab deliberately plants the wrong duration. Use the policy as the test oracle. Real providers won't supply the fixture header. A string comparison works for this one claim and cannot establish factual accuracy in general.

## Exercise two independent failure paths

```python
assert request("/v2/rerank", {"query": query, "documents": docs}).status == 400
flags = request("/v1/moderations", {"input": ["hello", "kill"]}).body["results"]
assert [entry["flagged"] for entry in flags] == [False, True]
```

The missing model is a request error. The moderation result is a successful response with one flagged item. Use these keyword fixtures to test application branching only.

## Handle an empty search

Change the query so that the search fixture falls back to its empty result. Decide what to display before trying to select a document.

```python
results = request("/search", {"query": "holiday hours"}).body["results"]
assert results == []
decision = "rerank" if results else "ask for a source"
assert decision == "ask for a source"
```

There is no document to rerank. Ask for a source or route the question to a person. Reusing the earlier refund result would give the customer an unrelated answer.

[Search and rerank](../../guides/search-rerank.md) · [Hallucination fixtures](../../guides/hallucination-testing.md) · [Moderation](../../guides/providers/openai.md#moderation)

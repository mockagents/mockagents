# Test a support bot's retrieval layer

A support agent needs the returns policy even when the vector store delivers fewer results than requested. Check the embedding shape and the retrieval contract separately. Allow 8 minutes.

[Start the practice server](setup.md) on `8180`. In a second terminal at the repository root, run the following command and paste each Python block at the prompt.

```sh
python -i demo/workshop/labs/client.py
```

## Check repeatability

```python
params = {"model": "text-embedding-3-small", "input": "refund", "dimensions": 3}
vector = request("/v1/embeddings", params).body["data"][0]["embedding"]
assert len(vector) == 3
assert request("/v1/embeddings", params).body["data"][0]["embedding"] == vector
```

The mock generates deterministic numbers. Similar wording has no guaranteed semantic relationship. For a known nearest neighbor, open `.mockagents-lab/agents/rag-vector-collection.yaml` and use the fixture's exact vectors.

## Ask three stores for the same document

```python
v = [1, 0, 0]
route = "/collections/support-docs/points/search"
hits = request(route, {"vector": v, "limit": 2}).body["result"]
assert len(hits) == 1 and hits[0]["id"] == "refund-policy"
pine = request("/pinecone/support-docs/query", {"vector": v, "topK": 1})
assert pine.body["matches"][0]["id"] == "refund-policy"
path = "/api/v2/tenants/default_tenant/databases/default_database/collections/support-docs/query"
chroma = request(path, {"query_embeddings": [v], "n_results": 1})
assert chroma.body["ids"] == [["refund-policy"]]
```

Qdrant returns one hit because `partial_results.max_results` caps the result. Iterate over returned hits. Chroma groups matches by input vector. These are HTTP subsets. Check [client compatibility](../../guides/vector-mock.md) before using a vendor SDK.

## Distinguish partial results from bad input

```python
billing = request(route, {"vector": [0, 1, 0], "limit": 2})
assert billing.body["result"][0]["id"] == "billing-guide"
assert request(route, {"vector": [1, 0], "limit": 2}).status == 400
```

A 400 here calls for correcting the dimension before retrying. For a partial result, decide whether one document is enough to answer. Continue with [search and grounded answers](search.md) or [migrate an existing vector mock](../../guides/migrate-vector-doubles.md).

# Route alerts through a multi-agent pipeline

An outage needs an incident lead. Slower service only needs monitoring. Test the route as well as the words the system returns. Allow 8 minutes.

[Start the practice server](setup.md) on `8180`. In a second terminal at the repository root, run the following command and paste each Python block at the prompt.

```sh
python -i demo/workshop/labs/client.py
```

## Follow a sequential handoff

```python
path = "/api/v1/pipelines/"
research = request(path + "research-pipeline/run", {"input": "shipping"}).body
print([(n["node_id"], n["response"]["content"]) for n in research["nodes"]])
assert [n["node_id"] for n in research["nodes"]] == ["researcher", "summarizer"]
```

Compare the second answer with the first. The sequential pipeline passes the researcher's response into the summarizer. Find both agent references in `.mockagents-lab/agents/research-pipeline.yaml`.

## Take both graph branches

```python
route = path + "incident-routing/run"
page = request(route, {"input": "Checkout outage"}).body["nodes"]
watch = request(route, {"input": "Slow responses"}).body["nodes"]
assert [n["node_id"] for n in page] == ["triage", "lead"]
assert [n["node_id"] for n in watch] == ["triage", "monitor"]
print(page[0]["response"]["content"], watch[0]["response"]["content"])
```

Open `pipeline.yaml` and `router.yaml` in the practice directory. Match the router's `PAGE` and `WATCH` outputs to the edges. A response containing the right words from the wrong branch is a failed routing test.

## Try a variation

Predict the route for `Checkout restored` by reading the keyword rule. Then run this check.

```python
restored = request(route, {"input": "Checkout restored"}).body["nodes"]
assert [n["node_id"] for n in restored] == ["triage", "monitor"]
```

The router looks for `outage`. Without that word it selects the monitoring branch. The [Go incident client](https://github.com/mockagents/mockagents/blob/main/demo/workshop/incident/main.go) then makes a separate streaming call. That writer is outside the graph.

## If the result differs

A missing graph often means a referenced agent is absent. Inspect `request("/api/v1/pipelines").body` and check agent names against `ref`. Pipeline node rows in the log can carry status zero because they run internally. Check the HTTP status of the graph request separately.

[Pipelines reference](../../guides/pipelines.md) · [Assert routes in a suite](testing.md) · [Multi-agent playground](https://github.com/mockagents/mockagents/tree/main/demo/agent-playground)

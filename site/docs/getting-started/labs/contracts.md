# Detect a breaking tool or provider change

A warehouse client expects a tool called `check_stock`. Check whether a proposed change drops that contract, then run a separate comparison of provider response shapes. Allow 6 minutes.

[Prepare the practice files](setup.md) once. Run these commands from the repository root.

## Freeze the known interface

```sh
./mockagents contract extract .mockagents-lab/agents/stock.yaml -o .mockagents-lab/stock.json
./mockagents contract diff .mockagents-lab/stock.json .mockagents-lab/agents/stock.yaml
```

Expect exit code 0. Inspect `stock.json` for the tool name, required string `sku`, model and scenario names. This is an interface snapshot. To check behavior, run the [stock test suite](testing.md).

## Simulate a rename

Copy the contract to a second scratch file and rename just the tool in the copy.

```sh
python -c "from pathlib import Path; p=Path('.mockagents-lab/stock.json'); p.with_name('candidate.json').write_text(p.read_text(encoding='utf-8').replace('check_stock', 'find_stock'), encoding='utf-8')"
./mockagents contract diff .mockagents-lab/stock.json .mockagents-lab/candidate.json
```

Expect a breaking removal of `check_stock` and exit code 1. The added tool cannot satisfy clients still using the old name. Restore the original name in the candidate and rerun the diff. If both versions always pass, check that the paths differ and that the baseline is first.

## Check the adapter against saved evidence

```sh
./mockagents drift --baseline testdata/drift/cohere/baseline.json
```

Expect `No drift detected` for `cohere.rerank`. Inspect the manifest for the provider, SDK and mock artifacts. This compares checked-in snapshots without contacting a provider. It cannot detect changes made after the capture.

[Contract testing](../../guides/contract-testing.md) · [Provider drift and CI reports](../../guides/provider-drift.md) · [Try reranking](search.md)

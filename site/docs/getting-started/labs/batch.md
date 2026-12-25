# Find the missing invoice in a completed batch

The accounting team uploaded two invoices. A batch marked `completed` can still contain an invalid line. Find it without paying a wrong amount. Allow 8 minutes.

[Start the practice server](setup.md). In a second terminal at the repository root, run the standalone Python application against port 8180.

```sh
python demo/workshop/invoices/app.py clean --port 8180
python demo/workshop/invoices/app.py partial --port 8180
```

## Follow the file IDs

Open the [client](https://github.com/mockagents/mockagents/blob/main/demo/workshop/invoices/app.py) alongside the JSON reports. Each run uses new identifiers.

| Trace step | Request | Evidence to find |
| --- | --- | --- |
| Upload two invoices | `POST /v1/files` | Two JSONL records with different `custom_id` values and a returned file ID |
| Poll the batch | `POST /v1/batches` then `GET /v1/batches/{id}` | The input file ID, terminal status and `request_counts` |
| Collect output and errors | `GET /v1/files/{id}/content` | Separate success and error files for the partial run |
| Compare with the ledger | Local Python code | Both original IDs accounted for, even if rows arrive out of order |

In the partial case, `INV-101` succeeds. The second line requests embeddings in a Chat Completions batch. Its `response` is null and its error code is `invalid_request`. There is no second HTTP status for that line.

## Test two more failure modes

```sh
python demo/workshop/invoices/app.py mismatch --port 8180
python demo/workshop/invoices/app.py refusal --port 8180
```

Predict which run increments the failed-line counter. **Neither does.** For `INV-103`, compare 42000 cents with the ledger's 4200. For `INV-104`, inspect the refusal before attempting to parse JSON. Expect decisions `mismatch` and `refused`.

In the UI, open [Invoice desk in the workshop](../workshop.md), run **A failed batch line**, then select **Live server**. Expect **1 of 2 completed · 1 failed**. Run summaries belong to the UI's own server. These standalone commands use the separate practice server. Batch lines run internally, so an empty interaction log cannot tell you whether a batch ran.

## Recover a missing file

If a file returns 404, confirm the ID and port came from the same run and the same server is still running. Restarting discards uploaded files. [Structured output](structured.md) · [Files and batches](../../guides/providers/openai.md#files-and-batches)

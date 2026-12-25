# Invoice desk · Python

An accounts payable clerk needs to reconcile two invoices from a nightly import. An extraction service may return a valid number that is wrong. The local purchase ledger is the authority. All amounts use integer cents. The fixtures simulate extraction from synthetic invoice IDs. No OCR, upload of personal files or payment service is involved.

## Launch independently

Use Python 3.10+ and a local MockAgents binary. Run these commands from this directory in separate terminals. Use a clean, local-only environment and stop the server with Ctrl+C when done.

```sh
mockagents start --host 127.0.0.1 --port 8080 --agents-dir fixtures
```

```sh
python app.py clean
python app.py mismatch
python app.py refusal
python app.py partial
```

Pass `--port 8081` to both processes to change ports. Each run prints a JSON decision, summary and trace. The server stores the uploaded JSONL and output in memory. Restart it to discard those files. The workshop launcher automatically isolates and removes run data.

| Case | Expected decision | Inspect |
| --- | --- | --- |
| clean | matched | INV-101 is 6400 cents and INV-102 is 2850. Both match. |
| mismatch | mismatch | INV-103 returns 42000 against 4200. Two successful requests still produce one hold. |
| refusal | refused | INV-104 returns a refusal in the assistant message. Skip amount parsing. |
| partial | invalid-request | INV-102 has the wrong URL. A completed batch yields separate output and error files. |

## Follow the request

[app.py](app.py) uploads two JSONL lines to `/v1/files`, starts a delayed batch against `/v1/chat/completions`, polls `/v1/batches/{id}` with a deadline and reads both result files. Each request includes a JSON schema. [The extractor](fixtures/extractor.yaml) supplies known responses. The client checks the ID, field set, type, stop reason and amount independently.

Run `mockagents test --agents-dir fixtures fixtures/suite.yaml` to check the fixture. Run `python -m unittest discover -s demo/workshop/tests` from the repository root for the client checks including reversed, missing and duplicate IDs.

**Practice.** In a disposable copy change INV-103 to 4200 in the YAML, restart the server and run `mismatch`. Both amounts now match. The suite should flag the missing planted error. Restore 42000 and confirm both the scenario and suite are green. Explain why the batch error count alone could never catch this bug.

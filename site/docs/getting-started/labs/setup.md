# Track a parcel with your first mock

**Goal** · Run a real HTTP request, find the YAML rule that answered it and prove that a different input selects the fallback. Allow 10 minutes after installing the tools.

If you only want the visual walkthrough, open the [developer workshop](../workshop.md). These labs use a separate server so that experiments leave the workshop's history alone.

## 1. Prepare the practice directory

Use a checkout containing `demo/workshop/labs` with Git, Python 3.10+ and the Go toolchain selected by `go.mod`. Node.js 24+ is only needed for guides that say so. Use `python3` in place of `python` if necessary. Fetch the source and modules once while online. If you already have the checkout, start at `go mod download` in its root.

```sh
git clone https://github.com/mockagents/mockagents.git
cd mockagents
go mod download
python demo/workshop/labs/prepare.py
```

The setup script copies a selection of repository examples and workshop fixtures to `.mockagents-lab/`. If you already prepared this checkout, reuse the existing copies and skip preparation. You should see 22 files under `agents`, one under `mcp` and one under `a2a`. Edit only these copies. Some examples share a model name, so loading the entire examples directory can route a request to the wrong agent.

## 2. Build and start in terminal A

Use a fresh terminal without deployment credentials, proxy settings or provider configuration. Keep the service on loopback and send only the synthetic data in these exercises.

=== "Windows PowerShell"

    ```powershell
    go build -o mockagents.exe ./cmd/mockagents
    $env:MOCKAGENTS_DATA_DIR = "$PWD/.mockagents-lab/data"
    $env:MOCKAGENTS_LOG_BODIES = "none"
    ./mockagents validate .mockagents-lab/agents
    ./mockagents start --host 127.0.0.1 --port 8180 --agents-dir .mockagents-lab/agents
    ```

=== "macOS or Linux"

    ```sh
    go build -o mockagents ./cmd/mockagents
    export MOCKAGENTS_DATA_DIR="$PWD/.mockagents-lab/data"
    export MOCKAGENTS_LOG_BODIES=none
    ./mockagents validate .mockagents-lab/agents
    ./mockagents start --host 127.0.0.1 --port 8180 --agents-dir .mockagents-lab/agents
    ```

Expect validation to succeed. Leave terminal A running. If you reopen that terminal, set the two environment variables again before starting. If port 8180 is busy, identify the other listener before proceeding.

## 3. Send a request from terminal B

Open a second terminal in the repository root. Start the small HTTP client included in this checkout.

```sh
python -i demo/workshop/labs/client.py
```

Paste the following into the Python prompt. The helper prints the HTTP status. Use `.body` for decoded JSON or text and `.headers` for response headers.

```python
ready = request("/api/v1/ready")
assert ready.status == 200 and ready.body["status"] == "ready"
reply = chat("track PK-42")
print(answer(reply))
assert answer(reply) == "Parcel PK-42 is in transit."
```

`chat` sends `POST /v1/chat/completions` to `127.0.0.1:8180`. The equivalent request uses the provider's JSON format.

```python
payload = {"model": "parcel", "messages": [{"role": "user", "content": "track PK-42"}]}
raw = request("/v1/chat/completions", payload)
print(raw.body["choices"][0]["message"]["content"])
```

## 4. Change the input and prove the match

Open `.mockagents-lab/agents/parcel.yaml`. The registered name is `parcel-desk`. The model selector is `parcel`. The `tracking` scenario captures the digits and prefix as `ref`. Its template inserts that value into the reply. The rule without a match is the fallback.

```python
assert answer(chat("track PK-731")) == "Parcel PK-731 is in transit."
assert answer(chat("track ABC")) == "Send a tracking number."
print(request("/api/v1/logs?agent=parcel-desk&limit=3&fields=meta").body)
```

Look for `tracking` and `default`. If the last call is missing, repeat just the log query after a moment. Log writes are asynchronous. If neither rule appears, check the model and the server's fixture directory.

## Reset and continue

Use `exit()` to leave Python and Ctrl+C to stop a server. Restarting clears process-local state. The data directory retains log metadata. For a clean copy, stop the processes, rename `.mockagents-lab` to an unused name such as `.mockagents-lab-backup-1` and run the preparation step again. The script refuses to overwrite an existing directory.

Keep the `.mockagents-lab-backup-` prefix. Git and Docker ignore these backups and the active practice directory. A backup can contain a team key, logs or recorded requests. Keep it private and discard it when you finish.

Continue with [writing a new rule](authoring.md), [sessions](state.md), [provider APIs](providers.md) or the [practice map](index.md). For a project of your own, try [your first agent](../first-agent.md) and [scenario packs](../../guides/scenario-packs.md).

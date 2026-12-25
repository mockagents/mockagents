# Rehearse a deployment without a cluster

Before sharing a mock server, prove that it loads the intended fixtures, survives a restart as expected and has working probes. Allow 8 minutes for the local exercise. Container and chart checks are optional.

## Check what persists

[Start the practice server](setup.md) on `8180`. In a second terminal at the repository root, run the following command and paste each Python block at the prompt.

```sh
python -i demo/workshop/labs/client.py
```

```python
assert request("/api/v1/health").status == 200
assert request("/api/v1/ready").status == 200
assert answer(chat("track PK-42")) == "Parcel PK-42 is in transit."
cid = request("/v1/conversations", {}).body["id"]
assert request("/v1/conversations/" + cid).status == 200
```

Wait a second, then stop the server with Ctrl+C. Leave Python open. Restart in the same terminal with the same data directory and agents directory.

```sh
./mockagents start --host 127.0.0.1 --port 8180 --agents-dir .mockagents-lab/agents
```

```python
assert request("/api/v1/ready").status == 200
assert request("/v1/conversations/" + cid).status == 404
rows = request("/api/v1/logs?agent=parcel-desk&fields=meta&limit=1").body
assert rows and rows[0]["scenario_name"] == "tracking"
```

The agent definitions live on disk. The SQLite data directory retains log records. The conversation lived in memory. If the log disappeared, inspect `MOCKAGENTS_DATA_DIR` and check that logging is enabled. Repeat the health checks before routing traffic.

## Optional container check

With a running Docker engine, build the image locally. Initial builds can need network access. Use a separate loopback port and mount the practice files read-only.

```sh
docker build -t mockagents:practice .
docker run --rm -p 127.0.0.1:8185:8080 -e MOCKAGENTS_LOG_BODIES=none -v "$PWD/.mockagents-lab/agents:/agents:ro" mockagents:practice
```

Use the helper in the other terminal. Verify a model response as well as readiness.

```python
assert request("/api/v1/ready", port=8185).status == 200
body = {"model": "parcel", "messages": [{"role": "user", "content": "track PK-42"}]}
assert answer(request("/v1/chat/completions", body, port=8185)) == "Parcel PK-42 is in transit."
```

Stop the disposable container with Ctrl+C. Its data directory has no persistent volume.

## Optional Kubernetes preview

```sh
helm lint ./deploy/helm/mockagents
helm template practice ./deploy/helm/mockagents
```

Inspect the rendered deployment for one replica, `/api/v1/health` and `/api/v1/ready`. This renders locally. It does not pull an image or install a release. Verify the image, private access, agent mount and persistent storage before installing. Extra replicas do not share process-local sessions.

[Docker volumes](../docker.md) · [Compose and Helm](../../guides/deployment.md) · [Team controls](teams.md) · [Operations checklist](../../guides/operations.md)

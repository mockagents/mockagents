# Deployment

How to run MockAgents as a service for other people or for a cluster. On your own
machine you only need `mockagents start` or [Docker](../getting-started/docker.md).

## Decide first

| Question | Recommendation |
|---|---|
| Who can reach it? | Keep it on a private network. Model endpoints accept calls without a key |
| One team or several? | For several, use [multi-tenant mode](multi-tenancy.md) |
| How many replicas? | **One.** Agents, sessions, and logs are kept per process |
| Where do agents come from? | Files from version control, mounted read-only, or a writable volume if you manage agents through the [API](managing-agents.md) |
| What must survive a restart? | The data directory: tenants, keys, logs, and audit |

## A single host

Download the binary ([installation](../getting-started/installation.md)) and run it under
your service manager:

```ini title="/etc/systemd/system/mockagents.service"
[Unit]
Description=MockAgents
After=network.target

[Service]
User=mockagents
Environment=MOCKAGENTS_DATA_DIR=/var/lib/mockagents
Environment=MOCKAGENTS_LOG_MAX_ROWS=100000
Environment=MOCKAGENTS_TRUSTED_PROXIES=127.0.0.1
ExecStart=/usr/local/bin/mockagents start --agents-dir /etc/mockagents/agents --json-logs
Restart=on-failure
StateDirectory=mockagents
StateDirectoryMode=0700

[Install]
WantedBy=multi-user.target
```

```bash
sudo useradd --system --shell /usr/sbin/nologin mockagents
sudo systemctl daemon-reload
sudo systemctl enable --now mockagents
```

The service only needs to read `/etc/mockagents/agents`. To manage agents through the API,
make that folder writable for the `mockagents` user.

The server listens on `127.0.0.1` and speaks plain HTTP, so put a reverse proxy with TLS in
front of it. Streams must not be buffered:

```nginx
location / {
    proxy_pass http://127.0.0.1:8080;
    proxy_http_version 1.1;
    proxy_buffering off;                       # streaming responses
    proxy_read_timeout 1h;                     # long streams, live logs
    client_max_body_size 10m;                  # the server's own limit
    proxy_set_header X-Forwarded-For $remote_addr;
    proxy_set_header Upgrade $http_upgrade;    # Realtime WebSocket
    proxy_set_header Connection $connection_upgrade;
}
```

`$connection_upgrade` needs the usual
[`map` block](https://nginx.org/en/docs/http/websocket.html) in your `http` section.

`MOCKAGENTS_TRUSTED_PROXIES` and `X-Forwarded-For` belong together: they tell the server who
the real client is. Without them all clients look like one, and 30 wrong keys in a minute from
any of them block the management API for everybody.

## Everything together with Compose

`start`, `mcp`, and `a2a` are separate processes. This runs all three from one folder of
YAML:

```yaml title="compose.yaml"
services:
  models:
    image: mockagents:local
    ports: ["127.0.0.1:8080:8080"]
    volumes: ["./agents:/agents:ro", "data:/data"]
  tools:
    image: mockagents:local
    command: ["mcp", "--bind", "0.0.0.0", "--port", "8081", "--agents-dir", "/agents"]
    ports: ["127.0.0.1:8081:8081"]
    volumes: ["./agents:/agents:ro"]
    healthcheck: { disable: true }
  agents:
    image: mockagents:local
    command: ["a2a", "--bind", "0.0.0.0", "--port", "8083", "--agents-dir", "/agents"]
    ports: ["127.0.0.1:8083:8083"]
    volumes: ["./agents:/agents:ro"]
    healthcheck: { disable: true }
volumes:
  data:
```

[Build the image](../getting-started/docker.md#get-the-image) first. The image's health
check expects the main server, so it is switched off for the other two. If the folder has
more than one `MCPServer` or `A2AServer`, add `--server <name>`.

## Kubernetes

The Helm chart is in
[`deploy/helm/mockagents`](https://github.com/mockagents/mockagents/tree/main/deploy/helm/mockagents).
It runs as a non-root user with a read-only root file system.

!!! warning "Set your own image"
    The chart's default image is not published yet. Build it, push it to your
    registry, and set `image.repository` and `image.tag`.

```yaml title="values.yaml"
image:
  repository: registry.example.com/mockagents
  tag: "0.5.0"

agents:
  inline:
    support.yaml: |
      apiVersion: mockagents/v1
      kind: Agent
      metadata:
        name: support
      spec:
        protocol: openai-chat-completions
        model: support-bot
        behavior:
          scenarios:
            - name: default
              response:
                content: "Hello from Kubernetes."

persistence:
  enabled: true
  size: 1Gi
```

```bash
helm lint ./deploy/helm/mockagents -f values.yaml
helm install mock ./deploy/helm/mockagents -f values.yaml
helm test mock
```

Applications in the same namespace reach it at
`http://mock-mockagents:8080`, so set `OPENAI_BASE_URL=http://mock-mockagents:8080/v1`.

For more than a few agents, keep them in a ConfigMap of your own and set
`agents.existingConfigMap` to its name. You must set one of the two: without agents the pod
does not start. The example agent inside the image does not help, because the mounted
ConfigMap hides it.

Common additions:

| Need | Value |
|---|---|
| Multi-tenant mode | `env.MOCKAGENTS_MULTI_TENANT: "1"` |
| Secrets, such as the bootstrap key or a Postgres URL | `existingSecret`. Never `env`, which is stored in clear text |
| Public host name and TLS | `ingress` |
| Restrict who can connect | `networkPolicy.enabled: true` |
| Prometheus Operator | `serviceMonitor.enabled: true`. In multi-tenant mode `/metrics` needs the platform key: set `serviceMonitor.authorization` too |

The [chart README](https://github.com/mockagents/mockagents/blob/main/deploy/helm/mockagents/README.md)
lists every value.

A mounted ConfigMap is read-only, so agents cannot be changed through the API or console
in this setup. Update the ConfigMap and restart the pod.

## Health checks

| Path | Use it for |
|---|---|
| `/api/v1/health` | Liveness: the process runs |
| `/api/v1/ready` | Readiness: agents are loaded, the interaction log answers, and the server is not shutting down |

Neither needs a key. On `SIGTERM` the server stops accepting work and gives running
requests 20 seconds to finish. Change that with `MOCKAGENTS_SHUTDOWN_TIMEOUT`.

## Upgrade

1. Read the
   [changelog](https://github.com/mockagents/mockagents/blob/main/CHANGELOG.md).
2. Run `mockagents validate` with the **new** version against your agents. Validation can
   get stricter between versions.
3. Back up the data directory. See [Operations](operations.md#backup-and-restore).
4. Replace the binary or image, and check `/api/v1/ready`.

## Next

[Security](security.md) · [Operations](operations.md) ·
[Observability](observability.md) · [Configuration](../reference/configuration.md)

# Run with Docker

This page gets a mock server running in a container, serving your own agents. For
Kubernetes, see [Deployment](../guides/deployment.md).

## Get the image

```bash
docker pull mockagents/mockagents:0.6.0-rc.3
```

The same image is on GHCR as `ghcr.io/mockagents/mockagents:0.6.0-rc.3`. Name the
version: the `latest` tag comes with the stable 0.6.0 release.

To use the current `main` instead, build the image from a checkout and use
`mockagents:local` as the image name in the commands below:

```bash
git clone https://github.com/mockagents/mockagents.git
cd mockagents
docker build -t mockagents:local .
```

## Start it

Run this from a folder that contains an `agents` directory. If you do not have
one, [build your first agent](first-agent.md) or run `mockagents init`. To just look
around, leave out the `-v` option: the image holds one example agent, with the model
name `gpt-4o`.

```bash
docker run --rm --name mockagents -p 127.0.0.1:8080:8080 \
  -v "$PWD/agents:/agents:ro" mockagents/mockagents:0.6.0-rc.3
```

In another terminal:

```bash
curl -s http://127.0.0.1:8080/api/v1/ready
```

A server that can answer requests returns `200` and lists its checks as `ok`. Press
`Ctrl+C` in the first terminal to stop it before you try the next command.

What the options do:

| Option | Why |
|---|---|
| `-p 127.0.0.1:8080:8080` | Publishes the port on your machine only. Use `-p 8080:8080` to reach it from other hosts, and read [Security](../guides/security.md) first. |
| `-v "$PWD/agents:/agents:ro"` | Serves your YAML in place of the example. `:ro` keeps the container from changing it. |

## Where things are

| Path | Contents |
|---|---|
| `/agents` | Your YAML, or the example agent if you mount nothing. The server exits if a mounted folder holds no valid agent. |
| `/data` | SQLite databases: interaction log, audit log, tenancy. Also the working directory. |

The process runs as user `10001`, not root. If you mount a host folder on `/data`,
that user must be able to write to it. A named volume avoids the problem:

```bash
docker run --rm -p 127.0.0.1:8080:8080 \
  -v "$PWD/agents:/agents:ro" -v mockagents-data:/data mockagents/mockagents:0.6.0-rc.3
```

## Pass options

Anything after the image name replaces the default command, so repeat the parts
you still need:

```bash
docker run --rm -p 127.0.0.1:8080:8080 -v "$PWD/agents:/agents:ro" mockagents/mockagents:0.6.0-rc.3 \
  start --host 0.0.0.0 --agents-dir /agents --watch --log-level debug
```

Keep `--host 0.0.0.0`. The default, `127.0.0.1`, is only reachable from inside
the container.

Environment variables are often simpler, because they leave the command alone:

```bash
docker run --rm -p 127.0.0.1:8080:8080 -v "$PWD/agents:/agents:ro" \
  -e MOCKAGENTS_LOG_BODIES=none mockagents/mockagents:0.6.0-rc.3
```

[Configuration](../reference/configuration.md) lists them all.

## Run other commands

The image contains the whole CLI:

```bash
docker run --rm -v "$PWD/agents:/agents:ro" mockagents/mockagents:0.6.0-rc.3 validate /agents
docker run --rm -v "$PWD/agents:/agents:ro" mockagents/mockagents:0.6.0-rc.3 test --agents-dir /agents
```

`test` needs at least one [test suite](../guides/test-suites.md) in the folder.

To serve an MCP mock, put an [`MCPServer` file](../guides/mcp.md) in the folder,
publish the port, and bind it to all interfaces:

```bash
docker run --rm -p 127.0.0.1:8081:8081 -v "$PWD/agents:/agents:ro" mockagents/mockagents:0.6.0-rc.3 \
  mcp --bind 0.0.0.0 --agents-dir /agents
```

## Put your agents in the image

To ship an image that needs no mount, copy your agents in and remove the example:

```dockerfile title="Dockerfile"
FROM mockagents/mockagents:0.6.0-rc.3
RUN rm /agents/example-agent.yaml
COPY agents/ /agents/
```

## Use it with Docker Compose

Put the mock next to your application and point the application at the service
name:

```yaml title="compose.yaml"
services:
  mockagents:
    image: mockagents/mockagents:0.6.0-rc.3
    volumes:
      - ./agents:/agents:ro
    healthcheck:
      test: ["CMD", "wget", "-qO-", "http://127.0.0.1:8080/api/v1/ready"]
      interval: 5s
      retries: 10
  app:
    image: my-app
    environment:
      OPENAI_BASE_URL: http://mockagents:8080/v1
      OPENAI_API_KEY: mock
    depends_on:
      mockagents:
        condition: service_healthy
```

`depends_on` with `service_healthy` holds your app back until the mock has loaded
its agents.

The repository has its own `docker-compose.yml`, which builds the image and
serves the shipped examples. Run it from a checkout with `make docker-up`, and
stop it with `make docker-down`.

## Problems

| Symptom | Cause |
|---|---|
| `connection reset` or `connection refused` from the host | The server is bound to `127.0.0.1` inside the container. Add `--host 0.0.0.0`. |
| Container exits with `no valid agent definitions found` | The folder you mounted is empty or holds no valid agent. Check the mount path. |
| `interaction logging disabled` or `unable to open database file` in the log | User `10001` cannot write to the folder mounted on `/data`. The server still answers requests, but keeps no interaction or audit log. |
| `--watch` ignores edits | File events do not cross the VM boundary on some Docker Desktop setups. Restart the container. Or mount the folder without `:ro`, let user `10001` write to it, and use [`mockagents add --replace`](../guides/managing-agents.md). |

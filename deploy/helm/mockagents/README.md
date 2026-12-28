# mockagents Helm chart (v0.2)

Deploy [MockAgents](https://github.com/mockagents/mockagents) on
Kubernetes. The chart runs the existing Docker image as a non-root
Deployment, exposes it via a Service, and mounts agent definitions from
a ConfigMap. The pod disables Kubernetes service-link environment variables so
the generated `MOCKAGENTS_PORT=tcp://...` variable from a Service named
`mockagents` cannot collide with the application's integer
`MOCKAGENTS_PORT` setting. v0.2 adds opt-in HPA, PDB, NetworkPolicy, and a
Prometheus Operator ServiceMonitor. Those optional resources remain off by
default; the service-link safeguard applies to every pod.

## Install

```bash
helm install demo ./deploy/helm/mockagents \
  --set agents.inline."echo.yaml"="$(cat examples/minimal-agent.yaml)"
```

Or, more ergonomically, pass a values file:

```yaml
# my-values.yaml
image:
  tag: "0.6.0-rc.3"

agents:
  inline:
    echo.yaml: |
      apiVersion: mockagents/v1
      kind: Agent
      metadata:
        name: echo-agent
      spec:
        protocol: openai-chat-completions
        behavior:
          scenarios:
            - name: default
              response:
                content: "hello from k8s"

service:
  type: ClusterIP
  port: 8080
```

```bash
helm install demo ./deploy/helm/mockagents -f my-values.yaml
helm test demo
```

## Providing agent definitions

Two modes, pick one:

- **`agents.inline`** — a map of filename → YAML string. The chart
  renders a ConfigMap for you. Good for small demos, CI fixtures, and
  single-agent deployments.
- **`agents.existingConfigMap`** — name of a ConfigMap you manage
  yourself (Kustomize, GitOps, etc.). Each key in the CM becomes a
  file under `/agents/`. Good for production.

When both are empty the server starts but every request fails with
`no valid agent definitions found`. `helm install` prints a warning
in the NOTES in that case.

## Common overrides

| Value                                | Purpose                                                  |
| ------------------------------------ | -------------------------------------------------------- |
| `image.repository`                   | Image to run. Default `ghcr.io/mockagents/mockagents`.   |
| `image.tag`                          | Pin a specific Docker image tag.                         |
| `image.digest`                       | Pin by digest (`sha256:…`); overrides `image.tag`.       |
| `replicaCount`                       | Replicas. Values above 1 are refused unless `multiReplica.acknowledged=true`, even when a tenancy DSN is configured. |
| `multiReplica.acknowledged`          | Explicitly accept per-pod registry, session, interaction-log, audit-log and rate-state behavior. |
| `service.type`                       | `ClusterIP` (default), `NodePort`, or `LoadBalancer`.    |
| `ingress.enabled` + `ingress.hosts`  | Put an Ingress in front of the service.                  |
| `persistence.enabled`                | Create a PVC (size/accessModes/storageClass) for `/data`; off = emptyDir. `/data` is always mounted and `MOCKAGENTS_DATA_DIR` points at it. A PVC preserves data across pod replacement when its backing volume can attach to the target node. |
| `persistence.existingClaim`          | Mount a pre-created PVC instead of the chart-managed one. |
| `existingSecret`                     | Secret exposed via `envFrom` for `MOCKAGENTS_BOOTSTRAP_KEY`, `MOCKAGENTS_OIDC_CLIENT_SECRET`, a `MOCKAGENTS_TENANCY_DSN` with a password. `env` values render in clear text. |
| `extraEnvFrom`                       | Additional `envFrom` entries (configMapRef / secretRef). |
| `env.OTEL_EXPORTER_OTLP_ENDPOINT`    | Ship traces to an OTLP/HTTP collector.                   |
| `logLevel`                           | `debug`, `info`, `warn`, `error`.                        |
| `host`                               | Bind address inside the pod; defaults to `0.0.0.0`.      |
| `extraArgs`                          | Extra flags appended to `mockagents start`.              |
| `autoscaling.enabled`                | **v0.2** — render an HPA (`autoscaling/v2`) targeting CPU and/or memory. |
| `podDisruptionBudget.enabled`        | **v0.2** — render a PDB so node drains can't take every replica at once. |
| `networkPolicy.enabled`              | **v0.2** — render a NetworkPolicy locking down ingress + egress. |
| `serviceMonitor.enabled`             | **v0.2** — render a Prometheus Operator ServiceMonitor for `/metrics` (the endpoint itself landed with the R9 operability slice). |
| `serviceMonitor.authorization`       | Reference a platform-key Secret for authenticated multi-tenant scrapes. The Secret must exist in the ServiceMonitor namespace. |

## Verify before installing

Persistence durability and scheduling depend on the provisioner. For example,
k3s `local-path` keeps the data on one node: container and pod restarts on that
node retain it, but draining or losing that node can leave the replacement pod
Pending because the PV is node-affine. For cross-node rescheduling, set
`persistence.storageClass` or `persistence.existingClaim` to storage backed by
a shared/network volume and verify its access, reclaim, backup, and restore
policy. The chart does not claim high availability for its single-replica
SQLite topology.

```bash
helm lint ./deploy/helm/mockagents
helm template demo ./deploy/helm/mockagents -f my-values.yaml | kubectl apply --dry-run=client -f -
```

## Uninstall

```bash
helm uninstall demo
```

## What's new in v0.2

- **HorizontalPodAutoscaler** — opt in with `autoscaling.enabled=true`.
  Targets CPU utilization by default; supports memory utilization,
  configurable min/max replicas, and a passthrough `behavior` block
  for stabilization windows. Renders against `autoscaling/v2`.
- **PodDisruptionBudget** — opt in with
  `podDisruptionBudget.enabled=true`. Off by default because the
  default `replicaCount` is 1 (a `minAvailable: 1` PDB would block
  drains entirely); flip it on once you raise replicas or enable
  autoscaling.
- **NetworkPolicy** — opt in with `networkPolicy.enabled=true`.
  Three knobs: `allowSameNamespace` (default true),
  `allowExternalIngress` for cluster-wide controllers, and
  user-supplied `ingressFrom` / `egressRules` arrays. DNS egress
  is allowed by default via `allowDNS`.
- **ServiceMonitor** — opt in with `serviceMonitor.enabled=true`.
  Requires the Prometheus Operator CRDs to be installed before applying the
  rendered manifest; defaults to a 30s scrape
  interval against the named `http` port. Forwards user-supplied
  `relabelings` / `metricRelabelings` / extra `labels` so the right
  Prometheus instance picks it up. In multi-tenant mode `/metrics` needs a
  dedicated platform key. Create its Secret in the ServiceMonitor namespace
  and set `serviceMonitor.authorization.enabled=true`,
  `credentials.name`, and `credentials.key`.

  Rotate without a scrape outage by minting the replacement platform key,
  updating the referenced Secret, waiting for Prometheus to reload it and
  confirming successful scrapes, then revoking the old key. Platform keys are
  bootstrap-managed credentials and must not be shared with application users.

All four are off by default. With every flag enabled, `helm template`
renders 10 resources; defaults still render the same 6 as v0.1.

## Probes

Liveness and readiness point at **different** paths, and that is the point:

| Probe | Path | Question it answers |
| --- | --- | --- |
| `livenessProbe` | `/api/v1/health` | Is the process running? Returns 200 unconditionally — a pod that is alive but misconfigured must not be restarted, because a restart fixes nothing. |
| `readinessProbe` | `/api/v1/ready` | Can this instance serve a mock? Verifies agent fixtures are loaded and the interaction-log store answers; returns 503 naming the failing dependency otherwise. |

Both paths are overridable via `probes.liveness.path` / `probes.readiness.path`.
Neither requires credentials, even in multi-tenant mode — a kubelet has no API
key, and the readiness body carries no agent, tenant, or configuration data.

## What's still deferred

- Cluster-tier RBAC + admission controls — bring your own cluster
  defaults. Tenancy secrets go in a Secret referenced by `existingSecret`,
  never in a ConfigMap.
- Multi-replica operation requires `multiReplica.acknowledged=true` regardless
  of `MOCKAGENTS_TENANCY_DSN`. Postgres shares tenancy credentials and the
  spend ledger only. Registry edits, sessions, interaction and audit logs, and
  rate state remain per pod; use sticky routing where session continuity is
  required and accept that write/read results can differ by pod.
- Chart-managed persistence cannot be combined with multiple replicas. A
  Deployment would mount the same claim in every pod, but the SQLite registry,
  interaction and audit stores are not shared multi-writer databases. Use one
  replica when persistence is enabled, or keep per-pod ephemeral storage after
  explicitly acknowledging the multi-replica limitations.

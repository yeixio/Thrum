# thrum-collector

Watches a Kubernetes cluster with **read-only** access and publishes a normalized health state for the Thrum sound engine, or for anything else that wants it.

## Run it

Requires Go 1.26 or newer.

```sh
cd collector
go run ./cmd/thrum-collector            # uses your current kubeconfig context
```

Then start the app (`npm run dev` in the repository root) and press **Connect a cluster**.

| Flag | Meaning |
|---|---|
| `--kubeconfig` | Path to a kubeconfig. Defaults to `$KUBECONFIG`, then `~/.kube/config`. |
| `--context` | Kubeconfig context. Defaults to the current one. |
| `--namespace` | Watch pods and deployments in one namespace only. |
| `--exclude-namespaces` | Comma-separated namespaces to ignore. |
| `--listen` | Address to serve on. Default `127.0.0.1:7878`. |
| `--interval` | How often to publish. Default `2s`. |
| `--prometheus-url` | Prometheus address, for network and disk activity. |
| `--config` | YAML file, see [`thrum.example.yaml`](thrum.example.yaml). Without it, `thrum/collector.yaml` in your user config directory is loaded if it exists. |
| `--once` | Print the current state as JSON and exit. |

### No cluster handy?

A stand-in API server ships with the repository:

```sh
go run ./hack/fakeapi --scenario failing &     # healthy, busy or failing
go run ./cmd/thrum-collector --kubeconfig /tmp/thrum-fake.kubeconfig \
    --prometheus-url http://127.0.0.1:7879
```

The fake server also answers as a stand-in Prometheus on the same address.

## What it reads

Nodes, pods and deployments (list and watch), node usage from the Metrics API if metrics-server is installed, and one timed request to `/readyz`. The full permission set is in [`deploy/rbac.yaml`](../deploy/rbac.yaml). It contains no verbs that change anything.

Clusters without metrics-server work. CPU and memory are then reported as unavailable, and health is unaffected.

### Prometheus (optional)

The Kubernetes API does not say how much network or disk activity there is. Point the collector at a Prometheus server to add them to the sound:

```sh
go run ./cmd/thrum-collector --prometheus-url http://localhost:9090
```

If Prometheus runs inside the cluster, forward it first, for example `kubectl -n monitoring port-forward svc/prometheus-operated 9090`.

- The default queries use node_exporter metrics. Every query can be replaced in the config file, as long as it returns a single number.
- Throughput is scaled against the busiest level seen so far, which fades with a one hour half-life, so the sound adapts to clusters of any size. Set a fixed "fully busy" level in the config if you prefer.
- On clusters without metrics-server, Prometheus also supplies CPU and memory.
- Thrum only runs instant queries. If Prometheus stops answering, network and disk go silent and health is unaffected.

For the desktop app, put these settings in `thrum/collector.yaml` in your user config directory (see the top of [`thrum.example.yaml`](thrum.example.yaml)).

## The health model

Busy is not unhealthy. CPU and memory are reported as **load** and never lower the health score. Only **conditions** do:

| Condition | Counts |
|---|---|
| `pendingPods` | Pods Pending for longer than the grace period |
| `crashLoop` | Pods with a container in `CrashLoopBackOff` |
| `failedWorkloads` | Deployments below minimum availability or with a stalled rollout, pods that cannot pull or create their containers, recently failed pods |
| `nodeNotReady` | Nodes that are NotReady. Nodes under memory, disk or PID pressure count half |
| `apiLatency` | API server round-trip time. An unreachable API server caps health at 25 |

Each condition is a 0 to 1 severity that works at any cluster size: one bad node out of three is serious by proportion, and one out of five hundred still registers by count. Health is 0 to 100. Each condition removes its weight's share of what remains, so several symptoms of one outage do not immediately hit zero. Weights and thresholds are configurable.

## Anomaly detection

Separately from health, the collector learns what is normal for this cluster and reports when it behaves unlike itself. It tracks CPU, memory, network, disk, restart rate and API latency, each against a slowly moving average and spread.

- **Unusual is not unhealthy.** The anomaly score never changes the health score. In the sound it is drift: pitch and filter wander and a faint beating appears, with none of the dissonance used for failures.
- Nothing is reported for the first 10 minutes while it learns. A persistent change becomes the new normal after a few 30 minute windows.
- Load can be unusual in either direction (traffic vanishing is as odd as a spike). Restarts and API latency only count when they rise.
- The baseline lives in memory and is relearned when the collector restarts.

Tuning lives in the `anomaly` section of the config file.

## API

| Endpoint | Returns |
|---|---|
| `GET /healthz` | `ok` when the collector is running |
| `GET /v1/state` | The latest state as JSON |
| `GET /v1/history` | Problems and events of the last 6 hours, the latest first |
| `GET /v1/stream` | Server-sent events: `state` on every update, `event` for restarts, deployments, scaling and failures |

```json
{
  "cluster": "homelab",
  "time": "2026-01-01T12:00:00Z",
  "state": {
    "health": 86,
    "load": { "cpu": 0.42, "memory": 0.61, "network": 0, "disk": 0 },
    "conditions": { "pendingPods": 0, "crashLoop": 0.25, "nodeNotReady": 0, "apiLatency": 0, "failedWorkloads": 0 },
    "anomaly": 0.4
  },
  "problems": [
    {
      "type": "podCrashLooping",
      "namespace": "media",
      "name": "indexer-0",
      "detail": "Container main has restarted 14 times (OOMKilled, exit code 137).",
      "since": "2026-01-01T11:42:00Z"
    }
  ],
  "problemsTotal": 1,
  "anomaly": { "score": 0.4, "learning": false, "signals": { "network": 0.4 } },
  "detail": { "nodesTotal": 3, "nodesNotReady": 0, "podsTotal": 41, "podsCrashLooping": 1 }
}
```

### Problems and history

`problems` names what lowers the health score, the most serious first. It holds at most 50, and `problemsTotal` counts them all. `since` is missing when a problem was already there at startup and the cluster does not say when it began. The types are `apiUnreachable`, `nodeNotReady`, `deploymentUnavailable`, `podCrashLooping`, `podFailing`, `podPending`, `nodePressure` and `apiSlow`.

`/v1/history` remembers problems after they end, with the lowest health score while each lasted, and counts repeated events together. A problem that comes back within 10 minutes counts as the same one. The history lives in memory, so it starts empty when the collector restarts.

## Security

- The API is read-only and serves on loopback by default.
- Browsers may only read it from loopback origins, the desktop app, or origins listed in `allowOrigins`. This stops an arbitrary website from reading your cluster's health through your browser.
- To serve on another address, set `THRUM_TOKEN`. The collector refuses to start on a non-loopback address without it. Clients send it as `Authorization: Bearer <token>` or `?token=<token>`. Use TLS in front of it if the network is not trusted.

## Test

```sh
go vet ./...
go test -race ./...
```

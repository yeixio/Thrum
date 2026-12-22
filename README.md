<div align="center">

# Thrum

**Hear the health of your Kubernetes cluster.**

Thrum turns cluster telemetry into a continuous, procedurally generated ambient soundscape.<br>
Healthy sounds peaceful. Trouble sounds like trouble. You never have to look at a dashboard to notice.

[![CI](https://github.com/yeixio/Thrum/actions/workflows/ci.yml/badge.svg)](https://github.com/yeixio/Thrum/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)
[![PRs welcome](https://img.shields.io/badge/PRs-welcome-brightgreen.svg)](CONTRIBUTING.md)
[![Good first issues](https://img.shields.io/github/issues/yeixio/Thrum/good%20first%20issue?label=good%20first%20issues&color=7057ff)](https://github.com/yeixio/Thrum/issues?q=is%3Aissue+is%3Aopen+label%3A%22good+first+issue%22)

[Try it](#try-it) · [How it sounds](#how-it-sounds) · [Architecture](#architecture) · [Roadmap](#roadmap) · [Contributing](#contributing)

<img src="docs/images/simulator.png" alt="The Thrum sound engine simulator: a health meter reading 63, a health history graph, scenario buttons, sliders for load and conditions, event triggers and listening controls" width="720">

</div>

## Why Thrum?

Dashboards need your eyes. Alerts need a threshold someone guessed months ago. Neither tells you how your cluster *feels* right now.

Thrum is a background sense. Leave it playing while you work and you'll learn what normal sounds like. When pods start crash-looping, a node drops out or memory runs short, the soundscape shifts. You notice the way you'd notice a fan spinning up or rain getting heavier: without being interrupted.

> [!NOTE]
> **Thrum is in early development.** The sound engine, a read-only Kubernetes collector and a desktop app all work today. Signed installers and richer observability are next. Now is a great time to get involved and shape how it turns out.

## Principles

- **Never an alarm clock.** Trouble should be recognizable without being punishing. Dissonance has a ceiling, and everything fades rather than jumps.
- **Busy is not unhealthy.** Load changes the energy and texture of the sound. Only real problems add tension.
- **Health is independent of sound.** A health engine produces a normalized state. The sound engine only renders it.
- **Read-only.** Thrum will never need permission to change anything in a cluster.
- **The sound has to be good.** Everything is synthesized procedurally. There are no samples.

## Try it

You need [Node.js](https://nodejs.org/) 20 or newer.

```sh
git clone https://github.com/yeixio/Thrum.git
cd Thrum
npm install
npm run dev
```

Open the printed URL, press **Start sound**, and click through the scenarios. Try **Busy but healthy** next to **Quiet but failing**: the first has more energy, the second is calmer but clearly wrong.

Headphones help. Keep the volume low, the way you'd run it all day.

### Hear a real cluster

With [Go](https://go.dev/) 1.26 or newer and a kubeconfig, start the collector in a second terminal:

```sh
cd collector
go run ./cmd/thrum-collector
```

Then press **Connect a cluster** in the app. You can connect several collectors, one per cluster. The collector only ever reads from your cluster, and serves on localhost only by default. See [collector/README.md](collector/README.md) for options, the health model, and a fake cluster you can use if you don't have one handy.

### Run the desktop app

The desktop app bundles the collector, lists your kubeconfig contexts in a picker (connect as many as you want to hear), and keeps playing from the system tray when you close the window. The tray shows the health score of the least healthy cluster.

You need Node.js, Go and [Rust](https://rustup.rs/), plus the [Tauri system libraries](https://tauri.app/start/prerequisites/) on Linux.

```sh
npm install
npm run desktop          # development
npm run desktop:build    # installers for your platform
```

## How it sounds

Four layers are mixed into one output:

| Layer | What it is | Driven by |
|---|---|---|
| **Base** | Continuous noise in the profile you choose: white, pink, brown, blue, ocean, wind, rain or drone | Your preference, shaped by CPU and memory |
| **Workload** | A brighter band of noise with a gentle pulse | CPU, network, disk |
| **Anomaly** | Tonal voices: consonant when healthy, dissonant when not | Conditions and overall health |
| **Events** | Short signatures, rate limited | Restarts, deployments, scaling, failures |

Each signal has its own voice:

| Signal | What you hear |
|---|---|
| CPU | Intensity |
| Memory | The filter closes in. Near the limit, the sound saturates |
| Network | Pulse rate of the workload layer |
| Disk I/O | Grain and crackle |
| Pending pods | Slow beating against the home pitch |
| CrashLoopBackOff | A minor second |
| Failed workloads | A tritone |
| Node NotReady | The whole tonal center drops and darkens |
| API server latency | Pitch and filter drift |
| Critical health | Slow interruptions in the base layer |
| Unusual behavior (anomaly) | Pitch and filter drift, faint beating. No dissonance |

State changes are smoothed with hysteresis and separate attack and decay times, so a brief spike barely registers and recovery settles slowly.

### Several clusters at once

Connect as many clusters as you like. Each one gets its own sound identity: a home pitch (the pitches are a fifth, a third or an octave apart, so healthy clusters sound like one chord) and a noise profile of its own, which you can change. A cluster in trouble pulls its own voice out of tune, so you can tell which one it is without looking. Every cluster has a level, a mute and a solo, and the tray shows whichever cluster is least healthy.

### What was that?

When something sounds wrong, look at **What's wrong** in the app. It names the nodes, pods and deployments behind the sound, says why in the cluster's own words, and how long it has lasted. Under it is what went wrong earlier, for when you only wonder about a sound an hour later. The collector remembers the last 6 hours, from when it started.

### Your own profiles

If none of the eight profiles suits you, make your own under **Your profiles** in the app: mix the noise colors, set brightness, swell and drift, and hear the change as you go. Profiles can be exported and shared as a file, and that file can also replace the event sounds. See [docs/custom-profiles.md](docs/custom-profiles.md).

## Architecture

```mermaid
flowchart LR
    K[Kubernetes API] --> C[Collector<br><i>Go, client-go</i>]
    P[Prometheus] -.-> C
    C --> H[Health engine]
    H -- "ClusterState<br>(health, load, conditions, events)" --> S[Sound engine<br><i>TypeScript, Web Audio</i>]
    S --> O((Speakers))
    Sim[Simulator] -- ClusterState --> S
```

The contract between health and sound is a single normalized `ClusterState`: an overall health score from 0 to 100, load values from 0 to 1, condition severities from 0 to 1, and discrete events. Anything that can produce that shape can drive the sound: the collector, the simulator or a unit test.

```
engine/        Sound engine (TypeScript, Web Audio). No UI, no Kubernetes.
app/           The UI: simulator, live cluster mode, and the Tauri desktop shell (app/src-tauri).
collector/     Go service that reads cluster state (client-go) and scores health.
deploy/        Read-only RBAC for the collector. A Helm chart is planned.
```

## Roadmap

- [x] **Phase 1: Sound engine.** Procedural noise, layered mixing, smooth transitions between states, simulator UI.
- [x] **Phase 2: Kubernetes integration.** Read kubeconfig, collect telemetry with client-go, build the health model, drive the engine live.
- [x] **Phase 3: Desktop experience.** Tauri app, system tray, cluster selection, health visuals.
- [x] **Phase 4: Advanced observability.** Prometheus metrics, multiple clusters each with their own sound identity, anomaly detection, custom profiles.

Have an idea that isn't here? [Start a discussion or open a feature request](https://github.com/yeixio/Thrum/issues/new/choose).

## Contributing

Contributions of every size are welcome: code, sound design, docs, bug reports and ideas.

- New here? Pick a [good first issue](https://github.com/yeixio/Thrum/issues?q=is%3Aissue+is%3Aopen+label%3A%22good+first+issue%22).
- Read [CONTRIBUTING.md](CONTRIBUTING.md) for setup, workflow and conventions.
- Please follow our [Code of Conduct](CODE_OF_CONDUCT.md).
- Found a security problem? See [SECURITY.md](SECURITY.md) and report it privately.

### Development

```sh
npm test            # engine and app unit tests
npm run typecheck   # type check engine and app
npm run build       # production build of the app

cd collector
go vet ./...
go test -race ./... # collector tests
```

## License

Thrum is released under the [MIT License](LICENSE).

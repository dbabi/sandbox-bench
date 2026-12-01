<p align="center">
<img src="mascot/pip-happy.png" alt="Pip, the sandbox-bench mascot: a gold stopwatch with feet, standing in a sandbox" width="128">
</p>

# sandbox-bench

> [!NOTE]
> **Pre-release.** There is no release yet, and every number so far comes from one Apple M5 Pro, inside a Lima VM with nested virtualization. **Compare ratios, not absolute times** ([Caveats](docs/RESULTS.md#caveats)).

A reproducible benchmark of sandbox cold start and density, for runc, crun, gVisor, Firecracker and a full VM, driven by one harness and judged by one definition of ready.

[Results](docs/RESULTS.md) · [Architecture](docs/design/ARCHITECTURE.md) · [Plan](docs/design/PLAN.md) · [Roadmap](#roadmap) · [Decisions](DECISIONS.md) · [Runs](results/README.md)

## What is sandbox-bench

sandbox-bench measures what a sandbox costs before it does any work:

- **Time to a usable sandbox:** to the first `exec`, and to a Python or Node REPL that has answered a probe. Warm, cold, and 10 at once.
- **Memory per idle sandbox,** four ways, because any one view misleads.
- **Snapshot restore against cold boot** for Firecracker, and the cost of Docker's default seccomp profile per syscall.

It drives each runtime through its own CLI or API, with no Docker, containerd or shim in the path. Every run keeps its raw data and its exact commands. Since [#34](https://github.com/dbabi/sandbox-bench/issues/34), each also records the commit that made it.

From [`2026-11-29-m5-nested`](results/2026-11-29-m5-nested/report.md), p50 in ms and MiB:

| runtime | Python REPL ready | vs runc | idle memory per sandbox |
|---|---|---|---|
| crun 1.14 | 91.6 | 0.83× | 11.2 |
| runc 1.3.4 | 110 | 1.00× | 11.3 |
| runsc, systrap | 226 | 2.05× | 20.6 |
| Firecracker 1.18, snapshot restore | 150 | 1.36× | 1.8 |
| Firecracker 1.18, cold boot | 3,648 | 33.2× | 48.1 |

The memory column is the drop in MemAvailable per sandbox. [docs/RESULTS.md](docs/RESULTS.md) has every table with p99, and each run's `report.md` adds p95 and every phase.

## Status

**Works today**, in a Lima VM on an Apple silicon Mac:

- `sbbench` times each startup phase for runc, crun, runsc on both platforms, Firecracker boot, restore and vsock, and a full VM, and reports p50, p95 and p99.
- It measures memory per idle sandbox four ways, with and without KSM, and the cost per syscall of Docker's seccomp profile.
- Provisioning checks the gVisor, Firecracker and guest files it downloads against pinned checksums, and each image against its digest ([safety checks](results/2026-12-01-m5-safety-checks/)). Each run records its commands and its host, and its commit since [#34](https://github.com/dbabi/sandbox-bench/issues/34).
- A run survives a dead VM: it restarts the VM and resumes block by block, and nothing is counted twice. That was shown once, in [`resume-quick`](results/2026-11-30-m5-nested-resume-quick/), which was stopped by hand after 3 VM deaths in 75 s.
- CI runs the unit and root-only integration tests on amd64 and arm64, and a weekly container benchmark.

**Not yet:**

- Any machine but one Apple M5 Pro in a nested VM. Bare-metal x86 runs are milestone 3 ([#12](https://github.com/dbabi/sandbox-bench/issues/12)).
- An install on a Linux host. Provisioning runs only inside the Lima VM today ([#90](https://github.com/dbabi/sandbox-bench/issues/90)).
- A release ([#100](https://github.com/dbabi/sandbox-bench/issues/100)).
- The full matrix at one commit. The VM on this Mac dies during bursts of nested KVM starts ([#40](https://github.com/dbabi/sandbox-bench/issues/40), [#32](https://github.com/dbabi/sandbox-bench/issues/32)).
- Kata Containers and the Firecracker jailer ([#15](https://github.com/dbabi/sandbox-bench/issues/15), [#30](https://github.com/dbabi/sandbox-bench/issues/30)).

[PLAN.md](docs/design/PLAN.md#where-we-are-2026-12-01) lists what is built, with its evidence.

## Why

Agent sandboxes start constantly and mostly sit idle, so two numbers decide what they cost: the time to a usable sandbox, and the memory per idle one. Published numbers come from different harnesses, through different daemons, each with its own "started":

- **gVisor's benchmarks** time runsc against runc through Docker, so the daemon's cost is in every number.
- **Firecracker's performance tests** cover Firecracker alone, timed to the guest's boot marker.
- **Kata's metrics** time Kata through containerd and Docker, and the repo is archived.
- **One-off studies** compare two runtimes once, on one machine, and can't be rerun.

sandbox-bench uses one readiness definition across containers, gVisor, microVM boot and restore, and a full VM. It has no daemon in the path, shows four memory views side by side, and ships the raw data and exact commands with every number. [ARCHITECTURE.md](docs/design/ARCHITECTURE.md#1-system-context) has the links.

## Quickstart

The goal is a first report in 5 minutes on a clean machine. That path is milestone 2, and it is not timed yet ([#92](https://github.com/dbabi/sandbox-bench/issues/92) for Linux, [#93](https://github.com/dbabi/sandbox-bench/issues/93) for the Mac). Today the quickstart runs on an Apple silicon Mac with an M3 or later and macOS 15 or later, for nested virtualization, with Lima and Go 1.26.11. The VM takes 4 vCPUs and 6 GiB.

1. Create the VM, on the Mac. The checkout is mounted read-only at `/bench`, and only `results/` is writable.

   ```sh
   hack/vm.sh
   ```

2. Build the binaries, on the Mac. `env.json` records the commit.

   ```sh
   GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -ldflags "-X main.commit=$(git describe --always --dirty)" -o bin/sbbench-linux-arm64 ./cmd/sbbench
   GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -buildvcs=false -o bin/sb-agent-linux-arm64 ./cmd/sb-agent
   GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -buildvcs=false -o bin/sb-getppid-linux-arm64 ./cmd/sb-getppid
   ```

3. Provision the VM. It installs gVisor, Firecracker, the guest kernel and rootfs at pinned checksums. It pulls both images by digest, and holds runc and crun at pinned apt versions.

   ```sh
   limactl shell sandbox-bench -- sudo /bench/hack/provision.sh
   ```

4. Get a first report: 10 Python starts each under runc and crun.

   ```sh
   limactl shell sandbox-bench -- sudo /bench/bin/sbbench-linux-arm64 run -runtime runc -workload python -n 10 -out /tmp/first.jsonl
   limactl shell sandbox-bench -- sudo /bench/bin/sbbench-linux-arm64 run -runtime crun -workload python -n 10 -out /tmp/first.jsonl
   limactl shell sandbox-bench -- /bench/bin/sbbench-linux-arm64 report /tmp/first.jsonl
   ```

**The full matrix:** `bench.sh` alone took 56 min in [`2026-11-29-m5-nested`](results/2026-11-29-m5-nested/commands.txt), from its first line to its finished line, and the flame graphs and the Lima baseline come after it. Keep the Mac on AC power with the lid open, and use a new run name. Only one measuring run may use the VM at a time: `bench.sh` and `flame.sh` hold a lock in it.

```sh
mkdir -p results/my-run && hack/hostload.sh results/my-run/hostload.txt &     # on the Mac: load, free memory and other VMs every 15 s; keeps the Mac awake
hack/bench-resume.sh my-run                                                   # on the Mac: bench.sh in the VM, restarted and resumed if the VM dies
limactl shell sandbox-bench -- sudo /bench/hack/flame.sh my-run               # flame graphs, after the timed runs
hack/lima-baseline.sh my-run                                                  # on the Mac; restarts the VM five times
```

**`lima-baseline.sh` stops and restarts the bench VM five times.** `bench.sh` refuses a run name that already has results, so two runs never merge.

## Features

### Built

| Feature | What it does | Evidence |
|---|---|---|
| Startup timing | `sbbench run` times create, start, exec or ready for each start, one at a time or in bursts, warm or cold. A timeout counts as slower than every finished start. | [`2026-11-29-m5-nested`](results/2026-11-29-m5-nested/report.md) |
| Density | `sbbench density` starts idle sandboxes up to a count or a memory floor, and reports four memory views and a fit estimate. `-ksm` adds KSM page merging. | [`2026-11-29-m5-nested`](results/2026-11-29-m5-nested/report.md), [`ksm`](results/2026-11-30-m5-nested-ksm/report.md) |
| Snapshot restore | Firecracker restore from a file mapping or through userfaultfd, timed to the same ready point as a boot | [`uffd-2`](results/2026-11-30-m5-nested-uffd-2/report.md) |
| vsock guests | A guest agent over vsock, and guests with no serial console | [`vsock`](results/2026-11-30-m5-nested-vsock/report.md) |
| Seccomp cost | `-seccomp default` with Docker's profile; `getppid` and `personality` loops for the cost per call; `sbbench filter` for each filter's size and path | [`seccomp-path`](results/2026-12-01-m5-nested-seccomp-path/report.md) |
| Flame graphs | On-CPU from perf and off-CPU from bpftrace, 20 Python starts per runtime | [`flame/`](results/2026-11-29-m5-nested/flame/), [`offcpu`](results/2026-11-30-m5-nested-offcpu/flame/) |
| Pinned provisioning | Downloads checked against pinned checksums, images by digest, runc and crun at pinned apt versions, each step redone until stamped | [safety checks](results/2026-12-01-m5-safety-checks/tests.txt) |
| Run provenance | Each run keeps its commands and host, and its commit since [#34](https://github.com/dbabi/sandbox-bench/issues/34). Most also keep sha256 lines of what they ran. CI refuses edits to committed runs, and checks each run's finished line and report. | [`results/README.md`](results/README.md), [tests-3.txt](results/2026-12-01-m5-safety-checks/tests-3.txt) |
| Resume after a VM death | `bench-resume.sh` restarts the VM, and `bench.sh` skips the blocks that finished | [`resume-quick`](results/2026-11-30-m5-nested-resume-quick/) |
| One run at a time | A lock in the VM, and a Mac kept awake with its load logged | [safety checks](results/2026-12-01-m5-safety-checks/lock-bench.sh.txt) |

### Designed, not built

| Feature | Plan | Issue |
|---|---|---|
| Linux hosts | amd64 pins, and provisioning on any Linux host without Lima | [#90](https://github.com/dbabi/sandbox-bench/issues/90) |
| `sbbench doctor` | Name each missing prerequisite before a run | [#91](https://github.com/dbabi/sandbox-bench/issues/91) |
| A 5-minute quickstart | Timed in CI on clean runners, and once on a Mac | [#92](https://github.com/dbabi/sandbox-bench/issues/92), [#93](https://github.com/dbabi/sandbox-bench/issues/93) |
| Releases | Reproducible builds for amd64 and arm64, then a signed release | [#94](https://github.com/dbabi/sandbox-bench/issues/94), [#100](https://github.com/dbabi/sandbox-bench/issues/100) |
| A results schema | A versioned schema for each record kind, and `sbbench validate` | [#95](https://github.com/dbabi/sandbox-bench/issues/95) |
| `sbbench compare` | Two runs side by side, with bootstrap intervals | [#96](https://github.com/dbabi/sandbox-bench/issues/96) |
| Outside results | A documented way to add a run from another machine | [#98](https://github.com/dbabi/sandbox-bench/issues/98) |
| More runtimes | Kata through containerd, Firecracker under the jailer, and the KVM rows in CI | [#15](https://github.com/dbabi/sandbox-bench/issues/15), [#30](https://github.com/dbabi/sandbox-bench/issues/30), [#64](https://github.com/dbabi/sandbox-bench/issues/64) |

## Architecture

```text
 macOS host ── limactl, SSH on 127.0.0.1:18110 ──► Lima VM (vz, nested virtualization)
                                                    /bench: the checkout, read-only
                                                    /bench/results: the only writable path
   hack/bench.sh ─► sbbench ─► runc | crun | runsc ─► container, empty network namespace
                           └─► firecracker, API on a Unix socket ─► KVM guest: sb-init, sb-agent
   each run ─► results/<run>/: latency.jsonl, density.jsonl, env.json, commands.txt, report.md
```

`sbbench` is one Go binary with one dependency, `golang.org/x/sys`. Its drivers talk to each runtime directly: the OCI CLI for runc, crun and runsc, Firecracker's API socket, and `limactl`. [ARCHITECTURE.md](docs/design/ARCHITECTURE.md) has the components, their interfaces, each subsystem's decisions and evidence, and the failure modes.

## Security model

sandbox-bench runs trusted, pinned workloads as root, to measure runtimes. It protects the host it runs on, the integrity of its published numbers, and the owner's privacy in them. It does not test whether a runtime contains hostile code.

| Rule | Status | Evidence |
|---|---|---|
| The gVisor, Firecracker and guest files that provisioning downloads match pinned checksums, and each image its digest. A mismatch stops provisioning before it installs that file. | Built and tested | [tests.txt](results/2026-12-01-m5-safety-checks/tests.txt) |
| On the Mac, every sandbox and every root step runs in the VM, with the checkout read-only. No guest port is forwarded: only Lima's SSH listens, on 127.0.0.1:18110. | Built and tested | [tests.txt](results/2026-12-01-m5-safety-checks/tests.txt), [vm-start.txt](results/2026-12-01-m5-safety-checks/vm-start.txt) |
| Container and Firecracker sandboxes have no network: an empty network namespace, or no network device. The full-VM baseline has Lima's user-mode network. | Built and tested | [tests-2.txt](results/2026-12-01-m5-safety-checks/tests-2.txt), [guest-netdev.txt](results/2026-12-01-m5-safety-checks/guest-netdev.txt) |
| Published results hold no host machine's hostname, and no home directory or private string that the lint knows. Older runs name only the VM. | Built and tested | [tests.txt](results/2026-12-01-m5-safety-checks/tests.txt) |
| Committed runs only grow, and each report matches its data. | Built and tested | [tests.txt](results/2026-12-01-m5-safety-checks/tests.txt), [tests-3.txt](results/2026-12-01-m5-safety-checks/tests-3.txt) |
| One measuring run at a time. | Built and tested | [lock-bench.sh.txt](results/2026-12-01-m5-safety-checks/lock-bench.sh.txt) |
| Releases are signed. | Designed ([#100](https://github.com/dbabi/sandbox-bench/issues/100)) | – |

Known limits:

- On a Linux host, once that mode exists ([#90](https://github.com/dbabi/sandbox-bench/issues/90)), the harness runs as root on the host itself, with no VM around it.
- Some inputs have no checksum. runc and crun are pinned by apt version, and FlameGraph by commit. The other apt packages, such as skopeo and bpftrace, and the Lima base image are not pinned.
- A pinned upstream release that was bad when it was pinned passes its checksum.
- On the Mac, the Lima baseline and the `hack/` scripts that drive the VM run as the user. The VM can write `results/`. So root in it could change a run's script there, such as `run.sh`, before the Mac runs it again. It could also add a Go test file there, which `go test -race ./...` in `hack/check.sh` builds and runs on the Mac ([#103](https://github.com/dbabi/sandbox-bench/issues/103)).
- `bench-resume.sh` starts the VM without checking that it exists. On a Mac without it, Lima would create one from its default template, which mounts the home directory ([#102](https://github.com/dbabi/sandbox-bench/issues/102)). Run `hack/vm.sh` first.
- Runs and releases are not signed yet, so a forged run can't be told apart.
- On the Mac, the VM rests on Apple's Hypervisor.framework, which crashes under nested KVM load ([#32](https://github.com/dbabi/sandbox-bench/issues/32)).

[ARCHITECTURE.md, section 13](docs/design/ARCHITECTURE.md#13-security-model) has the threats in full. To report a vulnerability, see [SECURITY.md](SECURITY.md).

## Roadmap

sandbox-bench is built in milestones, in this order. Each one ends with a gate that must pass before the next one starts. The gates are on the [GitHub milestones](https://github.com/dbabi/sandbox-bench/milestones) and in [PLAN.md](docs/design/PLAN.md#milestones-each-gate-must-pass-before-the-next-milestone-starts).

1. **Harness and nested-M5 results: in progress.** The harness, the drivers and the nested runs are built. Left: the full matrix at one commit, blocked by the VM crash ([#40](https://github.com/dbabi/sandbox-bench/issues/40), [#32](https://github.com/dbabi/sandbox-bench/issues/32)), and the userfaultfd and KSM rows that depend on it ([#17](https://github.com/dbabi/sandbox-bench/issues/17), [#18](https://github.com/dbabi/sandbox-bench/issues/18)). Also `bench-resume.sh`'s instance check ([#102](https://github.com/dbabi/sandbox-bench/issues/102)).
2. **Install and run anywhere: next.** Linux hosts on amd64 and arm64, `sbbench doctor`, a quickstart timed at 5 minutes on a clean runner, release builds, and Mac scripts out of `results/` ([#90](https://github.com/dbabi/sandbox-bench/issues/90)–[#94](https://github.com/dbabi/sandbox-bench/issues/94), [#64](https://github.com/dbabi/sandbox-bench/issues/64), [#103](https://github.com/dbabi/sandbox-bench/issues/103)).
3. **Bare metal and more runtimes: planned.** The full matrix on a bare-metal x86 PC, with Kata and the Firecracker jailer ([#12](https://github.com/dbabi/sandbox-bench/issues/12), [#15](https://github.com/dbabi/sandbox-bench/issues/15), [#30](https://github.com/dbabi/sandbox-bench/issues/30), [#41](https://github.com/dbabi/sandbox-bench/issues/41), [#83](https://github.com/dbabi/sandbox-bench/issues/83)).
4. **Results others can compare and trust: planned.** A results schema, `sbbench compare` with intervals, a repeatability check, outside runs, and the open questions about nested costs and the critical path ([#95](https://github.com/dbabi/sandbox-bench/issues/95)–[#98](https://github.com/dbabi/sandbox-bench/issues/98), [#13](https://github.com/dbabi/sandbox-bench/issues/13), [#50](https://github.com/dbabi/sandbox-bench/issues/50)).
5. **Benchmark and first release: planned.** The release runs on both machines, an outside review, and the signed first release ([#104](https://github.com/dbabi/sandbox-bench/issues/104), [#99](https://github.com/dbabi/sandbox-bench/issues/99), [#100](https://github.com/dbabi/sandbox-bench/issues/100), [#47](https://github.com/dbabi/sandbox-bench/issues/47)).

## Contributing

Every change starts with an issue and lands through a pull request. The rules, including the check that each changed path needs before merge, are in [AGENTS.md](AGENTS.md). Docs follow [docs/STYLE.md](docs/STYLE.md).

```sh
hack/check.sh    # gofmt, go vet (host and linux), go test -race, shellcheck, docs-lint
```

The integration test starts every runtime for real. It needs root, in the provisioned VM:

```sh
GOOS=linux GOARCH=arm64 go test -c -o bin/sandbox.test ./internal/sandbox    # on the Mac
sudo flock -n /run/sandbox-bench.lock env SANDBOX_BENCH_INTEGRATION=1 /bench/bin/sandbox.test -test.run Integration -test.v   # in the VM; refused while a run holds it
```

Single experiments, in the VM as root:

```sh
sbbench run -runtime runsc -workload python -n 100 -cold -out r.jsonl
sbbench density -runtime crun -workload python -max 150 -out d.jsonl
sbbench report -baseline runc r.jsonl d.jsonl
```

A run from another machine will land through its own pull request once [#98](https://github.com/dbabi/sandbox-bench/issues/98) documents the path. Report security problems privately, as [SECURITY.md](SECURITY.md) describes. Pip, the mascot, has its own page: [mascot/README.md](mascot/README.md).

| path | what |
|---|---|
| `cmd/sbbench/` | CLI: `run`, `density`, `snapshot`, `report`, `env`, `guest-exec`, `filter` |
| `cmd/sb-agent/` | the Firecracker guest agent: commands and a REPL over vsock |
| `cmd/sb-getppid/` | the `getppid` and `personality` workloads' static init: a tight syscall loop |
| `internal/sandbox/` | runtime drivers: OCI CLI, Firecracker API, Lima |
| `internal/bench/` | latency and density loops, JSONL records |
| `internal/procmem/` | `smaps_rollup`, meminfo and cgroup readers |
| `internal/report/` | Markdown tables from JSONL |
| `internal/oci/` | minimal OCI bundle writer, and Docker's default seccomp profile |
| `internal/stats/` | nearest-rank percentiles |
| `hack/` | provision, bench, bench-resume, flame, nested-probe, kvm-exits, l2-variance, lima-baseline, hostload, ci-bench, ci-integration, results-diff, vm, check, docs-lint |
| `vm/` | Lima template and the Firecracker guest init |
| `docs/` | [RESULTS.md](docs/RESULTS.md), [design/](docs/design/ARCHITECTURE.md), [STYLE.md](docs/STYLE.md) |
| `results/<run>/` | raw JSONL, `commands.txt`, `env.json`, `report.md`, flame graphs |

## License

Apache-2.0. See [LICENSE](LICENSE).

# sandbox-bench: Architecture

**Status:** describes `main` at `02fd292` (2026-12-01). The order of work and its gates are in [PLAN.md](PLAN.md). Each decision has its full reason in [DECISIONS.md](../../DECISIONS.md), cited here as "D" and its number.

**Scope:** the first release (v1) is a benchmark that other people install on their own machine, run, and compare. Today it runs in one place: a Lima VM with nested virtualization on an Apple M5 Pro. The sections below say which parts are built, and which are designed and not built.

## 0. Principles

1. **Measured, not claimed.** Every number in a doc links to a run under `results/`. That run's `commands.txt` holds the command that made it, and its `env.json` or `commands.txt` the commit, where one was recorded (D20, D29).
2. **The runtime's own cost.** Each runtime runs through its own CLI or API. No containerd, shim or Docker sits in the path (D1).
3. **One sandbox shape, one definition of ready.** Every sandbox gets the same rootfs, mounts, network and limits. It is ready when a REPL has answered a probe, or when one `exec` has run (D2, D3, D8).
4. **Fair comparisons.** Runtimes take turns in interleaved blocks. A ratio takes both its numbers from one run. A start that times out counts as slower than every finished one (D9, D12, D22).
5. **Pinned inputs.** The gVisor, Firecracker and guest files that provisioning downloads are checked against pinned checksums, and images are pulled by digest. runc and crun are held at pinned apt versions. `go.mod` requires Go 1.26.11 or later, CI builds with 1.26.11, and `env.json` records the version. Since #34, each run records the commit its binary came from (D24, D29).
6. **Runs are evidence.** A run counts only if its log ends with a clean finished line. Committed runs only grow, and each `report.md` must match its raw data (#39).
7. **Nothing private leaves the host.** Records leave out the hostname and the home directory. Every committed result file is checked for private strings (#33, D23).
8. **Caveats once, beside the numbers.** Nested virtualization, a shared host and a missing measurement are stated where they change a number's meaning.

## 1. System context

**Who uses it, and for what:**

- **People who pick a sandbox for untrusted code**, such as AI agent platforms, code interpreters and CI. They need the time to a usable sandbox and the memory per idle sandbox, on their own hardware.
- **Runtime developers**, to compare a change with the other runtimes under one harness.
- **Researchers**, to compare isolation mechanisms with the raw data in hand.

**What they use today instead:**

- **gVisor's benchmarks** ([`test/benchmarks/base`](https://github.com/google/gvisor/tree/master/test/benchmarks/base)) time runsc against runc through Docker. They include the daemon's cost and cover OCI runtimes only.
- **Firecracker's performance tests** ([`tests/integration_tests/performance`](https://github.com/firecracker-microvm/firecracker/tree/main/tests/integration_tests/performance)) cover Firecracker alone, on bare-metal CI hosts, timed to the guest's boot marker.
- **Kata Containers' metrics** ([kata-containers/tests `metrics/`](https://github.com/kata-containers/tests/tree/main/metrics), archived) time Kata through containerd and Docker.
- **One-off studies**, such as "Blending Containers and Virtual Machines" (Anjali et al., VEE 2020), which can't be rerun.
- **`time docker run` and vendors' published figures**, each with its own definition of "started".

```text
 macOS host (Apple silicon, M3 or later)            Linux host, amd64 or arm64 (designed, #90)
   hack/vm.sh, hostload.sh, lima-baseline.sh          provision.sh and bench.sh as root,
   │ limactl; SSH only on 127.0.0.1:18110               from a clone
   ▼
 Lima VM: vz, nested virtualization, 4 vCPUs, 6 GiB
   /bench = the checkout, read-only; /bench/results is the only writable path
   hack/bench.sh ─► sbbench ─► runc | crun | runsc ─► container: empty network namespace
                           └─► firecracker (API on a Unix socket) ─► KVM guest: sb-init, sb-agent
   results/<run>/: latency.jsonl, density.jsonl, env.json, commands.txt, report.md
```

## 2. Components and interfaces

### 2.1 `sbbench`

The harness is one Go binary, [`cmd/sbbench`](../../cmd/sbbench). Its only dependency outside the standard library is `golang.org/x/sys`.

| Subcommand | What it does | What it writes |
|---|---|---|
| `run` | Starts sandboxes one at a time or in bursts, warm or cold, and times each phase | one `start` record per start |
| `density` | Starts idle sandboxes until a count or a memory floor, then measures them | a `density_step` record per sandbox and one `density` summary, plus a KSM summary with `-ksm` |
| `snapshot` | Boots a Firecracker Python REPL and snapshots it | the snapshot files |
| `report` | Turns records into Markdown tables | `report.md` |
| `env` | Records versions and host facts, with no hostname | `env.json` |
| `guest-exec` | Runs one command in a fresh vsock guest | the command's output and exit status |
| `filter` | Reads a sandbox's seccomp filters and each loop call's path through them | one `seccomp_filter` record |

The common flags pick the runtime (`runc`, `crun`, `runsc`, `runsc-kvm`, `firecracker`, `firecracker-restore`, `firecracker-restore-uffd`, `firecracker-vsock`, `firecracker-vsock-noserial`, `lima`), the workload (`exec`, `python`, `node`, `syscalls`, `getppid`, `personality`), the timeout and an optional seccomp profile.

### 2.2 Runtime drivers

[`internal/sandbox`](../../internal/sandbox) defines two interfaces. A `Runtime` has a name, and `Start(ctx, id, workload, timer)` returns a ready `Sandbox`. A `Sandbox` reports its host PIDs and cgroup, and has `Stop`.

| Driver | Talks to the runtime through | Phases |
|---|---|---|
| OCI: runc, crun, runsc | the runtime's CLI and a bundle that [`internal/oci`](../../internal/oci) writes: `create`, `start`, `exec`, then `kill KILL`, a wait and `delete` | create, start, exec or ready |
| Firecracker | the VMM's API on a Unix socket: boot source, drives, machine config, an optional vsock device, then `InstanceStart`; or `PUT /snapshot/load` with a `File` or `Uffd` memory backend | spawn, configure, start, booted, exec or ready; for a restore, spawn, restore, ready |
| Lima | `limactl list`, `start`, `shell … true` and `stop`, from the Mac | start, exec |

### 2.3 Programs inside the sandbox

- [`vm/sb-init`](../../vm/sb-init) is the Firecracker guest's init. The kernel argument `sb.workload=` picks `/bin/echo SB_READY` for `exec` or the Python REPL on the console. `sb.agent=vsock` makes it run the agent instead.
- [`cmd/sb-agent`](../../cmd/sb-agent) listens on vsock port 52. It runs `exec <argv>` and relays `repl <name>`, a real fork and exec in the guest.
- [`cmd/sb-getppid`](../../cmd/sb-getppid) is the init of the `getppid` and `personality` workloads, a static binary alone in its rootfs. On a probe line it makes 10,000,000 calls, then prints the marker.

### 2.4 Files and formats

| File in `results/<run>/` | Written by | Holds |
|---|---|---|
| `latency.jsonl` | `sbbench run` | `start` records: runtime, workload, cache, parallel, phase marks in ms, teardown times, errors, timeouts, page faults, the seccomp profile |
| `density.jsonl` | `sbbench density` | `density_step` and `density` records, with four memory views |
| `filter.jsonl` | `sbbench filter` | `seccomp_filter` records: sizes, each call's action and path, status lines |
| `env.json` | `sbbench env` | commit, Go version, kernel, CPU, memory, `/dev/kvm`, runtime versions, image digests |
| `commands.txt` | the run's script | every command in order, `sha256` lines, a started line, and `# finished <UTC> status=<rc>` |
| `report.md` | `sbbench report` | the tables, regenerated from the inputs that `commands.txt` names |
| `hostload.txt` | `hack/hostload.sh` on the Mac | load, free memory and the count of other VMs every 15 s, and `# gap` lines |
| `flame/` | `hack/flame.sh` | folded stacks, SVG flame graphs and top lists, with their own `commands.txt` and `env.json` |

The `start`, `density_step` and `density` records are Go structs with comments, in [`internal/bench`](../../internal/bench). The `seccomp_filter` record and the `seccomp` field on the others come from [`cmd/sbbench`](../../cmd/sbbench): `cmdFilter` writes the first, and `tagSeccomp` adds the second. No record kind has a versioned schema yet (#95).

### 2.5 Sockets, ports and locks

| Name | Where | Notes |
|---|---|---|
| Lima SSH | `127.0.0.1:18110` on the Mac | every guest port forward is ignored ([`vm/lima.yaml`](../../vm/lima.yaml)) |
| Firecracker API | `<rundir>/<runtime>/<id>.sock`, a Unix socket | one VMM per sandbox |
| Firecracker vsock | `<rundir>/<runtime>/<id>.v`, a Unix socket | hybrid vsock: `CONNECT 52` reaches `sb-agent` |
| vsock hello | `<rundir>/<runtime>/<id>.v_52`, a Unix socket | `sbbench` listens; the agent's hello says the guest is up |
| userfaultfd page server | `<rundir>/<runtime>/<id>.uffd`, a Unix socket | `sbbench` answers each guest page fault |
| Measuring lock | `/run/sandbox-bench.lock` in the VM, with `flock` | held by `bench.sh`, `flame.sh` and the integration test (D31) |

`<rundir>` is `sbbench`'s `-rundir`, `/run/sandbox-bench` by default. Nothing that the harness starts listens beyond 127.0.0.1. Its only TCP port is Lima's SSH, on 127.0.0.1:18110 ([`vm-start.txt`](../../results/2026-12-01-m5-safety-checks/vm-start.txt), lines 7 and 14).

### 2.6 Scripts

| Script | Machine | What it does |
|---|---|---|
| `hack/vm.sh` | Mac | creates and starts the Lima VM from `vm/lima.yaml` |
| `hack/provision.sh` | VM, root | installs pinned runc, crun, gVisor, Firecracker, the guest kernel and rootfs, and the images |
| `hack/bench.sh` | VM, root | the whole matrix, or a quick one, into a new run dir |
| `hack/bench-resume.sh` | Mac | runs `bench.sh` and restarts the VM after it dies, resuming block by block |
| `hack/flame.sh` | VM, root | on-CPU or off-CPU flame graphs of 20 Python starts per runtime |
| `hack/hostload.sh`, `hack/lima-baseline.sh` | Mac | host load during a run; the full-VM baseline |
| `hack/ci-bench.sh`, `hack/ci-integration.sh` | GitHub runner | the container benchmark and the root-only integration tests |
| `hack/check.sh`, `hack/docs-lint.sh`, `hack/results-diff.sh` | anywhere | the local gate, the docs and results lint, and the committed-runs check |

### 2.7 CI

`ci.yml` runs on every push to main, every pull request, and every Tuesday. It runs the unit tests with the race detector on amd64 and arm64 runners, and fails on a test skip that `hack/testdata/ci-skips.txt` does not list (#44). It runs the dead-VMM integration test as root on both (#48), and lint: gofmt, vet, staticcheck, shellcheck, docs-lint, govulncheck and `results-diff`. `bench.yml` runs the integration test for runc, crun and runsc as root, then the container benchmark, on the arm64 runner. It runs every Monday and on pull requests that change the code.

## 3. Timing and statistics

**Decisions.**

- A timer starts before the first runtime call, and each phase records a mark in ms from that zero (D3).
- Runtimes take turns in blocks of 10 starts, 6 when cold, and the blocks repeat in rounds. Each warm block starts with one unrecorded warmup (D9).
- p50, p95 and p99 use the nearest-rank method, so each one is a real sample (D12).
- A start past its timeout counts as slower than every finished one. `bench.sh` and `flame.sh` pass 180 s, and `sbbench`'s own default is 60 s. A percentile that falls on a timeout prints as `> T` (D16, D22).

**Evidence.** The matrix is [`2026-11-29-m5-nested`](../../results/2026-11-29-m5-nested/report.md). Block-to-block noise is large. A block of 10 starts can be off by 20 ns per call or more. So two 3-block runs, [`seccomp-cost`](../../results/2026-12-01-m5-nested-seccomp-cost/report.md) and [`seccomp-filter`](../../results/2026-12-01-m5-nested-seccomp-filter/report.md), gave 42 and 18 ns under runc, where 100 starts in [`2026-12-01-m5-nested-seccomp-path`](../../results/2026-12-01-m5-nested-seccomp-path/report.md) gave 18 ([RESULTS.md](../RESULTS.md#dockers-default-seccomp-profile)). That is why ratios come from one run, and why compare has intervals in milestone 4 (#96).

## 4. Runtime drivers

**Decisions.**

- **OCI runtimes through their CLI**, with one bundle writer for all three (D1).
- **Teardown is `kill`, a wait for the init, then `delete`**, not `delete --force`. runc's force path sleeps a fixed 100 ms, so it timed runc's code, not teardown (D25). With the change, teardown takes 4.2 ms for runc, 2.0 for crun and 4.6 for runsc, p50 ([`lane-11-10`](../../results/2026-11-30-m5-nested-lane-11-10/C-teardown-report.md)).
- **Firecracker is the bare VMM**, with the Firecracker CI guest kernel and Ubuntu rootfs, and no jailer (D7). The jailer is a planned row (#30).
- **Restore is timed to the same ready point as a boot**: the REPL answering after `PUT /snapshot/load` (D8).
- **The vsock agent and a serial-free guest** let the probe skip the serial console (D27).
- **Lima starts only an instance that `limactl list` shows `Stopped`** (D23, D30).

**Evidence.** The integration test starts every runtime and workload for real, in the VM. It passed for runc, crun and runsc in [`seccomp-cost`](../../results/2026-12-01-m5-nested-seccomp-cost/integration.txt), and for runc and crun with the `personality` loop in [`seccomp-filter`](../../results/2026-12-01-m5-nested-seccomp-filter/integration.txt).

## 5. Workloads and readiness

| Workload | Init | Ready when |
|---|---|---|
| `exec` | `sleep infinity`; in Firecracker, `sb-init` | one `exec /bin/true` ran; in Firecracker, the init forked `/bin/echo SB_READY` (D21) |
| `python`, `node` | the REPL | it printed `SB_OK` for the probe `print('SB'+'_OK')` (D3) |
| `syscalls` | the Python REPL | it ran 1,000,000 `getppid` calls, then printed `SB_OK` |
| `getppid`, `personality` | `sb-getppid` | it made 10,000,000 calls, then printed `SB_OK` (D32, D33) |

The probe spells the marker in two halves, so a terminal echo of the probe can never match it.

## 6. Memory and density

**Decisions.**

- **Four views of memory per sandbox**: the drop in MemAvailable and in MemFree, PSS and RSS summed over its processes, and cgroup `memory.current`. Each one alone misleads (D11).
- **Density drops the page cache first**, and records the cache's growth and any reclaim beside the free view (#11).
- **Processes are attributed through the cgroup and the process tree**, so runsc's helpers count wherever they live (#11).
- **The fit estimate** divides the free memory above a 20% floor by the larger of the MemAvailable drop and the mean PSS.
- **KSM is an option** (`density -ksm`), measured with KSM off and then on (#18).

**Evidence.** An idle Python REPL costs 11.3 MiB under runc, 20.6 MiB under runsc and 1.8 MiB as a restored Firecracker guest, by the MemAvailable drop ([`2026-11-29-m5-nested`](../../results/2026-11-29-m5-nested/report.md)). KSM saves little for containers ([`2026-11-30-m5-nested-ksm`](../../results/2026-11-30-m5-nested-ksm/report.md)).

## 7. Snapshots and userfaultfd

**Decisions.** A snapshot is taken after the REPL answered once (D8). The `Uffd` backend lets `sbbench` serve every guest page itself, and the records count the pages it served (#17).

**Evidence.** A restore reaches a ready Python REPL in 150 ms, against 3,648 ms for a cold boot ([`2026-11-29-m5-nested`](../../results/2026-11-29-m5-nested/report.md)). The `File` and `Uffd` backends are compared in [`2026-11-30-m5-nested-uffd-2`](../../results/2026-11-30-m5-nested-uffd-2/report.md). Bursts and density with `Uffd` are open (#17).

## 8. Seccomp

**Decisions.**

- **Seccomp is an option, not the default**, so the main rows stay comparable across runc, crun and runsc. `-seccomp default` embeds Docker's default profile, and runsc refuses it (D26).
- **Per-call cost without Python**: the p50 of ready − start with the profile, minus the same without, over 10,000,000 calls (D32).
- **Two calls**: `getppid`, which seccomp's action cache answers without running the BPF program, and `personality(0xffffffff)`, which runs it (D33).
- **The path through the filter** comes from running each filter's own program, copied out of the kernel (D34).

**Evidence.** The profile compiles to 872 BPF instructions under runc and 705 under crun. A call the cache allows costs about 18 ns more under runc and 23 ns under crun ([`seccomp-path`](../../results/2026-12-01-m5-nested-seccomp-path/report.md)). A call that runs the filter costs about 45 and 71 ns ([`seccomp-filter`](../../results/2026-12-01-m5-nested-seccomp-filter/report.md)). `personality` runs 23 instructions of runc's binary-search filter and 268 of crun's linear one.

## 9. Profiling

**Decisions.**

- **On-CPU flame graphs** come from `perf record -a -g` at 997 Hz on the software clock, because the VM has no PMU. They run after the timed matrix, so their overhead stays out of the numbers (D13).
- **Off-CPU flame graphs** come from `bpftrace` on `sched_switch`, with kernel stacks (#19).
- **KVM exits** are counted with `bpftrace` on the KVM tracepoints (D19).

**Evidence.** [`2026-11-29-m5-nested/flame/`](../../results/2026-11-29-m5-nested/flame/) and [`2026-11-30-m5-nested-offcpu/flame/`](../../results/2026-11-30-m5-nested-offcpu/flame/). The off-CPU graphs show which process waits, not which wait delays ready. The critical path is #50.

## 10. Environment: the VM, provisioning and pins

**Decisions.**

- **One Lima VM**, vz with nested virtualization, 4 vCPUs and 6 GiB. The checkout is mounted read-only, and only `results/` is writable (D5). Nested KVM works on the M5, so Firecracker and runsc's KVM platform run (D6).
- **Cold means cold in the guest**: `drop_caches` before each start. macOS still caches the VM's disk (D10).
- **Provisioning pins everything it measures**: checksums for the gVisor, Firecracker and guest files, digests for images, and exact apt versions for runc and crun. Each step builds aside and is stamped only when done, and unattended upgrades are masked (D24).
- **One measuring run at a time**, held by a lock in the VM, and the Mac kept awake while a run goes (D31).
- **A run survives a dead VM**: `bench-resume.sh` restarts it, and `bench.sh` resumes block by block (#60).

**Evidence.** The pins and the refusal of a wrong checksum pass in [`2026-12-01-m5-safety-checks`](../../results/2026-12-01-m5-safety-checks/tests.txt). A run resumed after each of three VM deaths, before it was stopped by hand, in [`2026-11-30-m5-nested-resume-quick`](../../results/2026-11-30-m5-nested-resume-quick/).

**Designed, not built:** `provision.sh` pins only arm64 builds and reads from `/bench`, so it runs only in the Lima VM. amd64 pins and a host mode without Lima are #90, and `sbbench doctor` is #91. Today a wrong guest-kernel checksum stops provisioning only after apt, gVisor and Firecracker are installed. #90 checks every download before the first install.

## 11. Results and provenance

**Decisions.**

- **Raw data stays in the repo** beside the code that made it (D20). [`results/README.md`](../../results/README.md) has one row per run, with its machine, commit and state.
- **Each binary records its commit** through `-ldflags`, with `-dirty` for uncommitted tracked changes (D29).
- **Committed runs only grow.** CI's `results-diff` fails a pull request that changes or deletes a committed run file, except a regenerated `report.md`, the index, or a file that `hack/testdata/results-allow.txt` lists with its reason (#39).
- **Each run's log ends cleanly**, or `hack/testdata/results-unfinished.txt` says why, and each `report.md` matches a fresh render of its inputs (#39).
- **Every committed result file is linted** for local paths, keys and Lima's DNS search domains (#33).

**Designed, not built:** a versioned schema and `sbbench validate` (#95), `sbbench compare` with intervals (#96), and a way to add a run from another machine (#98).

## 12. CI

Section 2.7 lists the jobs. Two decisions shape them. A test may skip in CI only if `hack/testdata/ci-skips.txt` lists it with a reason, so a missing tool shows up (#44). The account's hosted job slots are shared with another project, so a new job or cron is counted first.

**Designed, not built:** the Firecracker and runsc-kvm rows on the amd64 runner, which has `/dev/kvm` (#64), and the timed quickstart (#92).

## 13. Security model

sandbox-bench runs trusted workloads, the pinned images, as root, to measure runtimes. It protects three things: the host it runs on, the integrity of its published numbers, and the owner's privacy in them. It does not test whether the runtimes contain hostile code.

| Threat | Control | Evidence | Holds? |
|---|---|---|---|
| A changed download: runtime, kernel, rootfs or image | A pinned sha256 or sha512 for each gVisor, Firecracker and guest file that provisioning downloads, images by digest, runc and crun at held apt versions. A mismatch stops provisioning before it installs that file. | `TestProvisionPinsAreExact`, `TestProvisionRejectsWrongDownload` ([safety checks](../../results/2026-12-01-m5-safety-checks/tests.txt)) | Yes, for what was pinned. Not for the other apt packages or the Lima base image, which have no pin. Not if a release was bad when it was pinned. |
| A harness bug or a workload changes the host | On the Mac, every sandbox and every root step runs in the Lima VM. The checkout is read-only there, and only `results/` is writable. The Lima baseline and the scripts in `hack/` that drive the VM run on the Mac as the user. | `TestLimaTemplate` ([safety checks](../../results/2026-12-01-m5-safety-checks/tests.txt)) | Yes on the Mac, except for code under `results/` that the Mac runs. The VM can write it: a run's script, or a Go test file (#103). No in the planned host mode (#90), where it runs as root on the host. |
| A sandbox reaches the network | Containers get an empty network namespace, runsc runs with `--network=none`, and Firecracker guests get no network device | `TestSpecShape` ([tests-2.txt](../../results/2026-12-01-m5-safety-checks/tests-2.txt)); a live Firecracker guest lists only `lo` ([guest-netdev.txt](../../results/2026-12-01-m5-safety-checks/guest-netdev.txt)) | Yes, for containers and Firecracker guests. The full-VM baseline is the bench VM, with Lima's user-mode network. |
| A listener open to other machines | Nothing listens beyond 127.0.0.1. Firecracker's API, vsock and userfaultfd use Unix sockets. Lima's SSH binds 127.0.0.1:18110, and guest port forwards are off. | `TestLimaTemplate` ([safety checks](../../results/2026-12-01-m5-safety-checks/tests.txt)); Lima's own log ([vm-start.txt](../../results/2026-12-01-m5-safety-checks/vm-start.txt), lines 7 and 14) | Yes. |
| Private data in published results | `env.json` leaves out the hostname, and the one older run that has it names only the VM. Errors show the home directory as `~`. docs-lint checks every committed result file. | `TestEnvLeavesOutHostname`, `TestUnhome`, `TestDocsLintResults` ([safety checks](../../results/2026-12-01-m5-safety-checks/tests.txt)) | For the patterns the lint knows. A new kind of private string can pass. |
| Edited or forged results | `results-diff` refuses edits to committed runs; each log must end cleanly; each `report.md` must match its data | `TestResultsDiff` ([safety checks](../../results/2026-12-01-m5-safety-checks/tests.txt)); `TestRunsFinished` and `TestReportsCurrent` ([tests-3.txt](../../results/2026-12-01-m5-safety-checks/tests-3.txt)), and in CI | Against edits in a pull request. Not against a forged run: runs and releases are not signed yet (#100). |
| Two runs measure each other | The measuring lock in the VM | `TestMeasuringLock`, and live in the VM ([lock-bench.sh.txt](../../results/2026-12-01-m5-safety-checks/lock-bench.sh.txt)) | For `bench.sh`, `flame.sh` and the integration test. Not for `sbbench` run by hand. |
| A Lima command creates or reuses the wrong VM | The `sbbench` Lima driver and `lima-baseline.sh` start only an instance that exists. The driver times only one that is `Stopped`. | `TestLimaRefusesMissingInstance`, `TestLimaTimesOnlyAStoppedVM` ([safety checks](../../results/2026-12-01-m5-safety-checks/tests.txt)); `TestLimaBaseline` for `lima-baseline.sh` ([tests-4.txt](../../results/2026-12-01-m5-safety-checks/tests-4.txt)) | For the driver and `lima-baseline.sh`. Not for `bench-resume.sh`, which starts the VM unchecked (#102). |
| A run exhausts the host | VM limits of 4 vCPUs and 6 GiB, a 20% memory floor for density, and a per-start timeout | the density run stopped Firecracker boots at 57 when the 58th timed out ([`2026-11-29-m5-nested`](../../results/2026-11-29-m5-nested/report.md)) | Inside the VM. The planned host mode has only the floor and the timeout. |

**What does not hold:**

- The runtimes under test are trusted. A hostile workload is out of scope.
- Releases and runs are not signed yet (#100).
- `bench-resume.sh` starts the VM without checking that it exists. On a Mac without it, Lima creates one from its default template (#102).
- The VM can write `results/`. A script there that the Mac runs, such as a run's `run.sh`, could be changed from the VM. A Go test file added there would run on the Mac in `hack/check.sh`'s `go test -race ./...` (#103).
- Some inputs have no pin: the apt packages other than runc and crun, and the Lima base image.
- On the Mac, isolation rests on Apple's Hypervisor.framework, which crashes under nested KVM load (#32). A crash stops the VM. Nothing here shows it can let a guest out.
- In the planned host mode (#90), the harness runs as root on the host, with no VM around it.

## 14. Failure modes

| Failure | What users see | Recovery |
|---|---|---|
| The VM dies (#32) | The run stops with no finished line; Lima's `ha.stderr.log` says `VirtualMachineStateError` | `hack/bench-resume.sh` restarts the VM and resumes. Partial lines move to `*.crashed.jsonl`. The run is complete if its last block ends with status=0. It is partial (ENV) if `bench-resume.sh` gives up, or if it is stopped by hand, as `resume-quick` was. |
| A start times out | The record has `timeout: true`; percentiles that fall on it print `> T` | None needed: it counts as a censored sample. |
| A start fails | The record has `err`, and the report counts it under "failed" | Read the error; rerun into a new run dir. Finished starts of the same burst count as "overlapped", because its teardown ran during them. |
| A teardown fails | `stop_err` in the record, and "stop failed" in the report | The start still counts, and its teardown time is left out. The OCI driver falls back to `delete --force`. A sandbox process that survives can keep the measuring lock held, if it inherited the lock's file descriptor. |
| Density reaches the memory floor | The summary's `stop_reason` | None: that is the measurement. |
| The Mac sleeps | A `# gap` line in `hostload.txt` | The run is partial (ENV: host sleep); rerun it. |
| Another run, or a leftover sandbox, holds the VM | `bench.sh` or `flame.sh` refuses to start | Wait, or stop the other run. In the VM as root, run `<bin> --root <rundir>/<runtime>/state delete --force <id>` for a leftover OCI sandbox. `<bin>` is the runtime's binary: `runsc` for runsc-kvm. Kill a leftover `firecracker` process. |
| A run name already has results | `bench.sh` refuses | Use a new name, or `SANDBOX_BENCH_APPEND=1` on purpose. |
| Provisioning stops halfway | The step has no stamp | Run `provision.sh` again: it redoes every unstamped step. |
| A pinned download changes upstream | A checksum mismatch stops provisioning | Check the new upstream file, then change the pin on purpose in a pull request. |
| A prerequisite is missing | Starts fail inside a run | `sbbench doctor` will name it first (#91). |
| A committed run is edited | CI's `results-diff` fails | Rerun into a new dir, or list the file with a reason. |
| A test starts skipping in CI | The unit job fails on the unlisted skip | List it in `ci-skips.txt` with its reason, or fix the runner. |

## 15. Build order and gates

The effort is for one maintainer working with coding agents, from the code and runs at `02fd292`. The gates are the milestone descriptions on GitHub, and [PLAN.md](PLAN.md) has them in full.

| Milestone | Build | Gate, in short | Effort | State |
|---|---|---|---|---|
| 1. Harness and nested-M5 results | Harness, drivers, workloads, the nested runs; left: the full matrix at one commit, `Uffd` bursts and density, Firecracker with KSM, `bench-resume.sh`'s instance check | The full matrix at one commit ends cleanly, and every number in README.md and docs/RESULTS.md comes from it or names its run and commit | About 2 days, after #32 | in progress |
| 2. Install and run anywhere | amd64 pins and a host mode, `sbbench doctor`, timed quickstarts, release builds, KVM rows in CI, Mac scripts out of `results/` | A clean runner reaches a first report in 5 minutes, and a clean Mac in 15 | About 6 days | next |
| 3. Bare metal and more runtimes | The bare-metal x86 matrix, Kata, the jailer, the seccomp loops on bare metal | The bare-metal matrix ends cleanly, with Kata and jailer rows and a nested-versus-bare-metal table | About 6 days, after the PC | planned |
| 4. Results others can compare and trust | Schema and `validate`, `compare` with intervals, a repeatability pair, outside results, the nested cost, the critical path | Two runs at one commit agree on every row with 30 or more samples, at a Bonferroni-corrected confidence | About 7 days | planned |
| 5. Benchmark and first release | The release runs (#104), the outside review, the signed release | Clean-machine quickstart from signed artifacts, measured benchmarks, outside review done, signed release | About 3 days, plus the review | planned |

In all, about 5 weeks of work after #32 and the bare-metal PC.

## 16. Out of scope for v1 (decided)

- Starting sandboxes through Docker, containerd or Kubernetes, except Kata, which needs containerd (#15).
- Performance after startup: throughput, file I/O and network.
- Sandboxes on Windows or macOS hosts, such as Apple's containers.
- GPU sandboxes.
- Other VMMs and runtimes: Cloud Hypervisor, QEMU microvm, WebAssembly runtimes.
- A hosted results service, or automatic upload of results. Runs land in this repo through pull requests.
- Testing whether runtimes contain hostile code.

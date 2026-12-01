<p align="center">
<img src="mascot/pip-happy.png" alt="Pip, the sandbox-bench mascot: a gold stopwatch with feet, standing in a sandbox" width="128">
</p>

# sandbox-bench

A reproducible benchmark of sandbox cold start and density. It covers runc, crun, gVisor, Firecracker boot and snapshot restore, and a full VM, all driven by one harness and judged by one definition of ready.

Every number on this page comes from a command and raw data under [`results/`](results/README.md), which lists every run. The first run is on an Apple M5 Pro inside a nested Lima VM, so **compare ratios, not absolute times** (see [Caveats](#caveats)).

More: the [results index](results/README.md), [status](STATUS.md), [decisions](DECISIONS.md) and the [roadmap](#roadmap).

## Status

Works today:

- `sbbench` starts runc, crun, runsc (systrap and KVM platforms) and Firecracker sandboxes in a Linux VM, and times each startup phase.
- It reports p50, p95 and p99 time to first exec and to a ready Python or Node REPL, warm and cold, one at a time or 10 at once.
- It measures idle memory per sandbox four ways and estimates how many fit.
- It compares Firecracker cold boot with snapshot restore, and both with a full Lima VM.
- One script provisions the VM from pinned downloads, and another runs the whole matrix (about 2 hours). A weekly CI run repeats the container rows on a GitHub arm64 runner.

Not yet:

- Bare-metal x86 runs. Every number so far is from nested virtualization on one Mac ([#12](https://github.com/dbabi/sandbox-bench/issues/12)).
- A rerun of the whole matrix at one commit. The VM on this Mac dies during bursts of nested KVM starts ([#40](https://github.com/dbabi/sandbox-bench/issues/40), [#32](https://github.com/dbabi/sandbox-bench/issues/32)).
- Firecracker and gVisor's KVM platform in CI. The weekly run covers runc, crun and runsc on systrap ([#64](https://github.com/dbabi/sandbox-bench/issues/64)).
- userfaultfd restores in bursts and in density, and Firecracker with KSM ([#17](https://github.com/dbabi/sandbox-bench/issues/17), [#18](https://github.com/dbabi/sandbox-bench/issues/18)).
- Kata Containers ([#15](https://github.com/dbabi/sandbox-bench/issues/15)).

## Results

From [`results/2026-11-29-m5-nested/`](results/2026-11-29-m5-nested/): an Apple M5 Pro running macOS 26, with a Lima VM (Ubuntu 24.04, kernel 6.8, 4 vCPUs, 6 GiB) and Firecracker guests nested inside it. All times are in milliseconds from zero, as p50 (p99). Container rows have 100 warm samples. Firecracker cold boot has 10, and the Lima VM has 5. The full tables, with p95, max and every phase, are in [report.md](results/2026-11-29-m5-nested/report.md).

### Time to first exec and to a ready REPL (warm caches, one at a time)

| runtime | first exec | Python REPL ready | Node REPL ready | Python vs runc |
|---|---|---|---|---|
| crun 1.14 | 12.3 (39.5) | 91.6 (245) | 32.8 (54.7) | 0.83× |
| runc 1.3.4 | 44.7 (127) | 110 (267) | 48.4 (66.6) | 1.00× |
| runsc, systrap | 46.5 (296) | 226 (1,032) | 135 (598) | 2.05× |
| runsc, KVM platform | 120 (241) | 975 (1,308) | 1,391 (7,440) | 8.86× |
| Firecracker 1.18, snapshot restore | – | 150 (632) | – | 1.36× |
| Firecracker 1.18, cold boot | 1,720 (2,031)¹ | 3,648 (5,786) | – | 33.2× |
| Lima VM (`limactl start`) | 31,658 (35,960) | – | – | – |

¹ From a later focused run, [`2026-11-30-m5-nested-fc-exec`](results/2026-11-30-m5-nested-fc-exec/report.md), with 30 samples each, interleaved. In it the guest init forks `/bin/echo` ([#9](https://github.com/dbabi/sandbox-bench/issues/9)); in the main run it used a shell built-in. runc and crun measured 45.5 and 12.9 ms in that run, the same as in the main run. The VM kernel had moved from 6.8.0-147 to 6.8.0-151 between the two runs, through an unattended upgrade that provisioning now blocks ([#8](https://github.com/dbabi/sandbox-bench/issues/8)). Both versions are in each run's `env.json`.

- **Snapshot restore beats cold boot by 24×** for a Python REPL: 150 ms against 3,648 ms. That is within 1.4× of a fresh runc container (110 ms).
- **crun is 3.6× faster than runc to first exec** (12.3 ms against 44.7 ms). runc's `delete --force` took 107 ms against crun's 13 ms, and most of that is a fixed 100 ms sleep in runc's force-kill path. Teardown is now timed as `kill` and then `delete` for every OCI runtime, so that sleep is gone: runc 4.2 ms, crun 2.0, runsc 4.6, p50 ([lane validation run](results/2026-11-30-m5-nested-lane-11-10/C-teardown-report.md)).
- **gVisor adds about 2× for Python** on the systrap platform. Its KVM platform is the slowest container runtime here. Its Sentry runs as a guest of the nested KVM, where page faults and exits are expensive (Caveats).

### Firecracker over vsock, with and without a serial console

The probe reaches the guest through `sb-agent` on vsock, instead of over the serial console ([`2026-11-30-m5-nested-vsock`](results/2026-11-30-m5-nested-vsock/report.md)). 20–24 cold boots per row, p50 (p99) in ms:

| runtime | first exec | Python REPL ready |
|---|---|---|
| Firecracker, serial console | 1,094 (1,504) | 2,142 (2,689) |
| Firecracker, vsock agent | 1,300 (1,736) | 2,588 (3,769) |
| Firecracker, vsock agent, no serial | 1,475 (3,409) | 2,629 (4,887) |

The vsock rows are slower to first exec, because the harness first has to reach the agent over vsock. Python's start after boot is about the same in all three (0.98–1.23 s). On the vsock rows, first exec is a real `fork` and `exec` by the agent.

### KSM page merging across idle sandboxes

`sbbench density -ksm`: 40 idle Python REPLs per runtime, with KSM off and then on ([`2026-11-30-m5-nested-ksm`](results/2026-11-30-m5-nested-ksm/report.md)).

| runtime | MemAvailable drop per sandbox, off → on | merged by KSM | ksmd CPU |
|---|---|---|---|
| runc | 11.0 → 11.0 MiB | 0.3 MiB per sandbox | 6.7 s |
| crun | 10.7 → 11.3 MiB | 0.3 MiB per sandbox | 9.1 s |
| runsc | 21.2 → 20.1 MiB | 1.5 MiB per sandbox | 19.2 s |

KSM saves little here:
- The interpreter and its libraries are already shared through the page cache.
- Each REPL's private heap differs.
- gVisor keeps sandbox memory in a shared memfd, which KSM can't merge. What it does merge is the Sentry's own anonymous memory.

Firecracker with KSM was not run, because of #32 ([#18](https://github.com/dbabi/sandbox-bench/issues/18) stays open for it).

### Snapshot restore from a file mapping, against userfaultfd

Firecracker restore with its `File` memory backend, against `Uffd`, where sbbench's page server answers each guest page fault ([`2026-11-30-m5-nested-uffd-2`](results/2026-11-30-m5-nested-uffd-2/report.md)). 20 interleaved restores each:

| backend | Python ready, p50 (max) | restore call, p50 | pages served by sbbench, p50 | cgroup page faults, p50 |
|---|---|---|---|---|
| File | 172 ms (299) | 6.3 ms | – | 586 |
| Uffd | 207 ms (682) | 9.1 ms | 858 | 172 |

On demand, the restored guest pulls in 858 pages, about 3.4 MiB, before its REPL answers. Each one is a round trip to the page server: about 40 µs under nesting, which makes Uffd about 20% slower to ready. Bursts and density were not run, because the VM kept dying from #32 ([#17](https://github.com/dbabi/sandbox-bench/issues/17) stays open for them).

### Docker's default seccomp profile

runc and crun, with and without `-seccomp default`, 30 interleaved starts each, as p50 in ms ([`2026-11-30-m5-nested-seccomp-2`](results/2026-11-30-m5-nested-seccomp-2/report.md)). `syscalls` is the Python REPL running 1,000,000 `getppid()` calls before it answers.

| runtime | first exec | Python ready | `syscalls` ready |
|---|---|---|---|
| runc | 47.0 | 99.4 | 302 |
| runc +seccomp | 55.8 | 103 | 325 |
| crun | 12.3 | 97.9 | 298 |
| crun +seccomp | 12.7 | 103 | 309 |

- **runc pays about 9 ms more to first exec** with the profile, and most of that is in `create` (+5 ms), where it compiles the filter. crun pays 0.4 ms.
- **A call that the profile allows outright costs about 18 ns more under runc and 23 ns more under crun**, measured without Python over 100 starts each, in 10 interleaved blocks ([`seccomp-path`](results/2026-12-01-m5-nested-seccomp-path/report.md)). A static binary makes 10,000,000 `getppid` calls, and the cost is the p50 of ready − start ([DECISIONS 32](DECISIONS.md)). The kernel answers `getppid` from the filter's action cache, without running the BPF program. A block of 10 can be off by 20 ns or more either way, so the two earlier runs of 3 blocks each, with 42 and 18 ns under runc and 23 and 28 ns under crun, agree with this within their noise ([`seccomp-cost`](results/2026-12-01-m5-nested-seccomp-cost/report.md), [`seccomp-filter`](results/2026-12-01-m5-nested-seccomp-filter/report.md)). The estimate from the Python loop above, 19 and 6 ns, rested on differences of about 20 ms between p50s.
- **A call that the action cache cannot answer, so the BPF program runs, costs about 45 ns more under runc and 71 ns more under crun**, from 10,000,000 `personality(0xffffffff)` calls ([`seccomp-filter`](results/2026-12-01-m5-nested-seccomp-filter/report.md)). The profile allows `personality` only for 5 argument values. Each run's `report.md` has its numbers in the "Syscall loops" table.
- **crun's filter is shorter, but its path is longer.** The compiled filter is 872 BPF instructions under runc and 705 under crun. `personality(0xffffffff)` runs through 23 of runc's instructions and 268 of crun's, because runc's filter finds the syscall number by binary search, and crun's checks one number after another ([`seccomp-path`](results/2026-12-01-m5-nested-seccomp-path/), from each filter's dump, run by `sbbench filter`). Those 245 more instructions go with crun's 26 ns more per call. Most of runc's 45 ns does not depend on the path. Without `-seccomp`, neither installs a filter. The speculative store bypass mitigation plays no part: this VM's kernel reports it as `Vulnerable`, and no sandbox gets it ([`seccomp-ssb`](results/2026-12-01-m5-nested-seccomp-ssb/)).

### Cold page cache, and 10 starts at once

| runtime | Python ready, cold | Python ready, 10 at once | first exec, 10 at once |
|---|---|---|---|
| crun | 162 (536) | 329 (456) | 41.4 (107) |
| runc | 204 (340) | 340 (779) | 163 (1,105) |
| runsc, systrap | 452 (1,074) | 859 (1,327) | 239 (808) |
| runsc, KVM platform | 1,121 (1,689) | 59 of 60 starts missed the 180 s limit | 3,601 (4,211) |
| Firecracker, snapshot restore | 264 (902) | 11,822 (14,727) | – |

Cold rows have 30 samples. The burst rows have 60, from 3 rounds of 2 bursts of 10. Ten restores at once are 79× slower than one (11.8 s against 150 ms). All ten guests fault in memory and run their REPL at once on 4 vCPUs, under the nested costs in Caveats.

### Memory per idle Python REPL

Idle sandboxes were started one at a time, up to 150 (60 for Firecracker), then measured after 10 s of idle.

| runtime | started | MemAvailable drop (MiB) | PSS p50 (MiB) | RSS p50 (MiB) | cgroup p50 (MiB) | est. fit in this VM |
|---|---|---|---|---|---|---|
| crun | 150 | 11.2 | 10.7 | 16.5 | 10.9 | 389 |
| runc | 150 | 11.3 | 10.7 | 16.5 | 11.0 | 386 |
| runsc, systrap | 150 | 20.6 | 27.6 | 78.3 | 19.9 | 158 |
| runsc, KVM platform | 150 | 21.0 | 19.1 | 57.5 | 20.4 | 207 |
| Firecracker, cold boot | 57 (the 58th timed out) | 48.1 | 47.6 | 49.9 | 48.1 | 90 |
| Firecracker, snapshot restore | 60 | 1.8 | 1.6 | 19.6 | 1.8 | 2,366 |

- **Restored microVMs share memory.** All 60 restores map one snapshot memory file privately, so a page costs memory only after a guest writes to it. Each VM's RSS is 19.6 MiB, but its PSS is 1.6 MiB.
- **The restore row is not a capacity.** Its fit estimate assumes idle guests never write; busy ones will. CPU runs out too: with 57 booted VMs on 4 vCPUs, the 58th boot did not finish within 180 s.
- **gVisor costs about 1.8× runc per idle sandbox** (20.6 against 11.3 MiB), for the Sentry and the gofer.

### Where the time goes

On-CPU flame graphs of 20 Python starts per runtime are in [`flame/`](results/2026-11-29-m5-nested/flame/), as SVG and raw folded stacks. Share of on-CPU samples, from each runtime's top list:

| runtime | samples |
|---|---|
| runc | `python3` 66%, `runc` 15%, `runc:[2:INIT]` 5% |
| crun | `python3` 83%, `crun` 8% |
| runsc | `gvisor_sentry` 82%, `runsc` 6%, gofer (`exe`) 5% |
| runsc, KVM platform | `gvisor_sentry` 58%, `runsc` 13%, gofer (`exe`) 11% |

For crun most of the startup is Python's own import work. runc's own processes take 21% of the samples, against crun's 8%. For gVisor most of the startup is the Sentry running Python's syscalls.

Off-CPU flame graphs show where startup waits instead. They come from [`2026-11-30-m5-nested-offcpu`](results/2026-11-30-m5-nested-offcpu/flame/), with Firecracker from [its retry](results/2026-11-30-m5-nested-offcpu-fc/flame/), because the first run was cut short by #32. Each shows 20 Python starts per runtime, as kernel stacks. Share of off-CPU time:

| runtime | off-CPU time |
|---|---|
| runc | `runc` 80%, `runc:[2:INIT]` 17% |
| crun | `crun` 78%, `python3` 19% |
| runsc | `gvisor_sentry` 64%, gofer (`exe`) 26%, `runsc-fd-parking` 5% |
| runsc, KVM platform | `gvisor_sentry` 61%, gofer (`exe`) 31%, `runsc-fd-parking` 5% |
| Firecracker, snapshot restore | VMM main thread 50%, API thread 50%, vCPU 0.2% |

Most of that time is idle Go threads parked in `futex_wait`. So these graphs show which process waits, not which wait is on the startup's critical path. [`hack/offcpu.bt`](hack/offcpu.bt) explains why the stacks are kernel-only.

## Why

Agent sandboxes start constantly and mostly sit idle, so two numbers decide what they cost: time to a usable sandbox, and memory per idle sandbox. Published numbers usually come from different harnesses, through different daemons, each with its own definition of "started". sandbox-bench drives each runtime directly, waits until a REPL has evaluated code, and keeps the raw data, so the comparison is like for like and can be rerun.

## Quickstart

On an Apple silicon Mac with an M3 or later and macOS 15 or later (for nested virtualization), with Lima and Go 1.26 installed. The VM takes 4 vCPUs and 6 GiB.

```sh
hack/vm.sh                                                        # create and start the VM: this checkout read-only at /bench, results/ writable at /bench/results
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -ldflags "-X main.commit=$(git describe --always --dirty)" -o bin/sbbench-linux-arm64 ./cmd/sbbench   # env.json records the commit
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -o bin/sb-agent-linux-arm64 ./cmd/sb-agent   # the Firecracker guest agent; provision.sh puts it in the guest rootfs
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -buildvcs=false -o bin/sb-getppid-linux-arm64 ./cmd/sb-getppid   # the getppid workload's init; provision.sh gives it a rootfs of its own
limactl shell sandbox-bench -- sudo /bench/hack/provision.sh      # pinned and checksum-verified runc, crun, gVisor, Firecracker, images, guest kernel
limactl shell sandbox-bench -- sudo /bench/hack/bench.sh my-smoke quick   # smoke run, about 10 minutes
```

For the full matrix (about 2 hours), keep the Mac on AC power with the lid open. Start the load logger on the Mac first, then run the matrix under a new name. Only one measuring run may use the VM at a time: `bench.sh` and `flame.sh` hold a lock in it, and refuse to start while another run holds it.

```sh
mkdir -p results/my-run && hack/hostload.sh results/my-run/hostload.txt &     # on the Mac: load, free memory and other VMs every 15 s until the run finishes; keeps the Mac awake
limactl shell sandbox-bench -- sudo /bench/hack/bench.sh my-run
limactl shell sandbox-bench -- sudo /bench/hack/flame.sh my-run
hack/lima-baseline.sh my-run                                                  # on the Mac
```

**`lima-baseline.sh` stops and restarts the bench VM five times.** On a Mac where the VM can die (#32), run the matrix with `hack/bench-resume.sh my-run` on the Mac instead. It restarts the VM after a crash and resumes the run block by block (`SANDBOX_BENCH_RESUME=1`), and nothing is counted twice. `bench.sh` refuses a run name that already has results, so two runs never merge. `sudo SANDBOX_BENCH_APPEND=1 /bench/hack/bench.sh my-run` adds to an existing run on purpose.

Single experiments, in the VM as root:

```sh
sbbench run -runtime runsc -workload python -n 100 -cold -out r.jsonl
sbbench density -runtime crun -workload python -max 150 -out d.jsonl
sbbench report -baseline runc r.jsonl d.jsonl
```

## Method

The harness is `sbbench`, a Go program with no third-party dependencies. It writes one JSON line per sandbox, and `sbbench report` turns those lines into tables.

| runtime | how it is driven | phases timed |
|---|---|---|
| runc, crun | the OCI CLI directly: `create`, `start`, `exec`, `delete --force` | create, start, exec or ready |
| runsc | the same CLI with `--network=none`; the KVM row adds `--platform=kvm` | the same |
| Firecracker | the VMM binary and its API socket; the guest init is [`vm/sb-init`](vm/sb-init) | spawn, configure, start, booted, exec or ready |
| Firecracker restore | a fresh VMM, then `PUT /snapshot/load` of a Python REPL snapshot | spawn, restore, ready |
| Lima VM | `limactl start` of the stopped VM, then `limactl shell … true`, from the Mac | start, exec |

- **No daemon.** There is no containerd, shim or Docker in the path, so the container numbers are the runtimes' own.
- **Ready means the REPL answered.** In `python` and `node` the init is the REPL. The harness writes `print('SB'+'_OK')` to its stdin, and ready is when `SB_OK` comes back. Firecracker uses the same probe over its serial console, so restore and boot finish at the same point. In `exec` the init is `sleep infinity`, and the harness times one `exec /bin/true` after `start`. For Firecracker, the exec mark is the guest init forking `/bin/echo SB_READY`, one real fork and exec, as with `runc exec`.
- **Same sandbox shape for every container.** That is one shared read-only rootfs (`python:3.12-slim` or `node:22-slim`, pinned by digest in `env.json`; the `getppid` workload's rootfs holds only its static binary, whose sha256 `env.json` records), a tmpfs `/tmp`, an empty network namespace, the `runc spec` capabilities, and its own cgroup. Firecracker guests get 1 vCPU, 256 MiB and a read-only ext4 root.
- **Interleaved runs.** Runtimes take turns in blocks of 10 starts (6 when cold), and the blocks repeat in rounds. Warm blocks begin with one unrecorded warmup start; cold and burst blocks record every start. Cold means `sync; echo 3 > /proc/sys/vm/drop_caches` in the VM before each start.
- **Exact percentiles.** p50, p95 and p99 use the nearest-rank method, so every value is a real sample. With 100 samples, p99 is the second-slowest. A start that runs past its timeout counts as slower than every finished one, so timeouts can't make a runtime look faster.
- **Four memory views.** These are the drop in MemAvailable and in MemFree, PSS and RSS summed over the sandbox's processes, and cgroup `memory.current`. The processes are found through the cgroup plus a before-and-after diff of `/proc`, so runsc's helper processes are counted wherever they live. The fit estimate divides the free memory above a 20% reserve by the larger of the MemAvailable drop and the mean PSS. [DECISIONS.md](DECISIONS.md) says why one view is not enough.
- **Flame graphs and traces run after the timed matrix.** `perf record -a -g` samples at 997 Hz on the software clock, because the VM has no PMU. `bpftrace` counts KVM exits.

Design choices and their reasons are in [DECISIONS.md](DECISIONS.md).

## Caveats

- **Nested virtualization skews absolute numbers. Compare ratios.** Firecracker guests and runsc's KVM platform run two levels deep: a guest in the Lima VM, which is itself a guest on macOS. In a Firecracker guest a cold boot takes about 1.1 s, and Python's start after it about 1 s, against 0.1 s for a whole runc start in the Lima VM. That holds with or without a serial console ([`2026-11-30-m5-nested-vsock`](results/2026-11-30-m5-nested-vsock/report.md)).
- **Syscalls in a nested guest are not slow by themselves.** In a guest probed over vsock, `getppid` costs 0.12 µs, as in the Lima VM. That holds with a serial device present or not. It costs 0.9 to 1.0 ms only when the measuring process runs on the guest's serial console, the way [`nested-probe.sh`](hack/nested-probe.sh) runs it: the REPL on `ttyS0` ([`probe-*.txt`](results/2026-11-30-m5-nested-vsock/), the same minutes and the same Mac load). The earlier "syscalls cost milliseconds in L2" reading ([nested-syscalls.txt](results/2026-11-29-m5-nested/nested-syscalls.txt)) came from that setup, not from nesting. Why a process on the serial console pays that much per syscall is still open in [#13](https://github.com/dbabi/sandbox-bench/issues/13). It doesn't change the published Firecracker rows: Python's start after boot is 984 ms over the serial console and 1,040 ms over vsock.
- **The bench VM can die on this Mac.** macOS 26.7.3's Hypervisor.framework sometimes fails an assertion (`VcpuStateManager::set_pstate` in `handle_exception_exit`) and stops a nested-virtualization VM. It happened 10 times on 2026-11-30: 3 times to this VM, all during traced Firecracker restores, and 7 times to other VMs on the Mac ([#32](https://github.com/dbabi/sandbox-bench/issues/32), [evidence](results/2026-11-30-m5-nested-vm-crash/)). A dead VM writes no more records, so a crash cuts a run short but never corrupts its samples.
- **The Mac was shared and busy.** Its 1-minute load average ranged from 23 to 359 (median 42) on 18 cores during the matrix, logged in `hostload.txt`. Interleaving keeps the ratios fair, but the p99 tails include that contention.
- **Cold is cold in the guest only.** `drop_caches` clears the VM's page cache, but macOS still caches the VM's disk image.
- **Firecracker here is the bare VMM.** It runs with no jailer, no network device, a serial console for the probe, and the 6.1 CI guest kernel. Production setups add jailer setup and usually talk to the guest over vsock.
- **One machine, one run.** Bare-metal x86 runs are next on the [Roadmap](#roadmap).

## Closest projects, and how this differs

- **gVisor's benchmarks** ([`test/benchmarks/base`](https://github.com/google/gvisor/tree/master/test/benchmarks/base)): `startup_test.go` and `size_test.go` time startup and memory for runsc against runc, through Docker. They include the daemon's cost and cover OCI runtimes only.
- **Firecracker's performance tests** ([`tests/integration_tests/performance`](https://github.com/firecracker-microvm/firecracker/tree/main/tests/integration_tests/performance)): `test_boottime.py`, `test_snapshot.py` and `test_memory_overhead.py` are the reference for Firecracker itself, on bare-metal CI hosts, timed to the guest's boot marker.
- **Kata Containers' metrics** ([kata-containers/tests `metrics/`](https://github.com/kata-containers/tests/tree/main/metrics), archived): launch time and memory density for Kata, through containerd and Docker.
- **"Blending Containers and Virtual Machines: A Study of Firecracker and gVisor"** (Anjali et al., VEE 2020): a one-off academic comparison on x86, not a harness you can rerun.

sandbox-bench differs in four ways:

1. One readiness definition, a REPL that answered, across containers, gVisor, microVM boot, microVM restore and a full VM.
2. No daemon in the path.
3. Four memory views side by side, because one alone misleads (see the restore row).
4. The raw data and exact commands ship with every number.

## Roadmap

1. Harness, the nested M5 run, flame graphs and the nested-cost trace: **done** ([`2026-11-29-m5-nested`](results/2026-11-29-m5-nested/report.md)).
2. Unit tests and lint in CI, and a weekly container benchmark on a GitHub arm64 runner: **done** ([#14](https://github.com/dbabi/sandbox-bench/issues/14)).
3. Firecracker with a vsock guest agent, and a guest with no serial console: **done** ([#16](https://github.com/dbabi/sandbox-bench/issues/16)).
4. Off-CPU flame graphs, since startup is partly waiting: **done** ([#19](https://github.com/dbabi/sandbox-bench/issues/19)).
5. userfaultfd lazy restore, and KSM page sharing across idle sandboxes: **in progress** ([#17](https://github.com/dbabi/sandbox-bench/issues/17), [#18](https://github.com/dbabi/sandbox-bench/issues/18)).
6. The cause of the 1 ms per syscall on a nested guest's serial console: **in progress** ([#13](https://github.com/dbabi/sandbox-bench/issues/13)).
7. A rerun of the whole matrix at one commit, once the VM crash is fixed or avoided: **next** ([#40](https://github.com/dbabi/sandbox-bench/issues/40), [#32](https://github.com/dbabi/sandbox-bench/issues/32)).
8. Bare-metal x86 runs on a spare PC, to get absolute numbers without nesting: **next** ([#12](https://github.com/dbabi/sandbox-bench/issues/12)).
9. Firecracker and runsc-kvm in CI, on the amd64 runner, which has KVM: **planned** ([#64](https://github.com/dbabi/sandbox-bench/issues/64)).
10. Kata Containers through containerd, as its own clearly labelled row: **planned** ([#15](https://github.com/dbabi/sandbox-bench/issues/15)).
11. Firecracker with the jailer, to price what production setup adds: **planned** ([#30](https://github.com/dbabi/sandbox-bench/issues/30)).

Open work is tracked in [GitHub issues](https://github.com/dbabi/sandbox-bench/issues).

## Development

```sh
hack/check.sh    # gofmt, go vet (host and linux), go test -race, shellcheck, docs-lint
```

The integration test starts every runtime for real. It needs root, in the provisioned VM:

```sh
GOOS=linux GOARCH=arm64 go test -c -o bin/sandbox.test ./internal/sandbox    # on the Mac
sudo flock -n /run/sandbox-bench.lock env SANDBOX_BENCH_INTEGRATION=1 /bench/bin/sandbox.test -test.run Integration -test.v   # in the VM; refused while a run holds it
```

Every change starts with an issue and lands through a pull request. The rules are in [AGENTS.md](AGENTS.md), and docs follow [docs/STYLE.md](docs/STYLE.md). Pip, the mascot, has its own page: [mascot/README.md](mascot/README.md).

| path | what |
|---|---|
| `cmd/sbbench/` | CLI: `run`, `density`, `snapshot`, `report`, `env`, `guest-exec`, `filter` |
| `cmd/sb-agent/` | the Firecracker guest agent: commands and a REPL over vsock |
| `cmd/sb-getppid/` | the `getppid` workload's static init: a tight `getppid` loop, for the cost of a syscall |
| `internal/sandbox/` | runtime drivers: OCI CLI, Firecracker API, Lima |
| `internal/bench/` | latency and density loops, JSONL records |
| `internal/procmem/` | `smaps_rollup`, meminfo and cgroup readers |
| `internal/report/` | Markdown tables from JSONL |
| `internal/oci/` | minimal OCI bundle writer, and Docker's default seccomp profile |
| `internal/stats/` | nearest-rank percentiles |
| `hack/` | provision, bench, bench-resume, flame, nested-probe, kvm-exits, l2-variance, lima-baseline, hostload, ci-bench, vm, check, docs-lint |
| `vm/` | Lima template and the Firecracker guest init |
| `results/<run>/` | raw JSONL, `commands.txt`, `env.json`, `report.md`, flame graphs |

## License

Apache-2.0. See [LICENSE](LICENSE).

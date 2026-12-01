# Results

Every number on this page comes from a run under [`results/`](../results/README.md), with the exact commands in that run's `commands.txt`. The commit is in its `env.json` or `commands.txt`, where one was recorded. Some runs from before [#34](https://github.com/dbabi/sandbox-bench/issues/34), such as the 2026-11-29 matrix, record none ([index](../results/README.md)). All of them so far come from one machine: an Apple M5 Pro, inside a Lima VM with nested virtualization. So **compare ratios, not absolute times** ([Caveats](#caveats)).

From [`results/2026-11-29-m5-nested/`](../results/2026-11-29-m5-nested/): an Apple M5 Pro running macOS 26, with a Lima VM (Ubuntu 24.04, kernel 6.8, 4 vCPUs, 6 GiB) and Firecracker guests nested inside it. All times are in milliseconds from zero, as p50 (p99). Container rows have 100 warm samples. Firecracker cold boot has 10, and the Lima VM has 5. The full tables, with p95, max and every phase, are in [report.md](../results/2026-11-29-m5-nested/report.md).

## Time to first exec and to a ready REPL (warm caches, one at a time)

| runtime | first exec | Python REPL ready | Node REPL ready | Python vs runc |
|---|---|---|---|---|
| crun 1.14 | 12.3 (39.5) | 91.6 (245) | 32.8 (54.7) | 0.83× |
| runc 1.3.4 | 44.7 (127) | 110 (267) | 48.4 (66.6) | 1.00× |
| runsc, systrap | 46.5 (296) | 226 (1,032) | 135 (598) | 2.05× |
| runsc, KVM platform | 120 (241) | 975 (1,308) | 1,391 (7,440) | 8.86× |
| Firecracker 1.18, snapshot restore | – | 150 (632) | – | 1.36× |
| Firecracker 1.18, cold boot | 1,720 (2,031)¹ | 3,648 (5,786) | – | 33.2× |
| Lima VM (`limactl start`) | 31,658 (35,960) | – | – | – |

¹ From a later focused run, [`2026-11-30-m5-nested-fc-exec`](../results/2026-11-30-m5-nested-fc-exec/report.md), with 30 samples each, interleaved. In it the guest init forks `/bin/echo` ([#9](https://github.com/dbabi/sandbox-bench/issues/9)); in the main run it used a shell built-in. runc and crun measured 45.5 and 12.9 ms in that run, the same as in the main run. The VM kernel had moved from 6.8.0-147 to 6.8.0-151 between the two runs, through an unattended upgrade that provisioning now blocks ([#8](https://github.com/dbabi/sandbox-bench/issues/8)). Both versions are in each run's `env.json`.

- **Snapshot restore beats cold boot by 24×** for a Python REPL: 150 ms against 3,648 ms. That is within 1.4× of a fresh runc container (110 ms).
- **crun is 3.6× faster than runc to first exec** (12.3 ms against 44.7 ms). runc's `delete --force` took 107 ms against crun's 13 ms, and most of that is a fixed 100 ms sleep in runc's force-kill path. Teardown is now timed as `kill` and then `delete` for every OCI runtime, so that sleep is gone: runc 4.2 ms, crun 2.0, runsc 4.6, p50 ([lane validation run](../results/2026-11-30-m5-nested-lane-11-10/C-teardown-report.md)).
- **gVisor adds about 2× for Python** on the systrap platform. Its KVM platform is the slowest container runtime here. Its Sentry runs as a guest of the nested KVM, where page faults and exits are expensive ([Caveats](#caveats)).

## Firecracker over vsock, with and without a serial console

The probe reaches the guest through `sb-agent` on vsock, instead of over the serial console ([`2026-11-30-m5-nested-vsock`](../results/2026-11-30-m5-nested-vsock/report.md)). 20–24 cold boots per row, p50 (p99) in ms:

| runtime | first exec | Python REPL ready |
|---|---|---|
| Firecracker, serial console | 1,094 (1,504) | 2,142 (2,689) |
| Firecracker, vsock agent | 1,300 (1,736) | 2,588 (3,769) |
| Firecracker, vsock agent, no serial | 1,475 (3,409) | 2,629 (4,887) |

The vsock rows are slower to first exec, because the harness first has to reach the agent over vsock. Python's start after boot is about the same in all three (0.98–1.23 s). On the vsock rows, first exec is a real `fork` and `exec` by the agent.

## KSM page merging across idle sandboxes

`sbbench density -ksm`: 40 idle Python REPLs per runtime, with KSM off and then on ([`2026-11-30-m5-nested-ksm`](../results/2026-11-30-m5-nested-ksm/report.md)).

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

## Snapshot restore from a file mapping, against userfaultfd

Firecracker restore with its `File` memory backend, against `Uffd`, where sbbench's page server answers each guest page fault ([`2026-11-30-m5-nested-uffd-2`](../results/2026-11-30-m5-nested-uffd-2/report.md)). 20 interleaved restores each:

| backend | Python ready, p50 (max) | restore done, p50 (ms from zero) | pages served by sbbench, p50 | cgroup page faults, p50 |
|---|---|---|---|---|
| File | 172 ms (299) | 6.3 ms | – | 586 |
| Uffd | 207 ms (682) | 9.1 ms | 858 | 172 |

Restore done is the end of `PUT /snapshot/load`, timed from zero, so it includes the VMM's spawn: 2.3 and 2.4 ms, p50.

On demand, the restored guest pulls in 858 pages, about 3.4 MiB, before its REPL answers. Each one is a round trip to the page server: about 40 µs under nesting, which makes Uffd about 20% slower to ready. Bursts and density were not run, because the VM kept dying from #32 ([#17](https://github.com/dbabi/sandbox-bench/issues/17) stays open for them).

## Docker's default seccomp profile

runc and crun, with and without `-seccomp default`, 30 interleaved starts each, as p50 in ms ([`2026-11-30-m5-nested-seccomp-2`](../results/2026-11-30-m5-nested-seccomp-2/report.md)). `syscalls` is the Python REPL running 1,000,000 `getppid()` calls before it answers.

| runtime | first exec | Python ready | `syscalls` ready |
|---|---|---|---|
| runc | 47.0 | 99.4 | 302 |
| runc +seccomp | 55.8 | 103 | 325 |
| crun | 12.3 | 97.9 | 298 |
| crun +seccomp | 12.7 | 103 | 309 |

- **runc pays about 9 ms more to first exec** with the profile, and most of that is in `create` (+5 ms), where it compiles the filter. crun pays 0.4 ms.
- **A call that the profile allows outright costs about 18 ns more under runc and 23 ns more under crun**, measured without Python over 100 starts each, in 10 interleaved blocks ([`seccomp-path`](../results/2026-12-01-m5-nested-seccomp-path/report.md)). A static binary makes 10,000,000 `getppid` calls, and the cost is the p50 of ready − start ([DECISIONS 32](../DECISIONS.md)). The kernel answers `getppid` from the filter's action cache, without running the BPF program. A block of 10 can be off by 20 ns or more either way, so the two earlier runs of 3 blocks each, with 42 and 18 ns under runc and 23 and 28 ns under crun, agree with this within their noise ([`seccomp-cost`](../results/2026-12-01-m5-nested-seccomp-cost/report.md), [`seccomp-filter`](../results/2026-12-01-m5-nested-seccomp-filter/report.md)). The estimate from the Python loop above, 19 and 6 ns, rested on differences of about 20 ms between p50s.
- **A call that the action cache cannot answer, so the BPF program runs, costs about 45 ns more under runc and 71 ns more under crun**, from 10,000,000 `personality(0xffffffff)` calls ([`seccomp-filter`](../results/2026-12-01-m5-nested-seccomp-filter/report.md)). The profile allows `personality` only for 5 argument values. Each run's `report.md` has its numbers in the "Syscall loops" table.
- **crun's filter is shorter, but its path is longer.** The compiled filter is 872 BPF instructions under runc and 705 under crun. `personality(0xffffffff)` runs through 23 of runc's instructions and 268 of crun's, because runc's filter finds the syscall number by binary search, and crun's checks one number after another ([`seccomp-path`](../results/2026-12-01-m5-nested-seccomp-path/), from each filter's dump, run by `sbbench filter`). Those 245 more instructions go with crun's 26 ns more per call. Most of runc's 45 ns does not depend on the path. Without `-seccomp`, neither installs a filter. The speculative store bypass mitigation plays no part: this VM's kernel reports it as `Vulnerable`, and no sandbox gets it ([`seccomp-ssb`](../results/2026-12-01-m5-nested-seccomp-ssb/)).

## Cold page cache, and 10 starts at once

| runtime | Python ready, cold | Python ready, 10 at once | first exec, 10 at once |
|---|---|---|---|
| crun | 162 (536) | 329 (456) | 41.4 (107) |
| runc | 204 (340) | 340 (779) | 163 (1,105) |
| runsc, systrap | 452 (1,074) | 859 (1,327) | 239 (808) |
| runsc, KVM platform | 1,121 (1,689) | 59 of 60 starts missed the 180 s limit | 3,601 (4,211) |
| Firecracker, snapshot restore | 264 (902) | 11,822 (14,727) | – |

Cold rows have 30 samples. The burst rows have 60, from 3 rounds of 2 bursts of 10. Ten restores at once are 79× slower than one (11.8 s against 150 ms). All ten guests fault in memory and run their REPL at once on 4 vCPUs, under the nested costs in Caveats.

## Memory per idle Python REPL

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

## Where the time goes

On-CPU flame graphs of 20 Python starts per runtime are in [`flame/`](../results/2026-11-29-m5-nested/flame/), as SVG and raw folded stacks. Share of on-CPU samples, from each runtime's top list:

| runtime | samples |
|---|---|
| runc | `python3` 66%, `runc` 15%, `runc:[2:INIT]` 5% |
| crun | `python3` 83%, `crun` 8% |
| runsc | `gvisor_sentry` 82%, `runsc` 6%, gofer (`exe`) 5% |
| runsc, KVM platform | `gvisor_sentry` 58%, `runsc` 13%, gofer (`exe`) 11% |

For crun most of the startup is Python's own import work. runc's own processes take 21% of the samples, against crun's 8%. For gVisor most of the startup is the Sentry running Python's syscalls.

Off-CPU flame graphs show where startup waits instead. They come from [`2026-11-30-m5-nested-offcpu`](../results/2026-11-30-m5-nested-offcpu/flame/), with Firecracker from [its retry](../results/2026-11-30-m5-nested-offcpu-fc/flame/), because the first run was cut short by #32. Each shows 20 Python starts per runtime, as kernel stacks. Share of off-CPU time:

| runtime | off-CPU time |
|---|---|
| runc | `runc` 80%, `runc:[2:INIT]` 17% |
| crun | `crun` 78%, `python3` 19% |
| runsc | `gvisor_sentry` 64%, gofer (`exe`) 26%, `runsc-fd-parking` 5% |
| runsc, KVM platform | `gvisor_sentry` 61%, gofer (`exe`) 31%, `runsc-fd-parking` 5% |
| Firecracker, snapshot restore | VMM main thread 50%, API thread 50%, vCPU 0.2% |

Most of that time is idle Go threads parked in `futex_wait`. So these graphs show which process waits, not which wait is on the startup's critical path. [`hack/offcpu.bt`](../hack/offcpu.bt) explains why the stacks are kernel-only.

## Caveats

- **Nested virtualization skews absolute numbers. Compare ratios.** Firecracker guests and runsc's KVM platform run two levels deep: a guest in the Lima VM, which is itself a guest on macOS. In a Firecracker guest, a cold boot takes about 1.1 to 1.5 s, and Python's start after it about 1 to 1.2 s. A whole runc start in the Lima VM takes 0.1 s. That holds with or without a serial console ([`2026-11-30-m5-nested-vsock`](../results/2026-11-30-m5-nested-vsock/report.md)).
- **Syscalls in a nested guest are not slow by themselves.** In a guest probed over vsock, `getppid` costs 0.12 to 0.14 µs, against 0.16 to 0.18 µs in the Lima VM. That holds with a serial device present or not. It costs 0.9 to 1.0 ms only when the measuring process runs on the guest's serial console, the way [`nested-probe.sh`](../hack/nested-probe.sh) runs it: the REPL on `ttyS0` ([`probe-*.txt`](../results/2026-11-30-m5-nested-vsock/), the same minutes and the same Mac load). The earlier "syscalls cost milliseconds in L2" reading ([nested-syscalls.txt](../results/2026-11-29-m5-nested/nested-syscalls.txt)) came from that setup, not from nesting. Why a process on the serial console pays that much per syscall is still open in [#13](https://github.com/dbabi/sandbox-bench/issues/13). It doesn't change the published Firecracker rows. By the report's p50s, Python takes 1.0 s from boot to ready over the serial console, and 1.1 s over vsock.
- **The bench VM can die on this Mac.** macOS 26.7.3's Hypervisor.framework sometimes fails an assertion (`VcpuStateManager::set_pstate` in `handle_exception_exit`) and stops a nested-virtualization VM. By 20:01 UTC on 2026-11-30, macOS had written 10 such crash reports. Three were for this VM, and seven for other VMs on the Mac ([crash reports](../results/2026-11-30-m5-nested-vm-crash/vz-crash-reports.txt), [#32](https://github.com/dbabi/sandbox-bench/issues/32)). This VM died more often later that day. It died in untraced restores ([`uffd-2`](../results/2026-11-30-m5-nested-uffd-2/commands.txt)), in single Firecracker boots ([`vsock`](../results/2026-11-30-m5-nested-vsock/commands.txt)), and in bursts of nested KVM starts. In [`resume-quick`](../results/2026-11-30-m5-nested-resume-quick/commands.txt) it died 3 times in 75 s. A dead VM writes no more records, so a crash cuts a run short but never corrupts its samples.
- **The Mac was shared and busy.** Its 1-minute load average ranged from 23 to 359 (median 42) on 18 cores during the matrix, logged in `hostload.txt`. Interleaving keeps the ratios fair, but the p99 tails include that contention.
- **Cold is cold in the guest only.** `drop_caches` clears the VM's page cache, but macOS still caches the VM's disk image.
- **Firecracker here is the bare VMM.** It runs with no jailer, no network device, a serial console for the probe, and the 6.1 CI guest kernel. Production setups add jailer setup and usually talk to the guest over vsock.
- **One machine, one run.** Bare-metal x86 runs are milestone 3 on the [Roadmap](../README.md#roadmap).

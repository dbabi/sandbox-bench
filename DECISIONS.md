# Decisions

Each entry: what was decided, and why. Newest last.

## 2026-11-29

1. **Drive OCI runtimes through their CLI (`create`/`start`/`exec`/`delete`), with no containerd, shim or Docker.**
   The goal is the runtime's own cost. A daemon adds its own latency and its own variance. gVisor's own startup benchmark goes through Docker, so it can't separate the two. runc, crun and runsc share the same CLI, so one driver covers all three.

2. **One shared read-only rootfs per image, a tmpfs `/tmp`, an empty network namespace, and no seccomp profile.**
   Every runtime gets the same sandbox shape, the shape an agent sandbox has: an immutable image, scratch space and no network. Per-sandbox overlayfs would add snapshotter cost that has nothing to do with the runtime. I left seccomp out because runsc ignores the spec's profile (it filters its own host syscalls), so a profile would be applied to runc and crun only. Measuring seccomp's cost is listed as later work.

3. **Workloads: `exec` (init `sleep infinity`, then time one `exec /bin/true`), `python` and `node` (the init is the REPL; ready means it answered a probe).**
   "Ready" means the REPL evaluated code, not just that a process exists. The probe prints `'SB'+'_OK'`, so a terminal echo of the probe can never match the marker.

4. **Images are `python:3.12-slim` and `node:22-slim`, pulled with skopeo and unpacked with umoci, with their digests recorded in `env.json`.**
   They are small, common and pinned by digest per run. No Docker daemon is needed in the VM.

5. **Lima VM with `vmType: vz` and `nestedVirtualization: true`, 4 vCPUs and 6 GiB. Only this repo is mounted: read-only at `/bench`, with `results/` writable at `/bench/results`.**
   Root in the VM can write run results. It cannot write `.git`, or the scripts and code the Mac runs, or anything else in `$HOME` ([#4](https://github.com/dbabi/sandbox-bench/issues/4)). The SSH port is pinned to 18110. Guest port forwards are ignored for every address and for both TCP and UDP, so the VM never opens a port on the Mac.

6. **Nested KVM works on the M5: Firecracker v1.18 boots inside the Lima VM, and runsc's KVM platform runs.** Both are therefore measured, as `firecracker`, `firecracker-restore` and `runsc-kvm`.

7. **Firecracker runs the bare VMM binary, without the jailer, using the Firecracker CI guest kernel 6.1 and the CI Ubuntu 24.04 rootfs converted to ext4, plus a 20-line `/sbin/sb-init`.**
   The jailer's chroot and cgroup setup is a fixed cost that production pays and this benchmark does not. That is listed in the caveats. The CI artifacts are what Firecracker tests itself with.

8. **Firecracker "ready" uses the same REPL probe over the serial console. A snapshot is taken after the REPL has answered once.**
   Restore is then measured to the same point as a cold boot: the REPL answering. Boot and restore are compared like for like.

9. **Runtimes are interleaved in blocks of 10 starts (6 when cold), rounds are repeated, and the 1-minute load is recorded with every iteration, plus the macOS load every 15 s.**
   The Mac is shared, and its load average was over 100 on 18 cores when work began. Interleaving spreads any burst of host contention across all runtimes, so the ratios stay fair even when absolute numbers wobble.

10. **"Cold" means `sync; echo 3 > /proc/sys/vm/drop_caches` in the VM before each start.**
    That clears the VM's page cache, dentries and inodes: the runtime binaries, the image files and the snapshot memory file. macOS still caches the VM's disk image, so "cold" here is cold in the guest and warm on the host. This is in the caveats.

11. **Memory per sandbox is reported four ways: the drop in MemAvailable, the drop in MemFree, PSS summed over the sandbox's processes, and cgroup `memory.current`.**
    Each one misses something. PSS misses kernel memory. memory.current charges shared page cache to whichever sandbox touched it first. MemAvailable treats file-backed pages as free, which hides the memory of snapshot-restored VMs (their guest RAM is a private mapping of the snapshot file). The fit estimate uses the larger of the MemAvailable drop and the mean PSS. Processes are found through the cgroup plus a before/after diff of `/proc`, so runsc's sandbox and gofer are counted wherever they live.

12. **Percentiles use the nearest-rank method.** Every reported value is a real observation, never an interpolation.

13. **Flame graphs come from `perf record -a -g` at 997 Hz (software clock) during 20 python starts per runtime, run after the timed matrix.**
    The VM has no hardware PMU, so the software clock is the only option. Running perf separately keeps its overhead out of the timed numbers. The FlameGraph scripts (CDDL) are cloned into the VM, not vendored.

14. **The Lima baseline is timed from the macOS host: `limactl start` of the stopped bench VM, then `limactl shell … true`, five times.**
    The brief allows one VM at a time, so the baseline restarts the bench VM itself, after the in-VM runs are done.

15. **Kata is not in v0.**
    Kata has no standalone OCI CLI path. It needs containerd plus its shim v2, which breaks decision 1, and its numbers would be mostly containerd and QEMU or Cloud Hypervisor under nested virtualization. It is listed as later work, for the bare-metal x86 box.

16. **Per-start timeout of 180 s.**
    Under nested KVM, 10 parallel runsc-kvm Python starts took 50–67 s. A 60 s timeout turned slow starts into fake failures.
17. **Publish as `github.com/dbabi/sandbox-bench`, run the way agentbox runs.**
    That means issues first, `issue-<n>-<slug>` branches, pull requests that close an issue, squash merges, and a ruleset on `main` that requires the `test` and `lint` checks. The docs follow `docs/STYLE.md`, adapted from agentbox's. Every commit uses the owner's public identity.

18. **The mascot is drawn in code** (`mascot/tools/pip`), on a 32×32 grid with a fixed palette and integer scaling. The art is reproducible and reviewable as a diff, and a test fails if a pixel strays off the palette.

19. **The nested-cost investigation stops at what was measured.**
    `bpftrace` on the KVM tracepoints in the Lima VM shows the KVM exits that the guests cause, mostly on the serial port page. Syscalls inside the guest are slow, and the slowness varies within one session. The per-syscall cost does not appear as KVM exits in the Lima VM. The root cause needs either bare metal, to compare against, or a guest without a serial console, so it is an open issue, not a claim.

20. **Results stay in the repository as raw JSONL, text and SVG.**
    One run is about 11 MB, mostly flame graphs. That is small enough to keep with the code that produced it, so every number in the README links to a file in the same commit.

## 2026-11-30

21. **Firecracker's exec mark is a real `fork` and `exec`.** `sb-init` runs `/bin/echo SB_READY`, so the guest pays one process start, as `runc exec /bin/true` does ([#9](https://github.com/dbabi/sandbox-bench/issues/9)). The main 2026-11-29 run used the shell's built-in `echo`. Its Firecracker exec row is replaced by a focused rerun that interleaves runc, crun and Firecracker, so the ratio comes from one session.

22. **The report counts a start that times out as slower than every finished start.** A timeout is a censored sample, not a missing one, so dropping it would make the slowest runtime look faster. Percentiles that fall on a timeout print as `> <timeout>`, and the ratio as `> <timeout / baseline>`. Starts that fail for other reasons stay out of the percentiles and are counted in their own column.

23. **The Lima driver starts only an instance that `limactl list` shows** ([#3](https://github.com/dbabi/sandbox-bench/issues/3)). `limactl start` of a missing name creates a VM from Lima's default template, which mounts the whole home directory. A failed start or shell stops the VM, so the next sample starts from a stopped VM, and error text in records shows the home directory as `~`.

24. **Provisioning pins and verifies everything it measures** ([#8](https://github.com/dbabi/sandbox-bench/issues/8)). That covers:
    - checksums for every download
    - images by digest
    - exact, held runc and crun versions
    - FlameGraph at a fixed commit

    Each step builds aside and is stamped only once it is done, so an interrupted run is redone, not trusted. unattended-upgrades and the apt-daily timers are masked, because an upgrade during a run would change what is measured. One already did, between the two runs: the VM kernel moved from 6.8.0-147 to 6.8.0-151.

25. **OCI teardown is timed as `kill <id> KILL`, a wait for the init to exit, then `delete <id>`** ([#10](https://github.com/dbabi/sandbox-bench/issues/10)). `delete --force` included runc's fixed 100 ms sleep after SIGKILL, which crun and runsc do not have, so it timed a runc implementation detail, not teardown work. Records keep `delete_ms` as the whole teardown and gain `kill_ms`. OCI `delete_ms` from before this change is not comparable.

26. **Seccomp is an option, not the default** ([#20](https://github.com/dbabi/sandbox-bench/issues/20)). `-seccomp default` embeds Docker's default profile (moby/profiles, tag seccomp/v0.3.0) and resolves it for the arch and the bundle's capabilities. The main matrix still runs without it (decision 2), so the main rows stay comparable across runc, crun and runsc. runsc refuses the flag, because it ignores the spec's profile.

27. **Firecracker gets a vsock guest agent, and a serial-free variant** ([#16](https://github.com/dbabi/sandbox-bench/issues/16)). `cmd/sb-agent` is a small static Go program that `sb-init` execs. It listens on vsock port 52, runs commands (a real fork and exec) and relays a REPL. The harness reaches it through Firecracker's hybrid vsock (`CONNECT 52`). `firecracker-vsock-noserial` also boots with no console and `8250.nr_uarts=0`, so no UART driver touches the serial page, the suspect in #13. The serial runtimes are unchanged, so the published Firecracker rows keep their meaning.

28. **The "L2 syscalls cost milliseconds" reading was a measurement setup, not a nested cost** ([#13](https://github.com/dbabi/sandbox-bench/issues/13), [#16](https://github.com/dbabi/sandbox-bench/issues/16)). `nested-probe.sh` ran its loop in the guest's REPL on the serial console. The same loop through the vsock agent, in the same minutes, costs 0.12 µs per `getppid`, with or without a serial device. Probes of L2 syscall cost therefore run through `sbbench guest-exec`. `nested-probe.sh` stays, because it reproduces the serial-console effect that #13 still has to explain.

29. **`env.json` records the commit that `-ldflags "-X main.commit=$(git describe --always --dirty)"` sets at build time** ([#34](https://github.com/dbabi/sandbox-bench/issues/34)). Go's own `vcs.modified` is true when `git status --porcelain` prints anything (`src/cmd/go/internal/vcs/vcs.go:233-237` in go1.26.11), and that includes untracked files. A run dir under `results/` is untracked until its PR lands, so every build during a run would say modified. `git describe --dirty` looks only at tracked files. A binary built without the flag records `unknown`.

30. **The Lima driver times a start only from a VM that `limactl list` shows `Stopped`** ([#63](https://github.com/dbabi/sandbox-bench/issues/63)). `limactl start` of a running VM returns at once, so a VM that a failed stop left running would give a fast, wrong sample. The driver reads each instance's status with `limactl list --format '{{.Name}} {{.Status}}'`, and refuses any status but `Stopped`. `hack/lima-baseline.sh` already checked this, but only before the first sample.

31. **One measuring run at a time, and the Mac stays awake** ([#45](https://github.com/dbabi/sandbox-bench/issues/45)). `bench.sh`, `flame.sh` and the integration test take `flock -n /run/sandbox-bench.lock` in the VM and refuse while it is held, so two runs never measure each other. `lima-baseline.sh` stops the VM, so it refuses while a running VM holds the lock. `hostload.sh` and `lima-baseline.sh` run `caffeinate -i` for as long as they run. `hostload.sh` also logs the free memory and the number of other VMs with each sample, and a `# gap` line when two samples are more than 60 s apart, which means the Mac slept. A record run does not wait for a window with no other VM on the Mac; the logged VM count shows the contention instead. That is the default until the owner says otherwise.

32. **The cost of a seccomp profile is measured without Python, and its filter is measured directly** ([#55](https://github.com/dbabi/sandbox-bench/issues/55)). The `getppid` workload's init is `cmd/sb-getppid`, a static Go binary alone in its own rootfs, whose sha256 `env.json` records as `getppid_sha256`. It makes 10,000,000 `getppid` calls when the probe line arrives. The cost per call is (p50 of ready − start with the profile − the same p50 without) / 10^7, so the profile's one-time cost in create and start stays out of it. `getppid` is allowed whatever its arguments, and the kernel answers such a call from the filter's action cache without running the BPF program (`seccomp_run_filters`, `kernel/seccomp.c:418` in Linux 6.8, on arm64 too). So this is the cost of a syscall the profile allows outright, the common case, not the cost of the filter's length. `sbbench filter` starts one sandbox with the bundle that `run` would use, and reads the size of each seccomp filter that its init runs under with `PTRACE_SECCOMP_GET_FILTER`, oldest first. runc and crun compile the profile themselves, so each gets its own number.

33. **A second loop makes the seccomp filter run, and `sbbench filter` records the status lines that bear on a sandbox's syscalls** ([#81](https://github.com/dbabi/sandbox-bench/issues/81)). The `personality` workload loops `personality(0xffffffff)`, which reads the persona and changes nothing. Docker's profile allows `personality` only for 5 argument values, so the action cache cannot answer it and every call runs the BPF program. Its cost per call is computed as in entry 32, and `sbbench report` prints both loops' costs in a "Syscall loops" table. `sbbench filter` also records the init's `Seccomp`, `Seccomp_filters`, `NoNewPrivs` and `Speculation*` lines from `/proc/<pid>/status`. A filter can turn on the speculative store bypass mitigation, for example on x86 booted with `spec_store_bypass_disable=seccomp`, and that would change how the sandbox runs and confound the cost per call. In the nested M5 VM no sandbox gets it.

34. **A filter's path is measured by running its own program, copied out of the kernel** ([#83](https://github.com/dbabi/sandbox-bench/issues/83)). `sbbench filter` copies each filter with `PTRACE_SECCOMP_GET_FILTER` and a buffer, and runs it in a small classic BPF interpreter (`cmd/sbbench/bpf.go`) on the `seccomp_data` of each loop's call. The interpreter knows the instructions that the kernel's `seccomp_check_filter` allows. The count is the classic instructions on the call's path through the dumped program. The kernel converts the filter to eBPF and JIT-compiles it where it can, so it runs the same path in a few more, different instructions, and the count stands for the path's length, not for the kernel's work. It applies to `personality`, which runs the filter, and not to `getppid`, which the action cache answers. In the 2026-12-01 runs the 245 more instructions on crun's path go with its 26 ns more per `personality` call than runc's, but most of runc's 45 ns does not depend on the path. `-dump` keeps the programs in the run dir, so the count can be checked by hand.


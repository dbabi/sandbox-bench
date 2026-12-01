# Status

As of 2026-12-01, at 02fd292.

## Works

- **VM.** `hack/vm.sh` creates the Lima VM (vz, nested virtualization, 4 vCPUs, 6 GiB). It mounts the checkout read-only and `results/` writable. One measuring run at a time holds a lock in it, and the Mac-side scripts keep the Mac awake. `hack/provision.sh` installs pinned, checksum-verified runc, crun, gVisor and Firecracker builds and images.
- **Harness.** `sbbench` times startup phases and measures density for:
  - runc and crun, optionally with Docker's default seccomp profile, with two syscall-loop workloads that price it per call, and `sbbench filter`, which reads the compiled filter and finds each call's path through it
  - runsc, on both the systrap and KVM platforms
  - Firecracker cold boot, snapshot restore from a file or through userfaultfd, and a guest over vsock with or without a serial console
  - a full Lima VM

  Timeouts count as censored samples. `density -ksm` measures density with KSM page merging.
- **Runs.** `results/2026-11-29-m5-nested/` is the full matrix on an M5 Pro with nested virtualization. Focused runs from 2026-11-30 add the Firecracker exec rerun, seccomp, userfaultfd, KSM, vsock and off-CPU flame graphs. Four from 2026-12-01 price the seccomp profile per call, with and without the BPF program running, and trace each call's path through the filter. When the VM dies, `hack/bench-resume.sh` restarts it, and `bench.sh` resumes the run block by block. [`results/README.md`](results/README.md) lists every run, with its commit and state.
- **Checks.** `hack/check.sh` passes, and CI runs it on every PR: unit tests on arm64 and amd64, plus lint, and every Tuesday as well. CI also runs the root-only integration tests on both runners, and `bench.yml` runs the container rows on an arm64 runner every Monday and on code PRs. CI fails on a test skip that `hack/testdata/ci-skips.txt` does not list, and on a PR that changes a committed run. Every committed `report.md` matches its data.
- **Process.** Every change goes through an issue and a squash-merged PR. `main` requires the `test` and `lint` checks.

## Next

Each item is a milestone, and every open issue belongs to one. The gates are in [docs/design/PLAN.md](docs/design/PLAN.md).

1. [Harness and nested-M5 results](https://github.com/dbabi/sandbox-bench/milestone/1): rerun the whole matrix at one commit ([#40](https://github.com/dbabi/sandbox-bench/issues/40)), once the VM stops dying during nested KVM bursts ([#32](https://github.com/dbabi/sandbox-bench/issues/32)).
2. [Install and run anywhere](https://github.com/dbabi/sandbox-bench/milestone/2): Linux hosts, `sbbench doctor` and a quickstart timed at 5 minutes ([#90](https://github.com/dbabi/sandbox-bench/issues/90) to [#94](https://github.com/dbabi/sandbox-bench/issues/94)).
3. [Bare metal and more runtimes](https://github.com/dbabi/sandbox-bench/milestone/3): the bare-metal x86 matrix, with Kata and the jailer ([#12](https://github.com/dbabi/sandbox-bench/issues/12)).
4. [Results others can compare and trust](https://github.com/dbabi/sandbox-bench/milestone/4): a schema, `sbbench compare`, and the nested-cost question ([#95](https://github.com/dbabi/sandbox-bench/issues/95), [#13](https://github.com/dbabi/sandbox-bench/issues/13)).
5. [Benchmark and first release](https://github.com/dbabi/sandbox-bench/milestone/5): the outside review and the signed release ([#99](https://github.com/dbabi/sandbox-bench/issues/99), [#100](https://github.com/dbabi/sandbox-bench/issues/100)).

## Blocked / needs the owner

- The VM on this Mac dies during nested KVM work, on a Hypervisor.framework assertion ([#32](https://github.com/dbabi/sandbox-bench/issues/32)). It died again on 2026-11-30 in a sequential flame.sh run, on the 16th Firecracker restore. It needs an Apple Feedback report with one crash file (about 5 min), or a Mac restart to see whether the crash rate drops.
- The bare-metal x86 runs need the spare PC set up ([#12](https://github.com/dbabi/sandbox-bench/issues/12), [#41](https://github.com/dbabi/sandbox-bench/issues/41)).
- CodeQL, Dependabot alerts and the squash message are repo settings ([#47](https://github.com/dbabi/sandbox-bench/issues/47)), about 5 min.
- May a record run wait for a window with no other VM on the Mac ([#45](https://github.com/dbabi/sandbox-bench/issues/45))? The default is no, and hostload.txt logs the VM count. About 1 min.

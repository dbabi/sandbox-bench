# Status

As of 2026-11-30, at d3ed426.

## Works

- **VM.** `hack/vm.sh` creates the Lima VM (vz, nested virtualization, 4 vCPUs, 6 GiB). It mounts the checkout read-only and `results/` writable. `hack/provision.sh` installs pinned, checksum-verified runc, crun, gVisor and Firecracker builds and images.
- **Harness.** `sbbench` times startup phases and measures density for:
  - runc and crun, optionally with Docker's default seccomp profile
  - runsc, on both the systrap and KVM platforms
  - Firecracker cold boot, snapshot restore from a file or through userfaultfd, and a guest over vsock with or without a serial console
  - a full Lima VM

  Timeouts count as censored samples. `density -ksm` measures density with KSM page merging.
- **Runs.** `results/2026-11-29-m5-nested/` is the full matrix on an M5 Pro with nested virtualization. Focused runs from 2026-11-30 add the Firecracker exec rerun, seccomp, userfaultfd, KSM, vsock and off-CPU flame graphs. When the VM dies, `hack/bench-resume.sh` restarts it, and `bench.sh` resumes the run block by block. [`results/README.md`](results/README.md) lists every run, with its commit and state.
- **Checks.** `hack/check.sh` passes, and CI runs it on every PR: unit tests on arm64 and amd64, plus lint. `bench.yml` runs the container rows every Monday on a GitHub arm64 runner. CI fails on a test skip that `hack/testdata/ci-skips.txt` does not list, and on a pull request that changes a committed run. The root-only integration test passes in the VM for every runtime.
- **Process.** Every change goes through an issue and a squash-merged PR. `main` requires the `test` and `lint` checks.

## Next

Each item is a milestone, and every open issue belongs to one.

1. [Experiments on the nested M5](https://github.com/dbabi/sandbox-bench/milestone/1): rerun the whole matrix at one commit ([#40](https://github.com/dbabi/sandbox-bench/issues/40)), once the VM stops dying during nested KVM bursts ([#32](https://github.com/dbabi/sandbox-bench/issues/32)).
2. [Bare-metal x86](https://github.com/dbabi/sandbox-bench/milestone/2): absolute numbers without nesting ([#12](https://github.com/dbabi/sandbox-bench/issues/12)).
3. [The nested cost](https://github.com/dbabi/sandbox-bench/milestone/3): find why a process on a Firecracker guest's serial console pays about 1 ms per syscall, and why Python's start in a nested guest takes 1 s ([#13](https://github.com/dbabi/sandbox-bench/issues/13)). Syscalls themselves are native speed over vsock.

## Blocked / needs the owner

- The VM on this Mac dies within seconds of bursts of nested KVM starts, on a Hypervisor.framework assertion ([#32](https://github.com/dbabi/sandbox-bench/issues/32)). It needs an Apple Feedback report with one crash file (about 5 min), or a Mac restart to see whether the crash rate drops.
- The bare-metal x86 runs need the spare PC set up ([#12](https://github.com/dbabi/sandbox-bench/issues/12), [#41](https://github.com/dbabi/sandbox-bench/issues/41)).
- CodeQL, Dependabot alerts and the squash message are repo settings ([#47](https://github.com/dbabi/sandbox-bench/issues/47)), about 5 min.

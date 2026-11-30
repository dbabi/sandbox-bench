# Status

## Works

- **VM.** `hack/vm.sh` creates the Lima VM (vz, nested virtualization, 4 vCPUs, 6 GiB). It mounts the checkout read-only and `results/` writable. `hack/provision.sh` installs pinned, checksum-verified runc, crun, gVisor and Firecracker builds and images.
- **Harness.** `sbbench` times startup phases and measures density for:
  - runc and crun
  - runsc, on both the systrap and KVM platforms
  - Firecracker cold boot and snapshot restore
  - a full Lima VM

  Timeouts count as censored samples.
- **Runs.** `results/2026-11-29-m5-nested/` is the full matrix on an M5 Pro with nested virtualization. `results/2026-11-30-m5-nested-fc-exec/` reruns Firecracker's first exec as a real process.
- **Checks.** `hack/check.sh` passes, and CI runs it on every PR: unit tests on arm64 and amd64, plus lint. The root-only integration test passes in the VM for every runtime.
- **Process.** Every change goes through an issue and a squash-merged PR. `main` requires the `test` and `lint` checks.

## Next

1. Bare-metal x86 runs ([#12](https://github.com/dbabi/sandbox-bench/issues/12)).
2. Find why a process on a Firecracker guest's serial console pays about 1 ms per syscall, and why Python's start in a nested guest takes 1 s ([#13](https://github.com/dbabi/sandbox-bench/issues/13)). Syscalls themselves are native speed over vsock.
3. Show `stop_err` and `teardown_overlap` in the report, and fix the density memory views ([#11](https://github.com/dbabi/sandbox-bench/issues/11)).

## Blocked / needs the owner

- The bare-metal x86 runs need the spare PC set up ([#12](https://github.com/dbabi/sandbox-bench/issues/12)).

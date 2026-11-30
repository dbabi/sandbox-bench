# Status

## Works

- **VM.** The Lima VM (vz, nested virtualization, 4 vCPUs, 6 GiB) comes up with `hack/vm.sh`. `hack/provision.sh` provisions it with pinned runc, crun, gVisor and Firecracker builds and images.
- **Harness.** `sbbench` times startup phases and measures density for:
  - runc and crun
  - runsc, on both the systrap and KVM platforms
  - Firecracker cold boot and snapshot restore
  - a full Lima VM
- **The first full run:** [`results/2026-11-29-m5-nested/`](results/2026-11-29-m5-nested/), an M5 Pro with nested virtualization. It holds the latency matrix, density for six runtimes, flame graphs for five, a KVM-exit trace, nested syscall probes and the Lima baseline.
- **Checks.** `hack/check.sh` passes: gofmt, go vet, `go test -race`, shellcheck and docs-lint. A root-only integration test passes in the VM for every runtime.
- **CI.** CI runs unit tests on arm64 and amd64, plus lint.

## Next

1. Bare-metal x86 runs on a spare PC.
2. Root-cause the nested syscall cost (see the README's Caveats).
3. Container benchmark runs in CI.

## Blocked / needs the owner

- The bare-metal x86 runs need the spare PC set up.

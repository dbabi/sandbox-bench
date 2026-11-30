#!/usr/bin/env bash
# Create and start the sandbox-bench Lima VM on the macOS host, mounting this checkout at /bench.
# The VM sees the checkout read-only; only results/ is writable, at /bench/results (vm/lima.yaml).
#   hack/vm.sh          create (first time) and start
# Check free memory first: the VM takes 6 GiB.
set -euo pipefail
repo=$(cd "$(dirname "$0")/.." && pwd -P)
# Capture the list before grep: in a pipe, grep -q can exit early and kill limactl with SIGPIPE,
# and pipefail then reports an existing VM as missing. A failed list falls through to create.
vms=$(limactl list -q 2>/dev/null || true)
if ! grep -qx sandbox-bench <<<"$vms"; then
  limactl create --name sandbox-bench --tty=false \
    --set ".mounts[0].location = \"$repo\" | .mounts[1].location = \"$repo/results\"" "$repo/vm/lima.yaml"
fi
limactl start sandbox-bench --tty=false
# A VM keeps the mounts it was created with, so check what it has, not what vm/lima.yaml says.
limactl shell sandbox-bench -- sh -c 'test -d /bench/hack && ! test -w /bench/hack && mountpoint -q /bench/results' || {
  echo "vm.sh: the VM must mount /bench read-only and results/ writable at /bench/results (vm/lima.yaml)." >&2
  echo "vm.sh: a VM created from an older vm/lima.yaml keeps its old mounts: stop it and fix them with limactl edit." >&2
  exit 1
}

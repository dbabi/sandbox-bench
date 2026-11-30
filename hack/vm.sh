#!/usr/bin/env bash
# Create and start the sandbox-bench Lima VM on the macOS host, mounting this checkout at /bench.
#   hack/vm.sh          create (first time) and start
# Check free memory first: the VM takes 6 GiB.
set -euo pipefail
repo=$(cd "$(dirname "$0")/.." && pwd -P)
if ! limactl list -q 2>/dev/null | grep -qx sandbox-bench; then
  limactl create --name sandbox-bench --tty=false --set ".mounts[0].location = \"$repo\"" "$repo/vm/lima.yaml"
fi
limactl start sandbox-bench --tty=false
limactl shell sandbox-bench -- test -d /bench/hack

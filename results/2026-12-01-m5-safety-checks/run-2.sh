#!/usr/bin/env bash
# Part 2 of the safety checks: the empty network namespace in the OCI bundle, on the macOS host,
# and the network devices a Firecracker guest sees, live in the Lima VM. Appends its own block
# to commands.txt. Run on the Mac, from the checkout:
#   results/2026-12-01-m5-safety-checks/run-2.sh
set -euo pipefail
# bash reads a script while it runs it. The braces make it read all of this one first.
{
dir=$(cd "$(dirname "$0")" && pwd -P)
root=$(cd "$dir/../.." && pwd -P)
cd "$root"
CMDS=$dir/commands.txt
if [[ -e $dir/tests-2.txt ]]; then
  echo "run-2.sh: $dir already has part 2" >&2
  exit 1
fi
echo "# safety checks, part 2, started $(date -u +%FT%TZ)" >> "$CMDS"
# shellcheck disable=SC2317,SC2329 # the EXIT trap runs it
finish() {
  local rc=$?
  echo "# finished $(date -u +%FT%TZ) status=$rc" >> "$CMDS"
}
trap finish EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM
echo "# commit $(git describe --always --dirty), $(go version), on the macOS host" >> "$CMDS"
shasum -a 256 "$dir/run-2.sh" bin/sbbench-linux-arm64 | sed "s|$root/||; s/^/# sha256 /" >> "$CMDS"
run_to() { local f=$1; shift; echo "$* > ${f##*/}" >> "$CMDS"; "$@" > "$f" 2>&1; }
run_to "$dir/tests-2.txt" go test -count=1 -v -run 'TestSpecShape' ./internal/oci
limactl start sandbox-bench > /dev/null 2>&1
echo "limactl start sandbox-bench" >> "$CMDS"
# One Firecracker guest: its /proc/net/dev must list the loopback device only.
run_to "$dir/guest-netdev.txt" limactl shell sandbox-bench -- sudo /bench/bin/sbbench-linux-arm64 guest-exec -runtime firecracker-vsock -timeout 120s -- cat /proc/net/dev
limactl stop sandbox-bench > /dev/null 2>&1
echo "limactl stop sandbox-bench" >> "$CMDS"
# Only the header lines and lo: no eth or other device.
[[ $(grep -c ':' "$dir/guest-netdev.txt") -ge 1 ]] && ! grep -Eq '^ *(eth|ens|enp|tap|veth)[^:]*:' "$dir/guest-netdev.txt"
exit
}

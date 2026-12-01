#!/usr/bin/env bash
# #81: which sandboxes the kernel's speculative store bypass mitigation covers, under runc and
# crun, with and without Docker's seccomp profile. Runs in the Lima VM as root:
#   sudo /bench/results/2026-12-01-m5-nested-seccomp-ssb/run.sh
# It writes filter.jsonl (each record has the init's status lines), the kernel's mitigation
# policy and env.json beside itself, and ends commands.txt with "# finished <UTC> status=<rc>".
set -euo pipefail
# bash reads a script while it runs it. The braces make it read all of this one first.
{
dir=$(cd "$(dirname "$0")" && pwd -P)
root=$(cd "$dir/../.." && pwd -P)
CMDS=$dir/commands.txt
if [[ -e $dir/filter.jsonl ]]; then
  echo "run.sh: $dir already has results" >&2
  exit 1
fi
exec 9>/run/sandbox-bench.lock # the measuring lock of bench.sh and flame.sh (#45)
if ! flock -n 9; then
  echo "run.sh: another measuring run holds the VM" >&2
  exit 1
fi
tmp=$(mktemp -d /tmp/sandbox-bench-ssb.XXXXXX)
B=$tmp/sbbench-linux-arm64
cp "$root/bin/sbbench-linux-arm64" "$B"
echo "# seccomp ssb run started $(date -u +%FT%TZ)" >> "$CMDS"
# shellcheck disable=SC2317,SC2329 # the EXIT trap runs it
finish() {
  local rc=$?
  echo "# finished $(date -u +%FT%TZ) status=$rc" >> "$CMDS"
  rm -rf "$tmp"
}
trap finish EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM
echo "# $B is a copy of $root/bin/sbbench-linux-arm64" >> "$CMDS"
sha256sum "$B" "$dir/run.sh" | sed 's/^/# sha256 /' >> "$CMDS"
run() { echo "$*" >> "$CMDS"; "$@"; }
run_to() { local f=$1; shift; echo "$* > $f" >> "$CMDS"; "$@" > "$f"; }
run_to "$dir/env.json" "$B" env
run_to "$dir/vulnerabilities.txt" grep -r . /sys/devices/system/cpu/vulnerabilities/
for rt in runc crun; do
  run "$B" filter -runtime "$rt" -out "$dir/filter.jsonl"
  run "$B" filter -runtime "$rt" -seccomp default -out "$dir/filter.jsonl"
done
exit
}

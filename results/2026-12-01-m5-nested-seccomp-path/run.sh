#!/usr/bin/env bash
# #83: the path that getppid and personality(0xffffffff) take through each runtime's seccomp
# filter, the dumped filters, and getppid in 10 interleaved blocks per variant, for runc's
# spread. Runs in the Lima VM as root, after provision.sh has made the getppid rootfs:
#   sudo /bench/results/2026-12-01-m5-nested-seccomp-path/run.sh
# It writes filter.jsonl, <runtime>-filter.txt, latency.jsonl, env.json and report.md beside itself. commands.txt
# gets every command, and ends with "# finished <UTC> status=<rc>".
set -euo pipefail
# bash reads a script while it runs it. The braces make it read all of this one first.
{
dir=$(cd "$(dirname "$0")" && pwd -P)
root=$(cd "$dir/../.." && pwd -P)
CMDS=$dir/commands.txt
if [[ -e $dir/latency.jsonl || -e $dir/filter.jsonl ]]; then
  echo "run.sh: $dir already has results" >&2
  exit 1
fi
exec 9>/run/sandbox-bench.lock # the measuring lock of bench.sh and flame.sh (#45)
if ! flock -n 9; then
  echo "run.sh: another measuring run holds the VM" >&2
  exit 1
fi
tmp=$(mktemp -d /tmp/sandbox-bench-sc.XXXXXX)
B=$tmp/sbbench-linux-arm64
cp "$root/bin/sbbench-linux-arm64" "$B"
echo "# seccomp path run started $(date -u +%FT%TZ)" >> "$CMDS"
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
sha256sum "$B" "$dir/run.sh" /var/lib/sandbox-bench/images/getppid/rootfs/sb-getppid | sed 's/^/# sha256 /' >> "$CMDS"
run() { echo "$*" >> "$CMDS"; "$@"; }
run_to() { local f=$1; shift; echo "$* > $f" >> "$CMDS"; "$@" > "$f"; }
run_to "$dir/env.json" "$B" env
# The filters: without -seccomp as the control, then with Docker's default profile.
for rt in runc crun; do
  run "$B" filter -runtime "$rt" -out "$dir/filter.jsonl"
  run "$B" filter -runtime "$rt" -seccomp default -dump "$dir/$rt-filter.txt" -out "$dir/filter.jsonl"
done
# 10,000,000 getppid calls per start, with and without the profile, in 10 interleaved blocks of 10.
for round in 1 2 3 4 5 6 7 8 9 10; do
  echo "# round $round" >> "$CMDS"
  for rt in runc crun; do
    run "$B" run -runtime "$rt" -workload getppid -n 10 -warmup 1 -timeout 180s -out "$dir/latency.jsonl"
    run "$B" run -runtime "$rt" -workload getppid -n 10 -warmup 1 -timeout 180s -seccomp default -out "$dir/latency.jsonl"
  done
done
run_to "$dir/report.md" "$B" report "$dir/latency.jsonl"
exit
}

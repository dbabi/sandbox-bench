#!/usr/bin/env bash
# #20: runc and crun with and without Docker's default seccomp profile, interleaved, on the
# exec, python and syscalls workloads; plus a check that the filter is really installed.
# In the VM as root: sudo /bench/results/2026-11-30-m5-nested-seccomp-2/run.sh
set -euo pipefail
OUT=/bench/results/2026-11-30-m5-nested-seccomp-2; C=$OUT/commands.txt
tmp=$(mktemp -d /tmp/sandbox-bench-sc.XXXXXX); cp /bench/bin/sbbench-linux-arm64 "$tmp/"; S=$tmp/sbbench-linux-arm64
trap 'echo "# finished $(date -u +%FT%TZ) status=$?" >> "$C"; rm -rf "$tmp"' EXIT
{ echo "# seccomp run started $(date -u +%FT%TZ)"; sha256sum "$S" "$0" | sed 's/^/# sha256 /'; } >> "$C"
r() { echo "$*" >> "$C"; "$@"; }
r "$S" env > "$OUT/env.json"
# Is the filter installed? Hold one sandbox idle and read its init's seccomp state.
"$S" density -runtime runc -workload python -max 1 -settle 15s -seccomp default -timeout 180s -out "$OUT/check.jsonl" 2> "$OUT/check.txt" &
d=$!; sleep 8
cat /sys/fs/cgroup/sandbox-bench/*/cgroup.procs 2>/dev/null | while read -r p; do
  echo "# pid $p $(cat /proc/"$p"/comm): $(grep -E '^Seccomp' /proc/"$p"/status | tr '\n' ' ')" >> "$C"
done
wait "$d"
for round in 1 2 3; do
  for w in exec python syscalls; do
    for rt in runc crun; do
      r "$S" run -runtime "$rt" -workload "$w" -n 10 -warmup 1 -timeout 180s -out "$OUT/latency.jsonl"
      r "$S" run -runtime "$rt" -workload "$w" -n 10 -warmup 1 -timeout 180s -seccomp default -out "$OUT/latency.jsonl"
    done
  done
  echo "# round $round done $(date -u +%T)" >> "$C"
done
r "$S" report "$OUT/latency.jsonl" > "$OUT/report.md"

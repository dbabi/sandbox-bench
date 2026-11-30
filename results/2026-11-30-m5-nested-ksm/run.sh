#!/usr/bin/env bash
# #18: density of idle python REPLs with KSM off and on, for runc, crun and runsc.
# Records ksmd's CPU time per -ksm run and the KSM settings before and after the whole run.
# In the VM as root: sudo /bench/results/2026-11-30-m5-nested-ksm/run.sh
set -euo pipefail
OUT=/bench/results/2026-11-30-m5-nested-ksm; C=$OUT/commands.txt
tmp=$(mktemp -d /tmp/sandbox-bench-ksm.XXXXXX); cp /bench/bin/sbbench-linux-arm64 "$tmp/"; S=$tmp/sbbench-linux-arm64
K=/sys/kernel/mm/ksm
settings() { for f in run pages_to_scan sleep_millisecs; do printf '%s=%s ' "$f" "$(cat "$K/$f")"; done; }
trap 'echo "# KSM settings at the end: $(settings)" >> "$C"; echo "# finished $(date -u +%FT%TZ) status=$?" >> "$C"; rm -rf "$tmp"' EXIT
{ echo "# ksm run started $(date -u +%FT%TZ)"; sha256sum "$S" "$0" | sed 's/^/# sha256 /'; echo "# KSM settings at the start: $(settings)"; } >> "$C"
r() { echo "$*" >> "$C"; "$@"; }
ksmd_cpu() { # utime+stime of ksmd, in clock ticks
  awk '{print $14 + $15}' "/proc/$(pgrep -x ksmd)/stat"
}
r "$S" env > "$OUT/env.json"
for rt in runc crun runsc; do
  r "$S" density -runtime "$rt" -workload python -max 40 -settle 10s -timeout 180s -out "$OUT/density.jsonl" 2>> "$OUT/density.txt"
  a=$(ksmd_cpu)
  r "$S" density -runtime "$rt" -workload python -max 40 -settle 10s -ksm -timeout 180s -out "$OUT/density.jsonl" 2>> "$OUT/density.txt"
  b=$(ksmd_cpu)
  echo "# ksmd CPU during $rt -ksm: $(( b - a )) ticks at $(getconf CLK_TCK) per second" >> "$C"
done
r "$S" report "$OUT/density.jsonl" > "$OUT/report.md"

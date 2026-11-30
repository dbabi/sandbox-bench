#!/usr/bin/env bash
# On-CPU flame graphs of sandbox startup, one per runtime (python workload).
# Runs inside the VM as root after bench.sh, so perf does not skew the timed runs:
#   sudo /bench/hack/flame.sh <run-name>
set -euo pipefail
name=${1:?usage: flame.sh <run-name>}
B=/bench/bin/sbbench-linux-arm64
FG=/var/lib/sandbox-bench/FlameGraph
OUT=/bench/results/$name/flame
mkdir -p "$OUT"
data=$(mktemp /tmp/sandbox-bench-perf.XXXXXX)
trap 'rm -f "$data"' EXIT
for rt in runc crun runsc runsc-kvm firecracker-restore; do
  cmd=(perf record -q -F 997 -a -g -o "$data" -- "$B" run -runtime "$rt" -workload python -n 20 -warmup 1 -timeout 180s -out "$OUT/$rt.jsonl")
  echo "${cmd[*]}" >> "$OUT/commands.txt"
  "${cmd[@]}"
  # Drop idle-loop samples: they are CPUs waiting, not startup work.
  perf script -i "$data" 2>/dev/null | "$FG/stackcollapse-perf.pl" | grep -v '^swapper' > "$OUT/$rt.folded"
  "$FG/flamegraph.pl" --title "sandbox start: $rt (python REPL, 20 starts, on-CPU, whole VM)" \
    --width 1400 "$OUT/$rt.folded" > "$OUT/$rt-python.svg"
  # Top processes by on-CPU samples, for the README.
  awk '{n=$NF; s=$0; sub(/ [0-9]+$/, "", s); sub(/;.*/, "", s); c[s]+=n; t+=n} END {for (k in c) printf "%6.2f%% %s\n", 100*c[k]/t, k}' "$OUT/$rt.folded" \
    | sort -rn | head -12 > "$OUT/$rt-top.txt"
  gzip -f "$OUT/$rt.folded"
done
echo "flame graphs in $OUT"

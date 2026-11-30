#!/usr/bin/env bash
# On-CPU flame graphs of sandbox startup, one per runtime (python workload).
# Runs inside the VM as root after bench.sh, so perf does not skew the timed runs:
#   sudo /bench/hack/flame.sh <run-name>
# A run whose flame/ already has results is refused; `sudo SANDBOX_BENCH_APPEND=1 ...` adds to them.
set -euo pipefail
name=${1:?usage: flame.sh <run-name>}
root=$(cd "$(dirname "$0")/.." && pwd -P)  # /bench in the VM
B=$root/bin/sbbench-linux-arm64
FG=/var/lib/sandbox-bench/FlameGraph
OUT=$root/results/$name/flame
# A second run would append to the JSONL files and overwrite the rest.
if [[ ${SANDBOX_BENCH_APPEND:-} != 1 && -n $(find "$OUT" -mindepth 1 -maxdepth 1 2>/dev/null) ]]; then
  echo "flame.sh: $OUT already has results; use a new run name, or SANDBOX_BENCH_APPEND=1 to add to them" >&2
  exit 1
fi
mkdir -p "$OUT"
data=$(mktemp /tmp/sandbox-bench-perf.XXXXXX)
trap 'rm -f "$data" "$data.old"' EXIT  # perf record keeps the previous recording as .old
post() { # the folded stacks, flame graph and top list of runtime $rt, from its recording
  # Drop idle-loop samples: they are CPUs waiting, not startup work.
  perf script -i "$data" 2>/dev/null | "$FG/stackcollapse-perf.pl" | grep -v '^swapper' > "$OUT/$rt.folded"
  "$FG/flamegraph.pl" --title "sandbox start: $rt (python REPL, 20 starts, on-CPU, whole VM)" \
    --width 1400 "$OUT/$rt.folded" > "$OUT/$rt-python.svg"
  # Top processes by on-CPU samples, for the README.
  awk '{n=$NF; s=$0; sub(/ [0-9]+$/, "", s); sub(/;.*/, "", s); c[s]+=n; t+=n} END {for (k in c) printf "%6.2f%% %s\n", 100*c[k]/t, k}' "$OUT/$rt.folded" \
    | sort -rn | head -12 > "$OUT/$rt-top.txt"
  gzip -f "$OUT/$rt.folded"
}
{
  sha256sum "$B" | sed 's/^/# sha256 /'
  echo "# after each perf record: post, with rt its runtime, data=$data, FG=$FG and OUT=$OUT"
  declare -f post | sed 's/ *$//'
} >> "$OUT/commands.txt"
for rt in runc crun runsc runsc-kvm firecracker-restore; do
  cmd=(perf record -q -F 997 -a -g -o "$data" -- "$B" run -runtime "$rt" -workload python -n 20 -warmup 1 -timeout 180s -out "$OUT/$rt.jsonl")
  echo "${cmd[*]}" >> "$OUT/commands.txt"
  "${cmd[@]}"
  post
done
echo "flame graphs in $OUT"

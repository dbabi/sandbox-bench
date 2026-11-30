#!/usr/bin/env bash
# Flame graphs of sandbox startup, one per runtime (python workload). By default they are on-CPU,
# from perf. With offcpu they are off-CPU, from bpftrace (hack/offcpu.bt): where the processes of
# the same 20 starts wait. Runs inside the VM as root after bench.sh, so the profilers do not skew
# the timed runs:
#   sudo /bench/hack/flame.sh <run-name> [offcpu]
# A run whose flame/ already has results is refused; `sudo SANDBOX_BENCH_APPEND=1 ...` adds to them.
set -euo pipefail
name=${1:?usage: flame.sh <run-name> [offcpu]}
mode=${2:-}  # empty for on-CPU
if [[ -n $mode && $mode != offcpu ]]; then echo "usage: flame.sh <run-name> [offcpu]" >&2; exit 2; fi
root=$(cd "$(dirname "$0")/.." && pwd -P)  # /bench in the VM
B=$root/bin/sbbench-linux-arm64
FG=/var/lib/sandbox-bench/FlameGraph
OUT=$root/results/$name/flame
RUNTIMES=(runc crun runsc runsc-kvm firecracker-restore)
if [[ $mode == offcpu && $B$OUT == *' '* ]]; then
  echo "flame.sh: offcpu needs paths without spaces, as bpftrace -c splits its command at them: $OUT" >&2
  exit 1
fi
# A second run would append to the JSONL files and overwrite the rest. The off-CPU files all have
# offcpu in their names, so offcpu checks for those only, and can follow the on-CPU run.
if [[ ${SANDBOX_BENCH_APPEND:-} != 1 && -n $(find "$OUT" -mindepth 1 -maxdepth 1 -name "*$mode*" 2>/dev/null) ]]; then
  echo "flame.sh: $OUT already has ${mode:+off-CPU }results; use a new run name, or SANDBOX_BENCH_APPEND=1 to add to them" >&2
  exit 1
fi
mkdir -p "$OUT"
if [[ $mode == offcpu ]]; then
  data=$(mktemp /tmp/sandbox-bench-offcpu.XXXXXX)
  trap 'rm -f "$data"' EXIT
  post_offcpu() { # the folded stacks, top list and flame graph of runtime $rt, from its bpftrace output
    awk -f "$root/hack/offcpu-fold.awk" "$data" | LC_ALL=C sort > "$OUT/$rt-offcpu.folded"
    if [[ ! -s $OUT/$rt-offcpu.folded ]]; then
      { echo "flame.sh: no off-CPU stacks for $rt; the bpftrace output begins:"; head -20 "$data"; } >&2
      exit 1
    fi
    # Top processes by off-CPU time, for the README.
    awk '{n=$NF; s=$0; sub(/ [0-9]+$/, "", s); sub(/;.*/, "", s); c[s]+=n; t+=n} END {for (k in c) printf "%6.2f%% %s\n", 100*c[k]/t, k}' "$OUT/$rt-offcpu.folded" \
      | sort -rn | head -12 > "$OUT/$rt-offcpu-top.txt"
    "$FG/flamegraph.pl" --title "sandbox start: $rt (python REPL, 20 starts, off-CPU, the processes sbbench starts)" \
      --colors=io --countname=us --width 1400 "$OUT/$rt-offcpu.folded" > "$OUT/$rt-python-offcpu.svg"
    gzip -f "$OUT/$rt-offcpu.folded"
  }
  {
    bpftrace --version | sed 's/^/# /'
    sha256sum "$B" "$root/hack/offcpu.bt" "$root/hack/offcpu-fold.awk" | sed 's/^/# sha256 /'
    echo "# after each bpftrace run: post_offcpu, with rt its runtime, data=$data, root=$root, FG=$FG and OUT=$OUT"
    declare -f post_offcpu | sed 's/ *$//'
  } >> "$OUT/commands.txt"
  for rt in "${RUNTIMES[@]}"; do
    run="$B run -runtime $rt -workload python -n 20 -warmup 1 -timeout 180s -out $OUT/$rt-offcpu.jsonl"
    echo "bpftrace -o $data -c '$run' $root/hack/offcpu.bt" >> "$OUT/commands.txt"
    bpftrace -o "$data" -c "$run" "$root/hack/offcpu.bt"
    # bpftrace exits 0 whatever its command did, so offcpu.bt prints sbbench's exit status.
    if ! grep -qx 'command exit 0' "$data"; then
      echo "flame.sh: sbbench failed for $rt: $(grep -m1 '^command exit' "$data" || echo 'no exit status')" >&2
      exit 1
    fi
    post_offcpu
  done
  echo "off-CPU flame graphs in $OUT"
  exit
fi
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
for rt in "${RUNTIMES[@]}"; do
  cmd=(perf record -q -F 997 -a -g -o "$data" -- "$B" run -runtime "$rt" -workload python -n 20 -warmup 1 -timeout 180s -out "$OUT/$rt.jsonl")
  echo "${cmd[*]}" >> "$OUT/commands.txt"
  "${cmd[@]}"
  post
done
echo "flame graphs in $OUT"

#!/usr/bin/env bash
# Flame graphs of sandbox startup, one per runtime (python workload). By default they are on-CPU,
# from perf. With offcpu they are off-CPU, from bpftrace (hack/offcpu.bt): where the processes of
# the same 20 starts wait. Runs inside the VM as root after bench.sh, so the profilers do not skew
# the timed runs:
#   sudo /bench/hack/flame.sh <run-name> [offcpu]
# A run whose flame/ already has results is refused; `sudo SANDBOX_BENCH_APPEND=1 ...` adds to them.
# It runs copies of the binary and the off-CPU helpers, writes flame/env.json (env-offcpu.json
# with offcpu), and ends flame/commands.txt with "# finished <UTC> status=<rc>", as bench.sh does.
set -euo pipefail
# bash reads a script while it runs it. The braces make it read all of this one first,
# so editing the file during a run cannot change the run; the exit keeps it from reading on.
{
name=${1:?usage: flame.sh <run-name> [offcpu]}
mode=${2:-}  # empty for on-CPU
if [[ -n $mode && $mode != offcpu ]]; then echo "usage: flame.sh <run-name> [offcpu]" >&2; exit 2; fi
root=$(cd "$(dirname "$0")/.." && pwd -P)  # /bench in the VM
FG=/var/lib/sandbox-bench/FlameGraph
OUT=$root/results/$name/flame
CMDS=$OUT/commands.txt
RUNTIMES=(runc crun runsc runsc-kvm firecracker-restore)
if [[ $mode == offcpu && $OUT == *' '* ]]; then
  echo "flame.sh: offcpu needs paths without spaces, as bpftrace -c splits its command at them: $OUT" >&2
  exit 1
fi
# A second run would append to the JSONL files and overwrite the rest. The off-CPU files all have
# offcpu in their names, so offcpu checks for those only, and can follow the on-CPU run.
if [[ ${SANDBOX_BENCH_APPEND:-} != 1 && -n $(find "$OUT" -mindepth 1 -maxdepth 1 -name "*$mode*" 2>/dev/null) ]]; then
  echo "flame.sh: $OUT already has ${mode:+off-CPU }results; use a new run name, or SANDBOX_BENCH_APPEND=1 to add to them" >&2
  exit 1
fi
# One measuring run at a time in the VM: bench.sh, flame.sh and the integration test take this
# lock, and hold it until they exit. A sandbox that outlives its run keeps it held too.
lock=${SANDBOX_BENCH_LOCK:-/run/sandbox-bench.lock}  # shortcut: the tests point it at a temp file
exec 9>"$lock"
if ! flock -n 9; then
  echo "flame.sh: another measuring run holds the VM ($lock), or a sandbox it started still runs" >&2
  exit 1
fi
mkdir -p "$OUT"
# Run copies of the binary and the helpers, so a rebuild or an edit on the Mac during the run cannot
# change them. The profiler output goes in the same directory, which every exit removes.
tmp=$(mktemp -d /tmp/sandbox-bench-flame.XXXXXX)
B=$tmp/sbbench-linux-arm64
cp "$root/bin/sbbench-linux-arm64" "$B"
if [[ $mode == offcpu ]]; then cp "$root/hack/offcpu.bt" "$root/hack/offcpu-fold.awk" "$tmp/"; fi
echo "# flame.sh $name${mode:+ $mode} started $(date -u +%FT%TZ)" >> "$CMDS"
# From here on every exit, also a failed or killed run, ends commands.txt with the finished line.
# shellcheck disable=SC2317,SC2329 # the EXIT trap runs it
finish() {
  local rc=$?  # the script's exit status
  echo "# finished $(date -u +%FT%TZ) status=$rc" >> "$CMDS"
  rm -rf "$tmp"
}
trap finish EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM
echo "# $B is a copy of $root/bin/sbbench-linux-arm64" >> "$CMDS"
envfile=$OUT/env${mode:+-$mode}.json  # the off-CPU files all have offcpu in their names
echo "$B env > $envfile" >> "$CMDS"
"$B" env > "$envfile"
if [[ $mode == offcpu ]]; then
  data=$tmp/offcpu.out
  post_offcpu() { # the folded stacks, top list and flame graph of runtime $rt, from its bpftrace output
    awk -f "$tmp/offcpu-fold.awk" "$data" | LC_ALL=C sort > "$OUT/$rt-offcpu.folded"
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
    sha256sum "$B" "$tmp/offcpu.bt" "$tmp/offcpu-fold.awk" "$root/hack/flame.sh" | sed 's/^/# sha256 /'
    echo "# after each bpftrace run: post_offcpu, with rt its runtime, data=$data, tmp=$tmp, FG=$FG and OUT=$OUT"
    declare -f post_offcpu | sed 's/ *$//'
  } >> "$CMDS"
  for rt in "${RUNTIMES[@]}"; do
    run="$B run -runtime $rt -workload python -n 20 -warmup 1 -timeout 180s -out $OUT/$rt-offcpu.jsonl"
    echo "bpftrace -o $data -c '$run' $tmp/offcpu.bt" >> "$CMDS"
    bpftrace -o "$data" -c "$run" "$tmp/offcpu.bt"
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
data=$tmp/perf.data  # perf record keeps the previous recording beside it, as perf.data.old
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
  sha256sum "$B" "$root/hack/flame.sh" | sed 's/^/# sha256 /'
  echo "# after each perf record: post, with rt its runtime, data=$data, FG=$FG and OUT=$OUT"
  declare -f post | sed 's/ *$//'
} >> "$CMDS"
for rt in "${RUNTIMES[@]}"; do
  cmd=(perf record -q -F 997 -a -g -o "$data" -- "$B" run -runtime "$rt" -workload python -n 20 -warmup 1 -timeout 180s -out "$OUT/$rt.jsonl")
  echo "${cmd[*]}" >> "$CMDS"
  "${cmd[@]}"
  post
done
echo "flame graphs in $OUT"
exit
}

#!/usr/bin/env bash
# Issue #32: does a guest clock step crash the Lima VM during Firecracker restores?
#   sudo crash-test.sh <mode> <n>
# mode: traced        restores under hack/offcpu.bt, timesyncd masked, no clock steps
#       traced-steps  the same, plus a 1 s forward clock step every 20 s
#       plain-steps   restores without tracing, plus the clock steps
# Prints one line per restore, so the last line shows where a crash hit.
set -euo pipefail
mode=${1:?mode}; n=${2:?n}
root=/bench; B=$root/bin/sbbench-linux-arm64
OUT=$root/results/2026-11-30-m5-nested-vm-crash; L=$OUT/$mode.log
systemctl mask --now systemd-timesyncd >/dev/null 2>&1 || true
echo "# $mode n=$n started $(date -u +%FT%T.%NZ) timesyncd=$(systemctl is-active systemd-timesyncd || true)" >> "$L"
stepper=
if [[ $mode == *steps ]]; then
  ( while :; do sleep 20; date -s "@$(( $(date +%s) + 1 ))" >/dev/null; echo "# clock step +1s at $(date -u +%FT%T.%NZ)" >> "$L"; done ) &
  stepper=$!
fi
trap '[[ -n $stepper ]] && kill "$stepper" 2>/dev/null; true' EXIT
for i in $(seq "$n"); do
  run="$B run -runtime firecracker-restore -workload python -n 1 -warmup 0 -timeout 180s -out $OUT/$mode.jsonl"
  if [[ $mode == traced* ]]; then
    data=$(mktemp /tmp/sandbox-bench-crash.XXXXXX)
    bpftrace -o "$data" -c "$run" "$root/hack/offcpu.bt" >/dev/null 2>&1
    rm -f "$data"
  else
    $run
  fi
  echo "restore $i ok $(date -u +%FT%T.%NZ)" >> "$L"
done
echo "# $mode finished $(date -u +%FT%T.%NZ)" >> "$L"

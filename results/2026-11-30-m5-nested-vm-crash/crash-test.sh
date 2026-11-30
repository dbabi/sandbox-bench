#!/usr/bin/env bash
# Issue #32: does a guest clock step crash the Lima VM during Firecracker restores?
#   sudo crash-test.sh <mode> <passes>
# Each pass is one bpftrace session (hack/offcpu.bt) around `sbbench run -n 20` of
# firecracker-restore, the pattern both crashes happened in; untraced modes run the same
# sbbench command alone.
# mode: traced        traced passes, timesyncd masked, no clock steps
#       traced-ntp    traced passes, timesyncd running (as during both crashes)
#       traced-steps  traced passes, timesyncd masked, a 1 s forward clock step every 20 s
#       plain-steps   untraced passes, plus the clock steps
# The JSONL gets one line per restore, so after a crash it shows where the VM died.
set -euo pipefail
mode=${1:?mode}; n=${2:?passes}; bt=${3:-}  # bt: another bpftrace script (bisect), default hack/offcpu.bt
root=/bench; B=$root/bin/sbbench-linux-arm64
OUT=$root/results/2026-11-30-m5-nested-vm-crash
bt=${bt:-$root/hack/offcpu.bt}
tag=$mode${3:+-$(basename "$bt" .bt)}
L=$OUT/$tag.log
if [[ $mode == traced-ntp ]]; then
  systemctl unmask systemd-timesyncd >/dev/null 2>&1 || true
  systemctl start systemd-timesyncd >/dev/null 2>&1 || true
else
  systemctl mask --now systemd-timesyncd >/dev/null 2>&1 || true
fi
echo "# $tag ($bt) n=$n started $(date -u +%FT%T.%NZ) timesyncd=$(systemctl is-active systemd-timesyncd || true)" >> "$L"
stepper=
if [[ $mode == *steps ]]; then
  ( while :; do sleep 20; date -s "@$(( $(date +%s) + 1 ))" >/dev/null; echo "# clock step +1s at $(date -u +%FT%T.%NZ)" >> "$L"; done ) &
  stepper=$!
fi
trap '[[ -n $stepper ]] && kill "$stepper" 2>/dev/null; true' EXIT
for i in $(seq "$n"); do
  run="$B run -runtime firecracker-restore -workload python -n 20 -warmup 0 -timeout 180s -out $OUT/$tag.jsonl"
  if [[ $mode == traced* ]]; then
    data=$(mktemp /tmp/sandbox-bench-crash.XXXXXX)
    bpftrace -o "$data" -c "$run" "$bt" >/dev/null 2>&1
    echo "pass $i $(grep -m1 '^command exit' "$data" || echo 'no exit line') $(date -u +%FT%T.%NZ)" >> "$L"
    rm -f "$data"
  else
    $run
    echo "pass $i ok $(date -u +%FT%T.%NZ)" >> "$L"
  fi
done
echo "# $tag finished $(date -u +%FT%T.%NZ)" >> "$L"

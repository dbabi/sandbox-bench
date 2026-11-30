#!/usr/bin/env bash
# macOS side of the #32 bisect: for each bpftrace variant, start the VM, run 3 traced passes
# (60 Firecracker restores) through crash-test.sh, and record whether the VM died.
# Restarts the VM after a crash (limactl stop -f; it is this project's own VM).
set -euo pipefail
cd "$(dirname "$0")"
L=$HOME/.lima/sandbox-bench/ha.stderr.log
out=bisect.txt
for v in ${VARIANTS:-fork-only switch-nostack switch-kstack}; do
  limactl start sandbox-bench --tty=false >/dev/null 2>&1
  base=$(grep -c VirtualMachineStateError "$L" || true)
  t0=$(date -u +%FT%TZ)
  limactl shell sandbox-bench -- sudo /bench/results/2026-11-30-m5-nested-vm-crash/crash-test.sh traced 3 "/bench/results/2026-11-30-m5-nested-vm-crash/bt/$v.bt" >/dev/null 2>&1 &
  sh=$!
  result=finished
  while kill -0 "$sh" 2>/dev/null; do
    if [ "$(grep -c VirtualMachineStateError "$L" || true)" -gt "${base:-0}" ]; then result=crashed; break; fi
    sleep 3
  done
  n=$(grep -c . "traced-$v.jsonl" 2>/dev/null || echo 0)
  echo "$v: $result after $n restores (started $t0, ended $(date -u +%FT%TZ))" | tee -a "$out"
  if [ "$result" = crashed ]; then
    kill "$sh" 2>/dev/null || true
    limactl stop -f sandbox-bench >/dev/null 2>&1
  fi
done
limactl stop sandbox-bench >/dev/null 2>&1 || limactl stop -f sandbox-bench >/dev/null 2>&1

#!/usr/bin/env bash
# macOS side, #32: boot the VM, stream the guest journal and kernel log to the Mac, and run
# offcpu.bt-traced Firecracker restore passes back to back for <seconds> (default 360) from boot.
# The streams keep the guest's last events if the VM dies. Restarts nothing; stops the VM at the end.
set -euo pipefail
cd "$(dirname "$0")"
secs=${1:-360}
L=$HOME/.lima/sandbox-bench/ha.stderr.log
limactl start sandbox-bench --tty=false >/dev/null 2>&1
boot=$(date -u +%s)
base=$(grep -c VirtualMachineStateError "$L" || true)
limactl shell sandbox-bench -- sudo journalctl -f -o short-monotonic --no-pager > soak-journal.txt 2>&1 &
j=$!
limactl shell sandbox-bench -- sudo dmesg -w --time-format=monotonic > soak-dmesg.txt 2>&1 &
d=$!
result=finished; passes=0
while [ $(( $(date -u +%s) - boot )) -lt "$secs" ]; do
  limactl shell sandbox-bench -- sudo /bench/results/2026-11-30-m5-nested-vm-crash/crash-test.sh traced 1 /bench/results/2026-11-30-m5-nested-vm-crash/bt/offcpu-control.bt >/dev/null 2>&1 || true
  passes=$((passes + 1))
  if [ "$(grep -c VirtualMachineStateError "$L" || true)" -gt "${base:-0}" ]; then result=crashed; break; fi
done
t=$(( $(date -u +%s) - boot ))
kill "$j" "$d" 2>/dev/null || true
echo "soak: $result after $passes passes, $t s after boot (offcpu-control.bt, $(date -u +%FT%TZ))" | tee -a bisect.txt
if [ "$result" = crashed ]; then limactl stop -f sandbox-bench >/dev/null 2>&1; else limactl stop sandbox-bench >/dev/null 2>&1; fi

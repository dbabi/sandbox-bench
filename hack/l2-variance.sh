#!/usr/bin/env bash
# One Firecracker guest (L2), four timed getppid loops in a row, to show how much the
# per-call cost moves within a single guest session. Runs inside the VM as root.
set -euo pipefail
S=/var/lib/sandbox-bench
cfg=$(mktemp /tmp/sandbox-bench-var.XXXXXX.json)
trap 'rm -f "$cfg"' EXIT
cat > "$cfg" <<J
{"boot-source":{"kernel_image_path":"$S/fc/vmlinux","boot_args":"console=ttyS0 reboot=k panic=1 pci=off quiet init=/sbin/sb-init sb.workload=python"},
 "drives":[{"drive_id":"rootfs","path_on_host":"$S/fc/rootfs.ext4","is_root_device":true,"is_read_only":true}],
 "machine-config":{"vcpu_count":1,"mem_size_mib":256}}
J
listcomp='import os,time;s=time.perf_counter();t=[os.getppid() for _ in range(300)];print("SB_LISTCOMP_US",round((time.perf_counter()-s)/300*1e6,1),flush=True)'
while_loop='s=time.perf_counter();n=0
while n<300:
  os.getppid();n+=1

print("SB_WHILE_US",round((time.perf_counter()-s)/300*1e6,1),flush=True)'
while_clock='s=time.perf_counter();n=0
while n<300:
  os.getppid();n+=1;time.perf_counter()

print("SB_WHILE_CLOCK_US",round((time.perf_counter()-s)/300*1e6,1),flush=True)'
{
  sleep 20; printf '%s\n' "$listcomp"
  sleep 3; printf '%s\n\n' "$while_loop"
  sleep 8; printf '%s\n\n' "$while_clock"
  sleep 8; printf '%s\n' "$listcomp"
  sleep 8
} | timeout 70 firecracker --no-api --config-file "$cfg" > "$cfg.out" 2>&1 || true  # timeout ends the VM
grep -ao 'SB_[A-Z_]* [0-9.]*' "$cfg.out" || echo "no result"
rm -f "$cfg.out"

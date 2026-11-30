#!/usr/bin/env bash
# Microbenchmark: syscall and CPU cost in the Lima VM (L1) and in a
# Firecracker guest nested inside it (L2). Runs inside the VM as root.
# Usage: nested-probe.sh [extra guest kernel args]
set -euo pipefail
S=/var/lib/sandbox-bench
extra=${1:-}
# Per-call cost of a few syscalls and of a no-op Python call, each timed over 1 s, twice.
# The no-op shows the interpreter's own speed; the syscalls show the cost of entering the kernel.
probe='import os,time
fd=os.open("/dev/null",os.O_WRONLY); z=os.open("/dev/zero",os.O_RDONLY)
fs={"noop":lambda:None,"getppid":os.getppid,"getpid":os.getpid,"write":lambda:os.write(fd,b"x"),"read":lambda:os.read(z,1),"uname":os.uname}
for rep in range(2):
  for k,f in fs.items():
    n=0;s=time.perf_counter()
    while time.perf_counter()-s<1:
      for _ in range(50): f()
      n+=50
    print("SB_RESULT rep=%d %s_us=%.2f" % (rep,k,(time.perf_counter()-s)/n*1e6),flush=True)

s=time.perf_counter();sum(range(10**7));print("SB_RESULT cpu_sum1e7_s=%.3f" % (time.perf_counter()-s),flush=True)'

echo "## L1 (Lima VM)"
python3 -c "$probe" | sed 's/^SB_RESULT /L1 /'

cfg=$(mktemp /tmp/sandbox-bench-probe.XXXXXX.json)
out=$(mktemp /tmp/sandbox-bench-probe.XXXXXX.out)
trap 'rm -f "$cfg" "$out"' EXIT
cat > "$cfg" <<J
{"boot-source":{"kernel_image_path":"$S/fc/vmlinux","boot_args":"console=ttyS0 reboot=k panic=1 pci=off quiet init=/sbin/sb-init sb.workload=python $extra"},
 "drives":[{"drive_id":"rootfs","path_on_host":"$S/fc/rootfs.ext4","is_root_device":true,"is_read_only":true}],
 "machine-config":{"vcpu_count":1,"mem_size_mib":256}}
J
echo "## L2 (Firecracker guest in the Lima VM; extra args: '${extra}')"
# The guest REPL reads the probe once it has booted; give it time, then collect.
( sleep 30; printf '%s\n\n' "$probe"; sleep 75 ) | timeout 110 firecracker --no-api --config-file "$cfg" > "$out" 2>&1 || true
grep -ao 'SB_RESULT.*' "$out" | sed 's/^SB_RESULT /L2 /' || echo "L2 probe produced no result"

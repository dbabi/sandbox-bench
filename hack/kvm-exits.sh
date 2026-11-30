#!/usr/bin/env bash
# Count the KVM exits that L2 syscalls cause. Boots a Firecracker guest (L2) in
# the Lima VM (L1), runs a getppid loop in it, and counts kvm_exit events by exception
# class while the loop runs. The guest pads the loop with 0.5 s idle on each side so
# the markers, polled from the serial log, bracket it. `kvm-exits.sh idle` runs the same
# window with a 5 s sleep instead of the loop, as the control for timer and idle exits;
# `cpu` spins in user space with no syscalls; `write` calls write(2) on /dev/null.
# Run inside the VM as root, after the timed runs.
set -euo pipefail
mode=${1:-loop}
extra=${2:-}  # extra guest kernel args, e.g. kpti=0
body="for _ in range(100): os.getppid()"
case $mode in
  idle) body="time.sleep(5)" ;;                    # control: timer and idle exits only
  cpu) body="sum(range(10000))" ;;                  # control: busy in user space, no syscalls
  write) body="os.write(devnull, b'x'*64)" ;;       # a syscall that does real work
esac
S=/var/lib/sandbox-bench
cfg=$(mktemp /tmp/sandbox-bench-exits.XXXXXX.json)
out=$(mktemp /tmp/sandbox-bench-exits.XXXXXX.out)
bt=$(mktemp /tmp/sandbox-bench-exits.XXXXXX.bt)
bpf='' fc=''  # pids of bpftrace and of the guest's timeout, once they run
# On every exit: stop bpftrace and the guest, and remove the temp files.
trap 'kill "$bpf" "$fc" 2>/dev/null || true; rm -f "$cfg" "$out" "$bt" "$out.bt"' EXIT
cat > "$cfg" <<J
{"boot-source":{"kernel_image_path":"$S/fc/vmlinux","boot_args":"console=ttyS0 reboot=k panic=1 pci=off quiet init=/sbin/sb-init sb.workload=python $extra"},
 "drives":[{"drive_id":"rootfs","path_on_host":"$S/fc/rootfs.ext4","is_root_device":true,"is_read_only":true}],
 "machine-config":{"vcpu_count":1,"mem_size_mib":256}}
J
# The guest prints markers around the loop; exits are counted between them.
probe="import os,time
devnull=os.open('/dev/null',os.O_WRONLY)
time.sleep(5);print('SB_LOOP_START',flush=True);time.sleep(0.5);n=0;s=time.perf_counter()
while time.perf_counter()-s<5:
  $body
  n+=100

e=time.perf_counter()-s;time.sleep(0.5);print('SB_LOOP_END calls=%d us_per_call=%.2f' % (n,e/n*1e6))"
cat > "$bt" <<'B'
tracepoint:kvm:kvm_exit { @exits[args->esr_ec] = count(); @total = count(); }
tracepoint:kvm:kvm_handle_sys_reg { @sysreg[args->hsr] = count(); }
tracepoint:kvm:kvm_hvc_arm64 { @hvc[args->imm] = count(); }
tracepoint:kvm:kvm_guest_fault { @ipa[args->ipa >> 12] = count(); @pc[args->vcpu_pc] = count(); }
B
# bpftrace prints all maps on SIGUSR1: snapshot at loop start and end, then diff.
: > "$out.bt"
bpftrace "$bt" >> "$out.bt" 2>&1 &  # append mode: our marker lines must not be overwritten
bpf=$!
for _ in $(seq 100); do grep -q '^Attaching' "$out.bt" 2>/dev/null && break; sleep 0.1; done
sleep 1
if ! kill -0 "$bpf" 2>/dev/null; then echo "bpftrace failed:"; cat "$out.bt"; exit 1; fi
( sleep 25; printf '%s\n\n' "$probe"; sleep 60 ) | timeout 90 firecracker --no-api --config-file "$cfg" > "$out" 2>&1 &
fc=$!
deadline=120  # in SECONDS: up to 11 s for bpftrace to attach, then timeout gives the guest 90 s
wait_for() { # poll the serial log for marker $1; give up when the guest exits or at the deadline
  until grep -aq "$1" "$out" 2>/dev/null; do
    if ! kill -0 "$fc" 2>/dev/null || ((SECONDS >= deadline)); then
      grep -aq "$1" "$out" && return  # it came just before the guest exited
      echo "no $1 from the guest; its last output:"; tail -c 2000 "$out"; exit 1
    fi
    sleep 0.01
  done
}
dump() { # make bpftrace print its maps; if it has died, show why
  kill -USR1 "$bpf" 2>/dev/null || { echo "bpftrace exited during the trace:"; cat "$out.bt"; exit 1; }
}
wait_for SB_LOOP_START
dump; sleep 0.2; echo "=== mark" >> "$out.bt"
wait_for SB_LOOP_END
dump; sleep 0.5
kill -INT "$bpf" 2>/dev/null || true; wait "$bpf" || true; bpf=
kill "$fc" 2>/dev/null || true; wait "$fc" 2>/dev/null || true; fc=
end=$(grep -ao 'SB_LOOP_END.*' "$out")
echo "$end"
N=$(sed -n 's/.*calls=\([0-9]*\).*/\1/p' <<< "$end")
echo "exits below are end-minus-start counts over a 6 s window holding a 5 s getppid loop"
# Map lines look like "@exits[21]: 1234". Keep the two USR1 dumps (start, end) and diff them.
awk -v n="$N" '
  /^=== mark/ { phase = 1; next }
  /^@[a-z]+(\[[0-9]+\])?: [0-9]+$/ {
    split($0, a, ": "); k = a[1]; v = a[2]
    if (phase == 0) start[k] = v; else if (!(k in endv)) { endv[k] = v; order[++m] = k }
  }
  END {
    if (m == 0) print "no map entries at loop end: no exits were traced"
    for (i = 1; i <= m; i++) {
      k = order[i]; d = endv[k] - start[k]
      if (k ~ /^@ipa\[/) { if (d > 0) { pages++; faults += d; if (d > top) { top = d; topk = k } }; continue }
      if (k ~ /^@pc\[/) { if (d > toppc) { toppc = d; toppck = k }; continue }
      if (d > 0 || k == "@total") printf "%-24s %10d  %.3f per call\n", k, d, d / n
    }
    printf "guest faults: %d on %d distinct guest pages; busiest page %d faults\n", faults, pages, top
    if (topk != "") { gsub(/[^0-9]/, "", topk); printf "busiest guest page: IPA 0x%x\n", topk * 4096 }
    if (toppck != "") { gsub(/[^0-9]/, "", toppck); printf "busiest faulting guest PC: 0x%x (%d faults)\n", toppck, toppc }
  }
' "$out.bt"

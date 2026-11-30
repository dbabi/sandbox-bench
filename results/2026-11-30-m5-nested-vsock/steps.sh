#!/usr/bin/env bash
# macOS side, #16 gates: run each line of steps.txt in the VM as root, one step at a time. A
# step's stdout and stderr go to <step>.txt. If the VM dies (the #32 Hypervisor.framework
# assertion), restart it and retry that step, at most 3 tries; each try's partial output is
# kept as <step>.try<N>.txt. Steps that already have a .done file are skipped, so a rerun
# resumes. JSONL lines from a crashed try stay in the file; their records are complete.
# probe.py is the syscall probe the probe steps run in the guest. Steps are read on fd 3:
# limactl shell reads stdin, and would otherwise eat the rest of steps.txt.
set -euo pipefail
cd "$(dirname "$0")"
OUT=/bench/results/2026-11-30-m5-nested-vsock
L=$HOME/.lima/sandbox-bench/ha.stderr.log
log() { echo "$*" | tee -a commands.txt; }
crashes() { grep -c VirtualMachineStateError "$L" 2>/dev/null || true; }
log "# steps started $(date -u +%FT%TZ)"
limactl start sandbox-bench --tty=false >/dev/null 2>&1
limactl shell sandbox-bench -- sudo sh -c 'rm -rf /tmp/sbv && mkdir /tmp/sbv && cp /bench/bin/sbbench-linux-arm64 /bench/bin/sandbox.test /tmp/sbv/ && sha256sum /tmp/sbv/* /bench/bin/sb-agent-linux-arm64' | sed 's/^/# sha256 /' >> commands.txt
while IFS=$'\t' read -r name cmd <&3; do
  [[ -f $name.done ]] && continue
  cmd=${cmd//OUT/$OUT}
  for try in 1 2 3; do
    base=$(crashes)
    log "$cmd   # step $name, try $try"
    rc=0
    # The command runs through sh -c in the VM, so its quoting and $(...) work there. A dead
    # VM leaves limactl shell hanging, so watch for the crash while the step runs.
    limactl shell sandbox-bench -- sudo sh -c "$cmd" > "$name.try$try.txt" 2>&1 < /dev/null &
    pid=$!
    while kill -0 "$pid" 2>/dev/null; do
      if [[ $(crashes) -gt ${base:-0} ]]; then kill "$pid" 2>/dev/null || true; break; fi
      sleep 3
    done
    wait "$pid" || rc=$?
    if [[ $(crashes) -gt ${base:-0} ]]; then
      log "# step $name try $try: the VM died (#32); restarting it"
      limactl stop -f sandbox-bench >/dev/null 2>&1 || true
      limactl start sandbox-bench --tty=false >/dev/null 2>&1
      limactl shell sandbox-bench -- sudo sh -c 'rm -rf /tmp/sbv && mkdir /tmp/sbv && cp /bench/bin/sbbench-linux-arm64 /bench/bin/sandbox.test /tmp/sbv/'
      continue
    fi
    mv "$name.try$try.txt" "$name.txt"
    log "# step $name: exit $rc"
    touch "$name.done"
    break
  done
done 3< steps.txt
log "# finished $(date -u +%FT%TZ) status=0"
limactl stop sandbox-bench >/dev/null 2>&1 || true

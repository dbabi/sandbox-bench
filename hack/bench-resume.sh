#!/usr/bin/env bash
# Run hack/bench.sh in the Lima VM from the macOS host, and keep it going when the VM dies
# (the macOS Hypervisor.framework assertion of #32): restart the VM and resume the run, at
# most SANDBOX_BENCH_TRIES times (default 5). Each restart is logged in the run's commands.txt.
#   hack/bench-resume.sh <run-name> [quick]
set -euo pipefail
name=${1:?usage: bench-resume.sh <run-name> [quick]}
mode=${2:-full}
repo=$(cd "$(dirname "$0")/.." && pwd -P)
cmds=$repo/results/$name/commands.txt
log=$HOME/.lima/sandbox-bench/ha.stderr.log
tries=${SANDBOX_BENCH_TRIES:-5}
crashes() { grep -c VirtualMachineStateError "$log" 2>/dev/null || true; }
for ((try = 1; try <= tries; try++)); do
  limactl start sandbox-bench --tty=false >/dev/null 2>&1
  base=$(crashes)
  resume=0; [[ $try -gt 1 ]] && resume=1
  limactl shell sandbox-bench -- sudo env SANDBOX_BENCH_RESUME=$resume /bench/hack/bench.sh "$name" "$mode" < /dev/null &
  pid=$!
  crashed=0
  while kill -0 "$pid" 2>/dev/null; do
    if [[ $(crashes) -gt ${base:-0} ]]; then crashed=1; kill "$pid" 2>/dev/null || true; break; fi
    sleep 3
  done
  rc=0; wait "$pid" || rc=$?
  if [[ $crashed == 0 ]]; then
    exit "$rc"
  fi
  echo "# bench-resume.sh: the VM died during try $try (#32) at $(date -u +%FT%TZ); restarting it and resuming" >> "$cmds"
  limactl stop -f sandbox-bench >/dev/null 2>&1 || true
done
echo "bench-resume.sh: the VM died $tries times; giving up" >&2
exit 1

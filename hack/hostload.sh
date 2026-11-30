#!/usr/bin/env bash
# Log the macOS host's load every 15 s while a VM run is going: the load average, the free
# memory percentage that memory_pressure reports, and how many qemu-system processes and Lima
# hostagents (this VM's included) run beside it. A gap of more than 60 s between two samples
# means the Mac slept, and is logged as "# gap <n> s at <UTC>". It keeps the Mac awake with
# caffeinate while it runs.
# Usage: hack/hostload.sh <file> ; stops when the newest run in commands.txt, in the file's
# directory, has its "finished" line (bench.sh writes one on every exit), or after 6 h.
set -euo pipefail
out=${1:?usage: hostload.sh <file>}
dir=$(dirname "$out")
mkdir -p "$dir"  # it may start before bench.sh makes the directory
if command -v caffeinate >/dev/null; then caffeinate -i -w $$ >/dev/null 2>&1 & fi
finished() { # an older run's finished line, kept by SANDBOX_BENCH_APPEND, does not count
  awk '/^# sandbox-bench run /{f = 0} /^# finished/{f = 1} END {exit !f}' "$dir/commands.txt" 2>/dev/null
}
n=0
log_self() { # record this command in the run's commands.txt, once it has logged a sample
  if ((n > 0)) && [[ -f $dir/commands.txt ]]; then
    echo "hack/hostload.sh results/${dir##*/}/${out##*/}  # on the macOS host, $n samples" >> "$dir/commands.txt"
  fi
}
trap log_self EXIT
count() { { pgrep -f "$1" || true; } | wc -l | tr -d ' '; }
prev=0
# The cap stops it if bench.sh dies without its finished line: SIGKILL, or a stopped VM.
while ((SECONDS < 6 * 3600)) && ! finished; do
  now=$(date +%s)
  if ((prev > 0 && now - prev > 60)); then
    echo "# gap $((now - prev)) s at $(date -u +%FT%TZ)" >> "$out"
  fi
  prev=$now
  free=$(memory_pressure -Q 2>/dev/null | awk '/free percentage/ {print $NF}')
  printf '%s %s free=%s qemu=%s lima=%s\n' "$(date -u +%FT%TZ)" "$(sysctl -n vm.loadavg)" "${free:-?}" \
    "$(count qemu-system)" "$(count 'limactl hostagent')" >> "$out"
  n=$((n + 1))
  sleep 15
done

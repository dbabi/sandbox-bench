#!/usr/bin/env bash
# Log the macOS host's load average every 15 s while a VM run is going.
# Usage: hack/hostload.sh <file> ; stops when the newest run in commands.txt, in the file's
# directory, has its "finished" line (bench.sh writes one on every exit), or after 6 h.
set -euo pipefail
out=${1:?usage: hostload.sh <file>}
dir=$(dirname "$out")
mkdir -p "$dir"  # it may start before bench.sh makes the directory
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
# The cap stops it if bench.sh dies without its finished line: SIGKILL, or a stopped VM.
while ((SECONDS < 6 * 3600)) && ! finished; do
  printf '%s %s\n' "$(date -u +%FT%TZ)" "$(sysctl -n vm.loadavg)" >> "$out"
  n=$((n + 1))
  sleep 15
done

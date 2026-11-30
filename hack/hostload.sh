#!/usr/bin/env bash
# Log the macOS host's load average every 15 s while a VM run is going.
# Usage: hack/hostload.sh <file> ; stops when the file's directory has a "finished" line in commands.txt.
set -euo pipefail
out=${1:?usage: hostload.sh <file>}
dir=$(dirname "$out")
while ! grep -q '^# finished' "$dir/commands.txt" 2>/dev/null; do
  printf '%s %s\n' "$(date -u +%FT%TZ)" "$(sysctl -n vm.loadavg)" >> "$out"
  sleep 15
done

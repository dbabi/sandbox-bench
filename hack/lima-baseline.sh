#!/usr/bin/env bash
# Full-VM baseline, run on the macOS host: time `limactl start` of the stopped bench VM
# plus one command over SSH. Restarts the bench VM, so run it after the in-VM runs.
#   hack/lima-baseline.sh <run-name> [n]
set -euo pipefail
name=${1:?usage: lima-baseline.sh <run-name> [n]}
n=${2:-5}
cd "$(dirname "$0")/.."
# limactl start of a missing instance would create a new VM from the default template.
if ! limactl list -q | grep -x sandbox-bench >/dev/null; then
  echo "lima-baseline.sh: no sandbox-bench instance; create it with hack/vm.sh" >&2
  exit 1
fi
OUT=results/$name
mkdir -p "$OUT"
commit=$(git describe --always --dirty)
go build -ldflags "-X main.commit=$commit" -o bin/sbbench ./cmd/sbbench
echo "# commit $commit, built with $(go version)" >> "$OUT/commands.txt"
# Every sample must start from a stopped VM, so a failed stop ends the run.
[[ $(limactl list --format '{{.Status}}' sandbox-bench) == Stopped ]] || limactl stop sandbox-bench >/dev/null
cmd=(bin/sbbench run -runtime lima -workload exec -n "$n" -warmup 0 -timeout 300s -out "$OUT/lima.jsonl")
echo "${cmd[*]}  # on the macOS host, $(sysctl -n machdep.cpu.brand_string)" >> "$OUT/commands.txt"
"${cmd[@]}"

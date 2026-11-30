#!/usr/bin/env bash
# Full-VM baseline, run on the macOS host: time `limactl start` of the stopped bench VM
# plus one command over SSH. Restarts the bench VM, so run it after the in-VM runs.
#   hack/lima-baseline.sh <run-name> [n]
set -euo pipefail
name=${1:?usage: lima-baseline.sh <run-name> [n]}
n=${2:-5}
cd "$(dirname "$0")/.."
OUT=results/$name
mkdir -p "$OUT"
go build -o bin/sbbench ./cmd/sbbench
limactl stop sandbox-bench >/dev/null 2>&1 || true
cmd=(bin/sbbench run -runtime lima -workload exec -n "$n" -warmup 0 -timeout 300s -out "$OUT/lima.jsonl")
echo "${cmd[*]}  # on the macOS host, $(sysctl -n machdep.cpu.brand_string)" >> "$OUT/commands.txt"
"${cmd[@]}"

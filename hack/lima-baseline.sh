#!/usr/bin/env bash
# Full-VM baseline, run on the macOS host: time `limactl start` of the stopped bench VM
# plus one command over SSH. Restarts the bench VM, so run it after the in-VM runs.
#   hack/lima-baseline.sh <run-name> [n]
# Its block in commands.txt starts with a started line and ends with
# "# finished <UTC> status=<rc>", as bench.sh's does.
set -euo pipefail
# bash reads a script while it runs it. The braces make it read all of this one first,
# so a branch switch on the Mac during the run cannot change the run.
{
name=${1:?usage: lima-baseline.sh <run-name> [n]}
n=${2:-5}
cd "$(dirname "$0")/.."
# limactl start of a missing instance would create a new VM from the default template.
if ! limactl list -q | grep -x sandbox-bench >/dev/null; then
  echo "lima-baseline.sh: no sandbox-bench instance; create it with hack/vm.sh" >&2
  exit 1
fi
# The VM restarts would stop a run in it, and a running VM may hold one.
if [[ $(limactl list --format '{{.Status}}' sandbox-bench) == Running ]] &&
  ! limactl shell sandbox-bench -- sudo flock -n /run/sandbox-bench.lock true; then
  echo "lima-baseline.sh: another measuring run holds the VM; it would be stopped" >&2
  exit 1
fi
OUT=results/$name
CMDS=$OUT/commands.txt
mkdir -p "$OUT"
if command -v caffeinate >/dev/null; then caffeinate -i -w $$ >/dev/null 2>&1 & fi  # keep the Mac awake
echo "# lima-baseline.sh $name $n started $(date -u +%FT%TZ)" >> "$CMDS"
# shellcheck disable=SC2317,SC2329 # the EXIT trap runs it
finish() {
  local rc=$?  # the script's exit status
  echo "# finished $(date -u +%FT%TZ) status=$rc" >> "$CMDS"
}
trap finish EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM
commit=$(git describe --always --dirty)
go build -ldflags "-X main.commit=$commit" -o bin/sbbench ./cmd/sbbench
echo "# commit $commit, built with $(go version)" >> "$CMDS"
# Every sample must start from a stopped VM, so a failed stop ends the run.
[[ $(limactl list --format '{{.Status}}' sandbox-bench) == Stopped ]] || limactl stop sandbox-bench >/dev/null
cmd=(bin/sbbench run -runtime lima -workload exec -n "$n" -warmup 0 -timeout 300s -out "$OUT/lima.jsonl")
echo "${cmd[*]}  # on the macOS host, $(sysctl -n machdep.cpu.brand_string)" >> "$CMDS"
"${cmd[@]}"
exit
}

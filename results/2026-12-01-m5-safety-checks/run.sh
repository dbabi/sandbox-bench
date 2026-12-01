#!/usr/bin/env bash
# The checks behind the security model's claims (docs/design/ARCHITECTURE.md, section 13): the
# tests that enforce them, on the macOS host, and the measuring lock in the Lima VM. No sandbox
# starts. Run on the Mac, from the checkout:
#   results/2026-12-01-m5-safety-checks/run.sh
set -euo pipefail
# bash reads a script while it runs it. The braces make it read all of this one first.
{
dir=$(cd "$(dirname "$0")" && pwd -P)
root=$(cd "$dir/../.." && pwd -P)
cd "$root"
CMDS=$dir/commands.txt
if [[ -e $dir/tests.txt ]]; then
  echo "run.sh: $dir already has results" >&2
  exit 1
fi
echo "# safety checks started $(date -u +%FT%TZ)" >> "$CMDS"
# shellcheck disable=SC2317,SC2329 # the EXIT trap runs it
finish() {
  local rc=$?
  echo "# finished $(date -u +%FT%TZ) status=$rc" >> "$CMDS"
}
trap finish EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM
echo "# commit $(git describe --always --dirty), $(go version), on the macOS host" >> "$CMDS"
shasum -a 256 "$dir/run.sh" | sed "s|$root/||; s/^/# sha256 /" >> "$CMDS"
run_to() { local f=$1; shift; echo "$* > ${f##*/}" >> "$CMDS"; "$@" > "$f" 2>&1; }
run_to "$dir/tests.txt" go test -count=1 -v -run 'TestLimaTemplate|TestProvisionPinsAreExact|TestProvisionRejectsWrongDownload|TestProvisionRedoesInterruptedSteps|TestMeasuringLock|TestBenchRunName|TestDocsLintRules|TestDocsLintResults|TestResultsDiff|TestEnvLeavesOutHostname|TestLimaRefusesMissingInstance|TestLimaTimesOnlyAStoppedVM|TestUnhome' ./hack ./cmd/sbbench ./internal/sandbox
# The measuring lock, live in the VM: with it held, bench.sh and flame.sh refuse, and make no run dir.
run_to "$dir/vm-start.txt" limactl start sandbox-bench
limactl shell sandbox-bench -- sudo sh -c 'setsid flock -n /run/sandbox-bench.lock sleep 20 < /dev/null > /dev/null 2>&1 &' < /dev/null
echo "limactl shell sandbox-bench -- sudo sh -c 'setsid flock -n /run/sandbox-bench.lock sleep 20 &'   # hold the lock for 20 s" >> "$CMDS"
sleep 1
for s in bench.sh flame.sh; do
  rc=0
  echo "limactl shell sandbox-bench -- sudo /bench/hack/$s safety-lock-$s > lock-$s.txt 2>&1   # must exit 1" >> "$CMDS"
  limactl shell sandbox-bench -- sudo "/bench/hack/$s" "safety-lock-$s" < /dev/null > "$dir/lock-$s.txt" 2>&1 || rc=$?
  echo "exit $rc; run dir made: $([[ -e results/safety-lock-$s ]] && echo yes || echo no)" >> "$dir/lock-$s.txt"
  [[ $rc == 1 && ! -e results/safety-lock-$s ]]
done
sleep 20
echo "limactl shell sandbox-bench -- sudo flock -n /run/sandbox-bench.lock true   # free again: must exit 0" >> "$CMDS"
limactl shell sandbox-bench -- sudo flock -n /run/sandbox-bench.lock true < /dev/null
run_to "$dir/vm-stop.txt" limactl stop sandbox-bench
exit
}

#!/usr/bin/env bash
# Part 3 of the safety checks: every committed run's log ends cleanly, and every report.md
# matches a fresh render of its data. The tests read a clean clone at HEAD, because this block
# is still open in the checkout's commands.txt while they run. Appends its own block to
# commands.txt. Run on the Mac, from the checkout:
#   results/2026-12-01-m5-safety-checks/run-3.sh
set -euo pipefail
# bash reads a script while it runs it. The braces make it read all of this one first.
{
dir=$(cd "$(dirname "$0")" && pwd -P)
root=$(cd "$dir/../.." && pwd -P)
cd "$root"
CMDS=$dir/commands.txt
if [[ -e $dir/tests-3.txt ]]; then
  echo "run-3.sh: $dir already has part 3" >&2
  exit 1
fi
tmp=$(mktemp -d)
# Before the started line, which changes the tracked commands.txt and so makes the tree dirty.
sha=$(git rev-parse HEAD)
commit=$(git describe --always --dirty)
echo "# safety checks, part 3, started $(date -u +%FT%TZ)" >> "$CMDS"
# shellcheck disable=SC2317,SC2329 # the EXIT trap runs it
finish() {
  local rc=$?
  rm -rf "$tmp"
  echo "# finished $(date -u +%FT%TZ) status=$rc" >> "$CMDS"
}
trap finish EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM
echo "# commit $commit, $(go version), on the macOS host" >> "$CMDS"
shasum -a 256 "$dir/run-3.sh" | sed "s|$root/||; s/^/# sha256 /" >> "$CMDS"
echo "git clone -q . <tmp> && git -C <tmp> checkout -q --detach $sha   # a clean tree at the commit above" >> "$CMDS"
git clone -q "$root" "$tmp/c"
git -C "$tmp/c" checkout -q --detach "$sha"
echo "(cd <tmp> && go test -count=1 -v -run '^(TestRunsFinished|TestReportsCurrent)\$' ./hack) > tests-3.txt" >> "$CMDS"
(cd "$tmp/c" && go test -count=1 -v -run '^(TestRunsFinished|TestReportsCurrent)$' ./hack) > "$dir/tests-3.txt" 2>&1
exit
}

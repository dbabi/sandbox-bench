#!/usr/bin/env bash
# Committed runs only grow. Between <base> and <head>, files under results/ may be added, but
# a change, delete, rename or type change is allowed only for a report.md (regenerated with
# `sbbench report`), the index results/README.md, or a path that results-allow.txt lists
# with its reason. CI runs it on each pull request:
#   hack/results-diff.sh <base> <head>
set -euo pipefail
base=${1:?usage: results-diff.sh <base> <head>}
head=${2:?usage: results-diff.sh <base> <head>}
cd "$(dirname "$0")/.."
allow=hack/testdata/results-allow.txt
bad=0
while IFS= read -r f; do
  case $f in */report.md | results/README.md) continue ;; esac
  # exact match on the first field; a line is "<path> <reason>", and # starts a comment
  awk -v f="$f" '$1 == f && NF > 1 { found = 1 } END { exit !found }' "$allow" && continue
  echo "results-diff.sh: $f was changed or deleted; runs only grow. Rerun into a new dir, or list it in $allow with a reason." >&2
  bad=1
done < <(git diff --no-renames --diff-filter=MDT --name-only "$base" "$head" -- results/)
exit $bad

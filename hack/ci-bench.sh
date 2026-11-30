#!/usr/bin/env bash
# The container benchmark on a GitHub runner (.github/workflows/bench.yml). Runs as root:
#   sudo hack/ci-bench.sh <out-dir>
# It needs bin/sbbench-linux-arm64, runc, crun and runsc on PATH, and the images where
# hack/provision.sh puts them. It writes <out-dir>/: raw JSONL, the exact commands, env.json and report.md.
# runc, crun and runsc take turns in blocks of 10 starts, each after one unrecorded warmup start, as in
# bench.sh. Two rounds give each runtime 20 recorded warm starts per workload (exec, python, node),
# plus 5 cold starts and one burst of 10 for exec and python. Firecracker needs KVM, so it
# is not run here; commands.txt records whether the machine has /dev/kvm.
set -euo pipefail
dir=${1:?usage: ci-bench.sh <out-dir>}
root=$(cd "$(dirname "$0")/.." && pwd -P)
B=$root/bin/sbbench-linux-arm64
ROUNDS=2 BLOCK=10 COLD=5 D_MAX=20
RUNTIMES=(runc crun runsc)

# -out appends, so a used directory would merge two runs.
if [[ -n $(find "$dir" -mindepth 1 -maxdepth 1 2>/dev/null) ]]; then
  echo "ci-bench.sh: $dir already has files; use a new directory" >&2
  exit 1
fi
mkdir -p "$dir"
OUT=$(cd "$dir" && pwd -P)  # commands.txt names files by absolute path, as bench.sh does
CMDS=$OUT/commands.txt

run() { # log the exact command, then run it
  echo "$*" >> "$CMDS"
  "$@"
}
run_to() { # run_to FILE CMD...: the same, with CMD's stdout in FILE
  local f=$1; shift
  echo "$* > $f" >> "$CMDS"
  "$@" > "$f"
}
run_err_to() { # run_err_to FILE CMD...: the same, with CMD's stderr shown and also added to FILE
  local f=$1; shift
  echo "$* 2>> $f" >> "$CMDS"
  "$@" 2> >(tee -a "$f" >&2)
}

echo "# sandbox-bench CI run, started $(date -u +%FT%TZ)" >> "$CMDS"
# From here on every exit ends commands.txt with a finished line: also a failed run, and one that
# SIGINT, SIGTERM or SIGHUP stops, such as bench.yml's timeout.
# shellcheck disable=SC2317,SC2329 # the EXIT trap runs it
finish() {
  local rc=$?  # the script's exit status
  echo "# finished $(date -u +%FT%TZ) status=$rc" >> "$CMDS"
}
trap finish EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM
sha256sum "$B" "$root/hack/ci-bench.sh" | sed 's/^/# sha256 /' >> "$CMDS"
# CI installs these from the runner's archive, not at a pin. env.json has the runtimes' versions.
for t in skopeo umoci; do echo "# $("$t" --version 2>&1 | head -1)"; done >> "$CMDS"
kvm=$(ls -l /dev/kvm 2>/dev/null) || kvm='no /dev/kvm'
echo "# kvm: $kvm" >> "$CMDS"
run_to "$OUT/env.json" "$B" env

for ((r = 0; r < ROUNDS; r++)); do
  for w in exec python node; do
    for rt in "${RUNTIMES[@]}"; do
      run "$B" run -runtime "$rt" -workload "$w" -n "$BLOCK" -warmup 1 -timeout 180s -out "$OUT/latency.jsonl"
    done
  done
done

# Cold page cache (drop_caches before every start) and bursts of 10, as bench.sh does them.
for w in exec python; do
  for rt in "${RUNTIMES[@]}"; do
    run "$B" run -runtime "$rt" -workload "$w" -n "$COLD" -warmup 0 -cold -timeout 180s -out "$OUT/latency.jsonl"
    run "$B" run -runtime "$rt" -workload "$w" -n 1 -warmup 0 -parallel 10 -timeout 180s -out "$OUT/latency.jsonl"
  done
done

# Density: idle python REPLs until the cap or the 20% MemAvailable floor.
for rt in "${RUNTIMES[@]}"; do
  run_err_to "$OUT/density.txt" "$B" density -runtime "$rt" -workload python -max "$D_MAX" -timeout 180s -out "$OUT/density.jsonl"
done

run_to "$OUT/report.md" "$B" report "$OUT/latency.jsonl" "$OUT/density.jsonl"
echo "done: $OUT/report.md"

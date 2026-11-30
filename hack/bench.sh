#!/usr/bin/env bash
# Full v0 matrix. Runs inside the Lima VM as root:
#   sudo /bench/hack/bench.sh <run-name> [quick]
# Writes results/<run-name>/: raw JSONL, the exact commands, env.json and report.md.
# Runtimes are interleaved in small blocks so host contention hits all of them alike.
# A run name that already has results is refused; `sudo SANDBOX_BENCH_APPEND=1 ...` adds to them.
set -euo pipefail
# bash reads a script while it runs it. The braces make it read all of this one first,
# so editing the file during a run cannot change the run; the exit keeps it from reading on.
{
name=${1:?usage: bench.sh <run-name> [quick]}
mode=${2:-full}
root=$(cd "$(dirname "$0")/.." && pwd -P)  # /bench in the VM
OUT=$root/results/$name
CMDS=$OUT/commands.txt

# A reused name would merge two runs: the JSONL files append, the rest are overwritten.
# hostload.txt does not count, because hostload.sh may start before this script.
if [[ ${SANDBOX_BENCH_APPEND:-} != 1 && -n $(find "$OUT" -mindepth 1 -maxdepth 1 ! -name hostload.txt 2>/dev/null) ]]; then
  echo "bench.sh: $OUT already has results; use a new run name, or SANDBOX_BENCH_APPEND=1 to add to them" >&2
  exit 1
fi

# Run a copy of the binary, so a rebuild on the Mac during the run cannot change it.
tmp=$(mktemp -d /tmp/sandbox-bench.XXXXXX)
trap 'rm -rf "$tmp"' EXIT
B=$tmp/sbbench-linux-arm64
cp "$root/bin/sbbench-linux-arm64" "$B"
mkdir -p "$OUT"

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

if [[ $mode == quick ]]; then
  R_WARM=1 B_WARM=3 R_COLD=1 B_COLD=2 R_PAR=1 N_FC_BOOT=2 N_FC_RESTORE=3 D_MAX=5 D_FC_MAX=3
else
  R_WARM=10 B_WARM=10 R_COLD=5 B_COLD=6 R_PAR=3 N_FC_BOOT=10 N_FC_RESTORE=10 D_MAX=150 D_FC_MAX=60
fi
CONTAINERS=(runc crun runsc runsc-kvm)
WORKLOADS=(exec python node)

echo "# sandbox-bench run $name ($mode), started $(date -u +%FT%TZ)" >> "$CMDS"
# From here on every exit, also a failed or killed run, ends commands.txt with the
# finished line that hostload.sh waits for. The signal traps give it the right status.
# shellcheck disable=SC2317,SC2329 # the EXIT trap runs it
finish() {
  local rc=$?  # the script's exit status
  echo "# finished $(date -u +%FT%TZ) status=$rc" >> "$CMDS"
  rm -rf "$tmp"
}
trap finish EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM
echo "# $B is a copy of $root/bin/sbbench-linux-arm64" >> "$CMDS"
sha256sum "$B" "$root/hack/bench.sh" "$root/hack/nested-probe.sh" | sed 's/^/# sha256 /' >> "$CMDS"
run_to "$OUT/env.json" "$B" env
run_to "$OUT/nested-probe.txt" "$root/hack/nested-probe.sh"

# Firecracker snapshot for the restore runs (python REPL, 1 vCPU, 256 MiB).
run_to "$OUT/fc-snapshot.txt" "$B" snapshot

# Warm caches: interleaved blocks, one unrecorded warmup start per block.
for ((r = 0; r < R_WARM; r++)); do
  for w in "${WORKLOADS[@]}"; do
    for rt in "${CONTAINERS[@]}"; do
      run $B run -runtime "$rt" -workload "$w" -n "$B_WARM" -warmup 1 -timeout 180s -out "$OUT/latency.jsonl"
    done
  done
  run $B run -runtime firecracker-restore -workload python -n "$N_FC_RESTORE" -warmup 1 -timeout 180s -out "$OUT/latency.jsonl"
done

# Firecracker cold boot is slow under nested KVM, so it gets fewer samples.
for w in exec python; do
  run $B run -runtime firecracker -workload "$w" -n "$N_FC_BOOT" -warmup 1 -timeout 180s -out "$OUT/latency.jsonl"
done

# Cold page cache: drop_caches before every start.
for ((r = 0; r < R_COLD; r++)); do
  for w in "${WORKLOADS[@]}"; do
    for rt in "${CONTAINERS[@]}"; do
      run $B run -runtime "$rt" -workload "$w" -n "$B_COLD" -warmup 0 -cold -timeout 180s -out "$OUT/latency.jsonl"
    done
  done
  run $B run -runtime firecracker-restore -workload python -n "$B_COLD" -warmup 0 -cold -timeout 180s -out "$OUT/latency.jsonl"
done

# Bursts: 10 sandboxes started at once.
for ((r = 0; r < R_PAR; r++)); do
  for w in exec python; do
    for rt in "${CONTAINERS[@]}"; do
      run $B run -runtime "$rt" -workload "$w" -n 2 -warmup 0 -parallel 10 -timeout 180s -out "$OUT/latency.jsonl"
    done
  done
  run $B run -runtime firecracker-restore -workload python -n 2 -warmup 0 -parallel 10 -timeout 180s -out "$OUT/latency.jsonl"
done

# Density: idle python REPLs until the cap or 20% MemAvailable floor.
for rt in "${CONTAINERS[@]}"; do
  run_err_to "$OUT/density.txt" "$B" density -runtime "$rt" -workload python -max "$D_MAX" -timeout 180s -out "$OUT/density.jsonl"
done
run_err_to "$OUT/density.txt" "$B" density -runtime firecracker-restore -workload python -max "$D_FC_MAX" -timeout 180s -out "$OUT/density.jsonl"
run_err_to "$OUT/density.txt" "$B" density -runtime firecracker -workload python -max "$D_FC_MAX" -timeout 180s -out "$OUT/density.jsonl"

run_to "$OUT/report.md" "$B" report "$OUT/latency.jsonl" "$OUT/density.jsonl"
echo "done: $OUT/report.md"
exit
}

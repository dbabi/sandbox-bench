#!/usr/bin/env bash
# Full v0 matrix. Runs inside the Lima VM as root:
#   sudo /bench/hack/bench.sh <run-name> [quick]
# Writes results/<run-name>/: raw JSONL, the exact commands, env.json and report.md.
# Runtimes are interleaved in small blocks so host contention hits all of them alike.
set -euo pipefail

name=${1:?usage: bench.sh <run-name> [quick]}
mode=${2:-full}
B=/bench/bin/sbbench-linux-arm64
OUT=/bench/results/$name
mkdir -p "$OUT"
CMDS=$OUT/commands.txt

run() { # log the exact command, then run it
  echo "$*" >> "$CMDS"
  "$@"
}

if [[ $mode == quick ]]; then
  R_WARM=1 B_WARM=3 R_COLD=1 B_COLD=2 R_PAR=1 N_FC_BOOT=2 N_FC_RESTORE=3 D_MAX=5 D_FC_MAX=3
else
  R_WARM=10 B_WARM=10 R_COLD=5 B_COLD=6 R_PAR=3 N_FC_BOOT=10 N_FC_RESTORE=10 D_MAX=150 D_FC_MAX=60
fi
CONTAINERS=(runc crun runsc runsc-kvm)
WORKLOADS=(exec python node)

echo "# sandbox-bench run $name ($mode), started $(date -u +%FT%TZ)" >> "$CMDS"
$B env > "$OUT/env.json"
run /bench/hack/nested-probe.sh > "$OUT/nested-probe.txt" 2>&1

# Firecracker snapshot for the restore runs (python REPL, 1 vCPU, 256 MiB).
run $B snapshot > "$OUT/fc-snapshot.txt" 2>&1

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
  run $B density -runtime "$rt" -workload python -max "$D_MAX" -timeout 180s -out "$OUT/density.jsonl" 2>> "$OUT/density.log"
done
run $B density -runtime firecracker-restore -workload python -max "$D_FC_MAX" -timeout 180s -out "$OUT/density.jsonl" 2>> "$OUT/density.log"
run $B density -runtime firecracker -workload python -max "$D_FC_MAX" -timeout 180s -out "$OUT/density.jsonl" 2>> "$OUT/density.log"

$B report "$OUT/latency.jsonl" "$OUT/density.jsonl" > "$OUT/report.md"
echo "# finished $(date -u +%FT%TZ)" >> "$CMDS"
echo "done: $OUT/report.md"

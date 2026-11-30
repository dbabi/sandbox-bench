#!/usr/bin/env bash
# #17: Firecracker snapshot restore with the File backend against the Uffd page server.
# In the VM as root: sudo /bench/results/2026-11-30-m5-nested-uffd/run.sh
set -euo pipefail
OUT=/bench/results/2026-11-30-m5-nested-uffd; C=$OUT/commands.txt
tmp=$(mktemp -d /tmp/sandbox-bench-uffd.XXXXXX); cp /bench/bin/sbbench-linux-arm64 /bench/bin/sandbox.test "$tmp/"; S=$tmp/sbbench-linux-arm64
trap 'echo "# finished $(date -u +%FT%TZ) status=$?" >> "$C"; rm -rf "$tmp"' EXIT
{ echo "# uffd run started $(date -u +%FT%TZ)"; sha256sum "$tmp"/* "$0" | sed 's/^/# sha256 /'; } >> "$C"
r() { echo "$*" >> "$C"; "$@"; }
r "$S" env > "$OUT/env.json"
SANDBOX_BENCH_INTEGRATION=1 r "$tmp/sandbox.test" -test.run 'Integration' -test.v > "$OUT/integration.txt" 2>&1
r "$S" snapshot -timeout 180s > "$OUT/snapshot.txt" 2>&1
for round in 1 2 3; do
  for rt in firecracker-restore firecracker-restore-uffd; do
    r "$S" run -runtime "$rt" -workload python -n 10 -warmup 1 -timeout 180s -out "$OUT/latency.jsonl"
  done
  echo "# round $round done $(date -u +%T)" >> "$C"
done
for round in 1 2; do
  for rt in firecracker-restore firecracker-restore-uffd; do
    r "$S" run -runtime "$rt" -workload python -n 1 -warmup 0 -parallel 10 -timeout 180s -out "$OUT/latency.jsonl"
  done
done
for rt in firecracker-restore firecracker-restore-uffd; do
  r "$S" density -runtime "$rt" -workload python -max 20 -settle 5s -timeout 180s -out "$OUT/density.jsonl" 2>> "$OUT/density.txt"
done
r "$S" report "$OUT/latency.jsonl" "$OUT/density.jsonl" > "$OUT/report.md"

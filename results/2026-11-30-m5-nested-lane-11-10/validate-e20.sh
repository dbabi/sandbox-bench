#!/usr/bin/env bash
# Lane 11+10, check E again with 20 sandboxes: are free and page cache consistent at a larger n?
set -euo pipefail
OUT=/bench/results/2026-11-30-m5-nested-lane-11-10; C=$OUT/commands.txt
tmp=$(mktemp -d /tmp/sandbox-bench-val.XXXXXX); cp /bench/bin/sbbench-linux-arm64 "$tmp/"; S=$tmp/sbbench-linux-arm64
trap 'echo "# finished $(date -u +%FT%TZ) status=$?" >> "$C"; rm -rf "$tmp"' EXIT
echo "# check E at n=20 started $(date -u +%FT%TZ)" >> "$C"; sha256sum "$S" "$0" | sed 's/^/# sha256 /' >> "$C"
grep -E 'MemFree|MemAvailable|^Cached' /proc/meminfo | tr -s ' ' | sed 's/^/# before: /' >> "$C"
echo "$S density -runtime firecracker-restore -workload python -max 20 -settle 5s -timeout 180s -out $OUT/E20-density-fc.jsonl" >> "$C"
"$S" density -runtime firecracker-restore -workload python -max 20 -settle 5s -timeout 180s -out "$OUT/E20-density-fc.jsonl" 2> "$OUT/E20-density-fc.txt"
"$S" report "$OUT/E20-density-fc.jsonl" > "$OUT/E20-density-report.md"; echo "$S report $OUT/E20-density-fc.jsonl > $OUT/E20-density-report.md" >> "$C"

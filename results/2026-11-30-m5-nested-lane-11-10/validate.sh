#!/usr/bin/env bash
# VM validation of lanes #11 and #10 (stacked), built at the commit in commands.txt. In the VM as root.
set -euo pipefail
OUT=/bench/results/2026-11-30-m5-nested-lane-11-10; C=$OUT/commands.txt
tmp=$(mktemp -d /tmp/sandbox-bench-val.XXXXXX); trap 'rm -rf "$tmp"' EXIT
cp /bench/bin/sbbench-linux-arm64 /bench/bin/sandbox.test /bench/bin/bench.test "$tmp/"
S=$tmp/sbbench-linux-arm64
finish() { echo "# finished $(date -u +%FT%TZ) status=$?" >> "$C"; }
trap 'finish; rm -rf "$tmp"' EXIT
echo "# lane 11+10 validation started $(date -u +%FT%TZ)" >> "$C"
sha256sum "$tmp"/* "$0" | sed 's/^/# sha256 /' >> "$C"
r() { echo "$*" >> "$C"; "$@"; }
# A. unit tests on real Linux (pidfd path)
r "$tmp/sandbox.test" -test.run 'ExitWatch|OCI' -test.v > "$OUT/A-unit-sandbox.txt" 2>&1
r "$tmp/bench.test" -test.v > "$OUT/A-unit-bench.txt" 2>&1
# B. integration, every runtime
SANDBOX_BENCH_INTEGRATION=1 r "$tmp/sandbox.test" -test.run Integration -test.v > "$OUT/B-integration.txt" 2>&1
# C. #10 teardown numbers
for rt in runc crun runsc; do r "$S" run -runtime "$rt" -workload exec -n 20 -warmup 1 -timeout 180s -out "$OUT/C-teardown.jsonl"; done
r "$S" run -runtime runc -workload exec -n 2 -warmup 0 -parallel 10 -timeout 180s -out "$OUT/C-teardown.jsonl"
r "$S" report "$OUT/C-teardown.jsonl" > "$OUT/C-teardown-report.md"
# D. #11 attribution: quiet runsc density, then runsc-kvm density with 64 MiB host processes started during it
r "$S" density -runtime runsc -workload python -max 5 -settle 5s -timeout 180s -out "$OUT/D-density-runsc.jsonl" 2> "$OUT/D-density-runsc.txt"
( for _ in 1 2 3; do sleep 4; systemd-run --collect -q python3 -c "import time; b=b'x'*(64<<20); time.sleep(120)"; echo "# started a 64 MiB host process $(date -u +%T)" >> "$C"; done ) &
r "$S" density -runtime runsc-kvm -workload python -max 10 -settle 5s -timeout 180s -out "$OUT/D-density-noise.jsonl" 2> "$OUT/D-density-noise.txt"
wait
# E. #11 free view: warm the snapshot file with a restore burst, then density must drop the cache first
"$S" snapshot -timeout 180s > "$OUT/E-snapshot.txt" 2>&1; echo "$S snapshot -timeout 180s > $OUT/E-snapshot.txt" >> "$C"
r "$S" run -runtime firecracker-restore -workload python -n 1 -warmup 0 -parallel 5 -timeout 180s -out "$OUT/E-burst.jsonl"
grep drop_pagecache /proc/vmstat | sed 's/^/# before density: /' >> "$C"
r "$S" density -runtime firecracker-restore -workload python -max 5 -settle 2s -timeout 180s -out "$OUT/E-density-fc.jsonl" 2> "$OUT/E-density-fc.txt"
grep drop_pagecache /proc/vmstat | sed 's/^/# after density: /' >> "$C"
r "$S" report "$OUT/D-density-runsc.jsonl" "$OUT/D-density-noise.jsonl" "$OUT/E-density-fc.jsonl" > "$OUT/DE-density-report.md"

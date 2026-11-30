#!/usr/bin/env bash
# Retry of flame.sh's off-CPU step for firecracker-restore only, after the VM crash in
# 2026-11-30-m5-nested-offcpu. Same commands as flame.sh offcpu, one runtime, two passes.
set -euo pipefail
root=/bench; B=$root/bin/sbbench-linux-arm64; FG=/var/lib/sandbox-bench/FlameGraph
OUT=$root/results/2026-11-30-m5-nested-offcpu-fc/flame; mkdir -p "$OUT"; C=$OUT/commands.txt
echo "# retry of flame.sh offcpu for firecracker-restore, started $(date -u +%FT%TZ)" >> "$C"
sha256sum "$B" "$root/hack/offcpu.bt" "$root/hack/offcpu-fold.awk" | sed 's/^/# sha256 /' >> "$C"
for pass in 1 2; do
  data=$(mktemp /tmp/sandbox-bench-offcpu.XXXXXX)
  run="$B run -runtime firecracker-restore -workload python -n 20 -warmup 1 -timeout 180s -out $OUT/firecracker-restore-offcpu-pass$pass.jsonl"
  echo "bpftrace -o $data -c '$run' $root/hack/offcpu.bt   # pass $pass" >> "$C"
  bpftrace -o "$data" -c "$run" "$root/hack/offcpu.bt"
  grep -m1 '^command exit' "$data" | sed "s/^/# pass $pass: /" >> "$C"
  awk -f "$root/hack/offcpu-fold.awk" "$data" | LC_ALL=C sort > "$OUT/firecracker-restore-offcpu-pass$pass.folded"
  rm -f "$data"
done
rt=firecracker-restore
awk '{n=$NF; s=$0; sub(/ [0-9]+$/, "", s); sub(/;.*/, "", s); c[s]+=n; t+=n} END {for (k in c) printf "%6.2f%% %s\n", 100*c[k]/t, k}' "$OUT/$rt-offcpu-pass1.folded" | sort -rn | head -12 > "$OUT/$rt-offcpu-top.txt"
"$FG/flamegraph.pl" --title "sandbox start: $rt (python REPL, 20 starts, off-CPU, the processes sbbench starts)" --colors=io --countname=us --width 1400 "$OUT/$rt-offcpu-pass1.folded" > "$OUT/$rt-python-offcpu.svg"
gzip -f "$OUT"/*.folded
echo "# finished $(date -u +%FT%TZ) status=0" >> "$C"

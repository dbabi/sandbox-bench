#!/usr/bin/env bash
# Runs internal/sandbox's integration tests as root on a GitHub runner, and fails when a test
# skipped or the named test did not pass. ci.yml and bench.yml call it:
#   hack/ci-integration.sh <-test.run pattern> <test that must pass>
set -euo pipefail
pattern=${1:?usage: ci-integration.sh <-test.run pattern> <test that must pass>}
want=${2:?usage: ci-integration.sh <-test.run pattern> <test that must pass>}
cd "$(dirname "$0")/.."
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
go test -c -o "$tmp/sandbox.test" ./internal/sandbox
sudo SANDBOX_BENCH_INTEGRATION=1 "$tmp/sandbox.test" -test.v -test.run "$pattern" | tee "$tmp/out"
if grep -q -- '--- SKIP' "$tmp/out"; then
  echo "ci-integration.sh: a test skipped; on the runner every selected test must run" >&2
  exit 1
fi
if ! grep -q -- "^--- PASS: $want " "$tmp/out"; then
  echo "ci-integration.sh: no '--- PASS: $want' line" >&2
  exit 1
fi

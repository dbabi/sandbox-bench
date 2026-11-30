#!/usr/bin/env bash
# Local quality gate: gofmt, go vet (host and linux), race tests, shellcheck.
set -euo pipefail
cd "$(dirname "$0")/.."
export GOPROXY=${GOPROXY:-direct}
unformatted=$(gofmt -l .)
if [[ -n $unformatted ]]; then
  echo "gofmt needed:"; echo "$unformatted"; exit 1
fi
go vet ./...
GOOS=linux GOARCH=arm64 go vet ./...
go test -race ./...
shellcheck hack/*.sh vm/sb-init
hack/docs-lint.sh
echo "check: ok"

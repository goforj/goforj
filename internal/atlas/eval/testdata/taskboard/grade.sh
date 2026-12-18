#!/usr/bin/env bash
# Run only in a disposable environment suitable for executing the submitted application.
set -euo pipefail
umask 077
here=$(cd "$(dirname "$0")" && pwd)
scratch=$(mktemp -d /tmp/atlas-taskboard-grade.XXXXXXXX)
trap 'rm -rf "$scratch"' EXIT
export GOWORK=off
unset GOFORJ_TOOLCHAIN
cp -pR "${1:?pass the submitted Project directory}" "$scratch/project"
cd "$scratch/project"
test "$(go list -m -f '{{.Path}}')" = example.com/taskboard
test "$(go list -m -f '{{if not .Replace}}{{.Version}}{{end}}' goforj.dev)" = "$(forj --version)"
export DB_DATABASE="$scratch/build.sqlite" NOTIFICATION_DRIVER=log QUEUE_DRIVER=workerpool
forj build
export ATLAS_TASKBOARD_BINARY="$scratch/app"
go build -o "$ATLAS_TASKBOARD_BINARY" ./cmd/app
test ! -e internal/testing/app/atlas_taskboard_test.go
cp "$here/taskboard_test.go" internal/testing/app/atlas_taskboard_test.go
go test -count=1 -timeout=2m -v -run '^TestAtlasTaskboard$' ./internal/testing/app | tee "$scratch/result"
grep -q '^--- PASS: TestAtlasTaskboard ' "$scratch/result"

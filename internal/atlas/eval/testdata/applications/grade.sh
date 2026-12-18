#!/usr/bin/env bash
# Run only in a disposable environment suitable for executing the submitted application.
set -euo pipefail
umask 077
here=$(cd "$(dirname "$0")" && pwd)
scratch=$(mktemp -d /tmp/atlas-app-grade.XXXXXXXX)
trap 'rm -rf "$scratch"' EXIT
export GOWORK=off
unset GOFORJ_TOOLCHAIN
cp -pR "${1:?pass the submitted Project directory}" "$scratch/project"
cd "$scratch/project"
case "$(go list -m -f '{{.Path}}')" in
  example.com/taskboard) scenario=taskboard ;;
  example.com/inventory) scenario=inventory ;;
  *) echo "Unknown application module" >&2; exit 1 ;;
esac
test "$(go list -m -f '{{if not .Replace}}{{.Version}}{{end}}' goforj.dev)" = "$(forj --version)"
export DB_DATABASE="$scratch/build.sqlite" NOTIFICATION_DRIVER=log QUEUE_DRIVER=workerpool
forj build
export ATLAS_APP_BINARY="$scratch/app"
go build -o "$ATLAS_APP_BINARY" ./cmd/app
case "$scenario" in
  taskboard)
    probe=TestAtlasTaskboard
    target=./internal/testing/app
    test ! -e "$target/atlas_taskboard_test.go"
    cp "$here/taskboard/taskboard_test.go" "$target/atlas_taskboard_test.go"
    ;;
  inventory)
    probe=TestAtlasInventory
    target="$here/inventory/inventory_test.go"
    export ATLAS_APP_ROOT="$PWD"
    ;;
esac
go test -count=1 -timeout=2m -v -run "^${probe}$" "$target" | tee "$scratch/result"
grep -q "^--- PASS: $probe " "$scratch/result"

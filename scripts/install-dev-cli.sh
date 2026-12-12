#!/usr/bin/env bash
set -eu

printf '[%s] Installing forj...\n' "$(date +%T)"
if ! go install ./cmd/forj; then
    printf '[%s] Install failed. Watching for the next change.\n' "$(date +%T)" >&2
    exit 1
fi

bin=$(go env GOBIN)
if [[ -z "$bin" ]]; then
    paths=$(go env GOPATH)
    bin="${paths%%:*}/bin"
fi
printf '[%s] Ready in %ss  %s/forj\n' "$(date +%T)" "$SECONDS" "$bin"

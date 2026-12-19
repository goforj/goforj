#!/usr/bin/env bash
set -euo pipefail

bundle="${1:?expected absolute bundle directory}"
plan="$bundle/shard-${2:?expected shard number}"
export FORJ_INTEGRATION_FORJ_PATH="$bundle/forj" GOWORK=off GOFLAGS=
test -s "$plan"
log="$(mktemp)"
trap 'rm -f "$log"' EXIT

# Match go test's package working directory, separate process and timeout.
while IFS=$'\t' read -r package name; do
  printf 'Running %s %s\n' "$package" "$name"
  (
    cd "$package"
    "$bundle/$package.test" -test.run="^${name}$" -test.count=1 -test.paniconexit0 -test.v -test.timeout=10m
  ) </dev/null | tee "$log"
  # The testing package exits successfully when a filter matches nothing.
  if ! grep -Eq "^--- (PASS|SKIP): ${name} " "$log"; then
    echo "Missing result for $package $name" >&2
    exit 1
  fi
done < "$plan"

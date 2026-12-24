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
    if [[ "-${CACHED_FIXTURES:-}-" == *"-$name-"* ]]; then
      export FORJ_FIXTURE_BUILD_CACHE="$RUNNER_TEMP/fixture-build"
    elif [[ "-${CACHED_DEMOS:-}-" == *"-$name-"* ]]; then
      export FORJ_FIXTURE_BUILD_CACHE="$RUNNER_TEMP/demo-build"
    fi
    "$bundle/$package.test" -test.run="^${name}$" -test.count=1 -test.paniconexit0 -test.v -test.timeout=10m
  ) </dev/null | tee "$log"
  # A missing test or a skipped prerequisite still gives the test binary exit status zero.
  if ! grep -Eq "^--- PASS: ${name} " "$log"; then
    echo "Missing passing result for $package $name" >&2
    exit 1
  fi
  if [[ "$name" == TestNativeModelFlow ]] && ! grep -q -- '--- PASS: TestNativeModelFlow/dev_SQL ' "$log"; then
    echo "Missing passing result for generated SQL methods" >&2
    exit 1
  fi
done < "$plan"

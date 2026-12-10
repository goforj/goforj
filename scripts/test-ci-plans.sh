#!/usr/bin/env bash
set -euo pipefail

scripts=$(cd "$(dirname "$0")" && pwd)
fixture=$(mktemp -d)
trap 'rm -rf "$fixture"' EXIT
cd "$fixture"
git init -q
git config user.name CI
git config user.email ci@example.invalid
git config commit.gpgsign false

commit() {
  git add --all
  git commit -qm "$1"
}

expect() {
  local actual=$1 expected=$2
  if [[ "$actual" != "$expected" ]]; then
    printf '%s\nExpected:\n%s\nGot:\n%s\n' "$(git log -1 --format=%s)" "$expected" "$actual" >&2
    exit 1
  fi
}

security() {
  local result
  result=$(DIFF_BASE="$1" bash "$scripts/ci-security-plan.sh")
  expect "$result" "go=$2"$'\n'"npm=$3"
}

containers() {
  local result
  result=$(DIFF_BASE="$1" GITHUB_EVENT_NAME="$2" bash "$scripts/ci-container-plan.sh")
  local images=${result%%$'\n'*}
  expect "$(jq -c 'map(.ref)' <<< "${images#images=}")" "$3"
  expect "${result##*$'\n'}" "test-image=$4"
}

mkdir -p integration/sub tools/renderwarm frontend .github/workflows templates/containers/mariadb
touch go.mod integration/go.mod tools/renderwarm/go.mod package-lock.json frontend/package-lock.json
touch integration/sub/prior.go
printf 'FROM mariadb:1\n' > templates/containers/mariadb/Dockerfile
printf '    image: adminer:1\n' > templates/docker-compose.yml.tmpl
commit 'full inventory'
go_all='[".","integration","tools/renderwarm"]'
npm_all='[".","frontend"]'
images_all='["adminer:1","mariadb:1"]'
security '' "$go_all" "$npm_all"
security 0000000000000000000000000000000000000000 "$go_all" "$npm_all"
containers '' schedule "$images_all" true

touch README.md
commit 'documentation changes'
security HEAD^ '[]' '[]'
containers HEAD^ pull_request '[]' false

printf 'package sub\n' > integration/sub/prior.go
commit 'a source change in a nested module'
security HEAD^ '["integration"]' '[]'

git mv integration/sub/prior.go 'moved source.go'
touch frontend/package.json
commit 'move Go source between modules and change one frontend'
security HEAD^ '[".","integration"]' '["frontend"]'

touch go.sum
commit 'shared Go dependencies'
security HEAD^ "$go_all" '[]'

touch .github/workflows/security.yml
commit 'shared security policy'
security HEAD^ "$go_all" "$npm_all"

printf 'FROM mariadb:2\n' > templates/containers/mariadb/Dockerfile
commit 'image bump'
containers HEAD^ pull_request '["mariadb:2"]' false

touch .github/workflows/container-security.yml
commit 'shared container policy'
containers HEAD^ pull_request '["adminer:1"]' false
containers HEAD^ push '["adminer:1","mariadb:2"]' true

mkdir -p containers/test-build
touch containers/test-build/Dockerfile
commit 'CI test image'
containers HEAD^ pull_request '[]' true

echo 'CI scan selection fixtures passed'

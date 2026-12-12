#!/usr/bin/env bash
set -euo pipefail

# Read both revisions from Git so a compose edit selects only newly referenced images.
images() {
  local rev=$1
  git grep -h -E '^[[:space:]]*(FROM|image:)[[:space:]]+' "$rev" -- \
    ':(glob)templates/containers/**/Dockerfile' \
    ':(glob)templates/containers/**/Dockerfile*.tmpl' \
    templates/docker-compose.yml.tmpl \
    ':(glob)templates/containers/developer-services/*.yml.tmpl' |
    awk '{print $2}' | LC_ALL=C sort -u
}

dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
base=${DIFF_BASE:-}
images HEAD > "$dir/current"
test -s "$dir/current"
if grep -Ev '^[A-Za-z0-9][A-Za-z0-9._:/@-]*$' "$dir/current"; then
  echo 'invalid container image reference' >&2
  exit 1
fi

test_image=true
if [[ -n "$base" && "$base" != 0000000000000000000000000000000000000000 ]]; then
  images "$base" > "$dir/base"
  LC_ALL=C comm -13 "$dir/base" "$dir/current" > "$dir/selected"
  shared=(.github/workflows/container-security.yml scripts/ci-container-plan.sh .trivyignore.yaml)
  if ! git diff --quiet "$base" HEAD -- "${shared[@]}"; then
    if [[ "${GITHUB_EVENT_NAME:-}" == pull_request ]]; then
      # Exercise the scan and artifact steps once before the full policy run on main.
      head -1 "$dir/current" >> "$dir/selected"
    else
      cp "$dir/current" "$dir/selected"
    fi
  fi
  if git diff --quiet "$base" HEAD -- containers/test-build .trivyignore.yaml; then
    test_image=false
    if [[ "${GITHUB_EVENT_NAME:-}" != pull_request ]] && ! git diff --quiet "$base" HEAD -- "${shared[@]}"; then
      test_image=true
    fi
  fi
else
  cp "$dir/current" "$dir/selected"
fi

matrix=$(sort -u "$dir/selected" | jq -Rsc 'split("\n") | map(select(length > 0) | {ref: ., name: gsub("[^A-Za-z0-9._-]"; "-")})')
echo "images=$matrix"
echo "test-image=$test_image"

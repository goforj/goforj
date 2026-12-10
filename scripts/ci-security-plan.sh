#!/usr/bin/env bash
set -euo pipefail

go_manifests=(go.mod '*/go.mod')
npm_manifests=(package-lock.json '*/package-lock.json')

# Use the longest tracked module prefix so moved and deleted files have the same ownership rules.
source_manifest() {
  local path="./$1" manifest prefix owner=''
  shift
  for manifest in "$@"; do
    prefix="./${manifest%go.mod}"
    if [[ "$path" == "$prefix"* && ${#manifest} -gt ${#owner} ]]; then
      owner=$manifest
    fi
  done
  if [[ -n "$owner" ]]; then
    printf '%s\0' "$owner"
  fi
}

select_manifests() {
  local base=${DIFF_BASE:-} path all_go=false all_npm=false
  local modules=()
  while IFS= read -r -d '' path; do
    modules+=("$path")
  done
  if [[ -z "${base//0/}" ]]; then
    git ls-files -z -- "${go_manifests[@]}" "${npm_manifests[@]}"
    return
  fi

  git diff --name-only --no-renames -z "$base" HEAD -- | {
    while IFS= read -r -d '' path; do
      case "$path" in
        .github/workflows/security.yml|scripts/ci-security-plan.sh)
          all_go=true
          all_npm=true
          ;;
        go.mod|*/go.mod|go.sum|*/go.sum|.github/govulncheck-exceptions.json|internal/coredeps/modules.go|scripts/generate-renderwarm.sh|scripts/check-vulnerabilities.sh)
          all_go=true
          ;;
        *.go)
          if [[ "$all_go" == false && ${#modules[@]} -gt 0 ]]; then
            source_manifest "$path" "${modules[@]}"
          fi
          ;;
        package.json|*/package.json|package-lock.json|*/package-lock.json)
          path="./$path"
          git ls-files -z -- ":(literal)${path%/*}/package-lock.json"
          ;;
      esac
    done
    if [[ "$all_go" == true ]]; then git ls-files -z -- "${go_manifests[@]}"; fi
    if [[ "$all_npm" == true ]]; then git ls-files -z -- "${npm_manifests[@]}"; fi
  }
}

git ls-files -z -- "${go_manifests[@]}" | select_manifests | jq -Rrs '
  def dirs($name):
    map(split("/") | select(last == $name) | .[:-1]
        | if length == 0 then "." else join("/") end) | unique;
  split("\u0000") |
  "go=\(dirs("go.mod") | tojson)",
  "npm=\(dirs("package-lock.json") | tojson)"
'

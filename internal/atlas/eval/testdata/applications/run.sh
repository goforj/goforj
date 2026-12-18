#!/usr/bin/env bash
# Launch a single clean session. The caller supplies a disposable Codex profile and model.
set -euo pipefail
umask 077
dir=$(cd "${1:?pass a prepared case directory}" && pwd)
model=${2:?pass an exact Codex model}
export CODEX_HOME="$dir/agent/.codex" GOWORK=off
unset GOFORJ_TOOLCHAIN
test -f "$CODEX_HOME/AGENTS.md"
test -s "$dir/prompt"
case "${dir##*/}" in
  atlas-outside|offline-outside) cd "$dir/elsewhere" ;;
  atlas-inside|offline-inside) cd "$dir/project" ;;
  *) echo "Expected a prepared application case" >&2; exit 1 ;;
esac
# A second session in a modified Project would invalidate the comparison.
mkdir "$dir/tmp"
export TMPDIR="$dir/tmp"
case "$(uname -s)" in
  Darwin) index="$HOME/Library/Caches/goforj/api-index" ;;
  *) index="${XDG_CACHE_HOME:-$HOME/.cache}/goforj/api-index" ;;
esac
mkdir -p "$index"
codex --version >"$dir/codex-version"
printf '%s\n' "$model" >"$dir/model"
codex exec --skip-git-repo-check --ephemeral --trust -s workspace-write \
  -c 'approval_policy="never"' -c 'features.multi_agent=false' \
  -c 'sandbox_workspace_write.exclude_slash_tmp=true' \
  --add-dir "$dir/project" --add-dir "$(go env GOCACHE)" --add-dir "$(go env GOMODCACHE)" \
  --add-dir "$index" --add-dir "$TMPDIR" --model "$model" -c 'model_reasoning_effort="medium"' \
  --json -o "$dir/final" "$(cat "$dir/prompt")" </dev/null >"$dir/log" 2>"$dir/err"

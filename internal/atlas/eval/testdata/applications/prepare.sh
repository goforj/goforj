#!/usr/bin/env bash
# Prepare one published Project and four fresh Codex workspaces without touching the maintainer's agent profiles.
set -euo pipefail
umask 077
here=$(cd "$(dirname "$0")" && pwd)
scenario=${1:-taskboard}
case "$scenario" in
  taskboard) name=Taskboard; components=cli,web_api,database_sqlite,auth,jobs,scheduler,notification ;;
  inventory) name=Inventory; components=cli,database_sqlite ;;
  *) echo "Expected taskboard or inventory" >&2; exit 1 ;;
esac
root=$(mktemp -d "/tmp/atlas-$scenario.XXXXXXXX")
# Match normal scaffold permissions inside the private trial directory.
umask 022
export GOWORK=off
unset GOFORJ_TOOLCHAIN
cd "$root"
forj --version >version
forj new --no-interaction --name="$name" --module="example.com/$scenario" \
  --path="$root/base" --components="$components" \
  --atlas=custom --atlas-agents=codex --atlas-surfaces=guidelines,skills --no-global >&2
(
  cd base
  test "$(go list -m -f '{{.Version}}' goforj.dev)" = "$(cat ../version)"
  forj build >&2
  go test ./... >&2
)
for mode in offline-inside atlas-inside offline-outside atlas-outside; do
  dir="$root/$mode"
  mkdir -p "$dir/elsewhere" "$dir/agent/.codex"
  cp -pR "$root/base" "$dir/project"
  (
    cd "$dir/project"
    export HOME="$dir/agent" CODEX_HOME="$dir/agent/.codex"
    forj atlas:install --global --agent codex --no-interaction >&2
    case "$mode" in
      offline*) rm "$CODEX_HOME/config.toml" ;;
      atlas*) forj atlas:install --no-global --agent codex --guidelines --skills --mcp --no-interaction >&2 ;;
    esac
  )
  cp -pR "$dir/project" "$dir/original"
  sed "s@PROJECT_ROOT@$dir/project@" "$here/$scenario/prompt.md" >"$dir/prompt"
done
printf '%s\n' "$root"

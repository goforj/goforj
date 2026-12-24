#!/usr/bin/env bash
# Compare two framework revisions in separate, disposable SQLite Projects.
set -euo pipefail

before=$(cd "$1" && pwd -P)
after=$(cd "$2" && pwd -P)
mkdir -p "$3"
output=$(cd "$3" && pwd -P)
work=$(mktemp -d /tmp/forj-previews.XXXXXXXX)
trap 'rm -r "$work"' EXIT
export GOWORK=off
unset NO_COLOR CI FORJ_COMMAND_ORIGIN
# A caller's database overrides must not follow the recorder into the fixtures.
for key in "${!DB_@}"; do unset "$key"; done
export DB_DRIVER=sqlite DB_DATABASE=./_data/sqlite/app.db

prepare_project() {
  local source=$1 project=$2
  mkdir "$project"
  go -C "$source" build -o "$project/forj" ./cmd/forj
  (
    cd "$project"
    cat > .goforj.yml <<EOF
project_name: Storefront
module_name: example.com/storefront
render:
  components:
    cli: true
    database_sqlite: true
    cache: true
    jobs: true
  module_replaces:
    goforj.dev: "$source"
EOF
    # Keep first-time module downloads and tool setup out of the recording.
    ./forj render
    ./forj build
  )
}

prepare_project "$before" "$work/before"
prepare_project "$after" "$work/after"

record_preview() {
  local name=$1 cols=$2
  shift 2
  forj-record --before "$work/before" --after "$work/after" --cols "$cols" \
    "$output/$name.gif" -- ./forj "$@"
}

record_preview render 72 render
record_preview build 60 build
record_preview resources 22 resources:show database
record_preview maker 80 make:migration create_orders --no-open
for project in "$work/before" "$work/after"; do
  (
    cd "$project"
    # Use the generated registration and replace only the sample schema.
    python3 - <<'PY'
from pathlib import Path
path, = Path('migrations/app/default').glob('*_create_orders.go')
source = path.read_text()
start = source.index('\t// New table\n')
end = source.index('\n}', start)
source = source[:start] + '\ts.CreateTable("orders",\n\t\tschema.ID("id"),\n\t)' + source[end:]
start = source.index('\t// New table:')
end = source.index('\n}', start)
path.write_text(source[:start] + '\ts.DropTable("orders")' + source[end:])
PY
    ./forj build
  )
done
record_preview preview 100 migrate --dry-run
record_preview migrate 100 migrate

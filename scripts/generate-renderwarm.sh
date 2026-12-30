#!/usr/bin/env bash

set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
out_dir="$repo_root/tools/renderwarm"
tmp_dir="$(mktemp -d)"
trap 'rm -rf "$tmp_dir"' EXIT

imports_file="$tmp_dir/imports.txt"
modules_file="$tmp_dir/modules.txt"
go_files_file="$tmp_dir/go-template-files.txt"
raw_imports_file="$tmp_dir/raw-imports.txt"
pinned_versions_file="$tmp_dir/pinned-versions.mod"
generated_go_mod="$tmp_dir/go.mod"

if [[ -f "$out_dir/go.mod" ]]; then
  cp "$out_dir/go.mod" "$pinned_versions_file"
else
  : > "$pinned_versions_file"
fi

module_for_import() {
  case "$1" in
    github.com/goforj/auth/authapp) echo "$1" ;;
    github.com/goforj/authz/rbac/ormrbac) echo "$1" ;;
    go.opentelemetry.io/otel/sdk/log|go.opentelemetry.io/otel/sdk/log/*) echo "go.opentelemetry.io/otel/sdk/log" ;;
    go.opentelemetry.io/otel/sdk/*) echo "go.opentelemetry.io/otel/sdk" ;;
    go.opentelemetry.io/proto/otlp/*) echo "go.opentelemetry.io/proto/otlp" ;;
    charm.land/lipgloss/v2/*) echo "charm.land/lipgloss/v2" ;;
    goforj.dev/orm/plugins/pgx) echo "goforj.dev/orm/plugins/pgx" ;;
    goforj.dev/search/driver/blevesearch) echo "goforj.dev/search/driver/blevesearch" ;;
    goforj.dev/search/*) echo "goforj.dev/search" ;;
    goforj.dev/events/eventscore) echo "goforj.dev/events/eventscore" ;;
    goforj.dev/events/eventscore/*) echo "goforj.dev/events/eventscore" ;;
    goforj.dev/events/driver/gcppubsubevents) echo "goforj.dev/events/driver/gcppubsubevents" ;;
    goforj.dev/events/driver/kafkaevents) echo "goforj.dev/events/driver/kafkaevents" ;;
    goforj.dev/events/driver/natsevents) echo "goforj.dev/events/driver/natsevents" ;;
    goforj.dev/events/driver/natsjetstreamevents) echo "goforj.dev/events/driver/natsjetstreamevents" ;;
    goforj.dev/events/driver/redisevents) echo "goforj.dev/events/driver/redisevents" ;;
    goforj.dev/events/driver/snsevents) echo "goforj.dev/events/driver/snsevents" ;;
    goforj.dev/events/driver/*) echo "$1" ;;
    goforj.dev/events/*) echo "goforj.dev/events" ;;
    goforj.dev/cache/driver/rediscache) echo "goforj.dev/cache/driver/rediscache" ;;
    goforj.dev/queue/driver/redisqueue) echo "goforj.dev/queue/driver/redisqueue" ;;
    goforj.dev/storage/driver/redisstorage) echo "goforj.dev/storage/driver/redisstorage" ;;
    goforj.dev/storage) echo "goforj.dev/storage" ;;
    goforj.dev/storage/storagecore) echo "goforj.dev/storage/storagecore" ;;
    goforj.dev/storage/storagetest/*) echo "goforj.dev/storage/storagetest" ;;
    goforj.dev/queue/*) echo "goforj.dev/queue" ;;
    github.com/klauspost/compress/*) echo "github.com/klauspost/compress" ;;
    github.com/labstack/echo/v4/*) echo "github.com/labstack/echo/v4" ;;
    github.com/gomodule/redigo/*) echo "github.com/gomodule/redigo" ;;
    github.com/shirou/gopsutil/v4/*) echo "github.com/shirou/gopsutil/v4" ;;
    github.com/stretchr/testify/*) echo "github.com/stretchr/testify" ;;
    golang.org/x/net/*) echo "golang.org/x/net" ;;
    golang.org/x/term/*) echo "golang.org/x/term" ;;
    golang.org/x/tools/*) echo "golang.org/x/tools" ;;
    *)
      root_module_for_import "$1"
      ;;
  esac
}

root_module_for_import() {
  local import_path="$1"
  local match
  if [[ "$import_path" == goforj.dev/* && -d "$repo_root/${import_path#goforj.dev/}" ]]; then
    echo goforj.dev
    return
  fi
  match="$(
    awk -v import_path="$import_path" '
      $1 == "require" || $1 == "(" || $1 == ")" || $1 ~ /^\/\// { next }
      $2 ~ /^v/ {
        module = $1
        if (import_path == module || index(import_path, module "/") == 1) {
          if (length(module) > length(best)) {
            best = module
          }
        }
      }
      END {
        if (best != "") {
          print best
        }
      }
    ' "$repo_root/go.mod"
  )"
  if [[ -n "$match" ]]; then
    echo "$match"
    return 0
  fi
  inferred_module_for_import "$import_path"
}

inferred_module_for_import() {
  local import_path="$1"
  case "$import_path" in
    goforj.dev/*)
      echo "$import_path" | cut -d/ -f1,2
      ;;
    gopkg.in/*)
      echo "$import_path" | awk -F/ '{ print $1 "/" $2 }'
      ;;
    charm.land/*/v[0-9]*)
      echo "$import_path" | awk -F/ '{ print $1 "/" $2 "/" $3 }'
      ;;
    github.com/*/*/v[0-9]*|golang.org/x/*/v[0-9]*)
      echo "$import_path" | awk -F/ '{ print $1 "/" $2 "/" $3 "/" $4 }'
      ;;
    charm.land/*/v[0-9]*/*)
      echo "$import_path" | awk -F/ '{ print $1 "/" $2 "/" $3 }'
      ;;
    github.com/*/*/v[0-9]*/*|golang.org/x/*/v[0-9]*/*)
      echo "$import_path" | awk -F/ '{ print $1 "/" $2 "/" $3 "/" $4 }'
      ;;
    github.com/*/*/*|golang.org/x/*/*)
      echo "$import_path" | awk -F/ '{ print $1 "/" $2 "/" $3 }'
      ;;
    *)
      echo "$import_path"
      ;;
  esac
}

root_version_for_module() {
  awk -v module="$1" '
    $1 == module && $2 ~ /^v/ {
      print $2
      exit
    }
  ' "$repo_root/go.mod"
}

generated_version_for_module() {
  local module="$1"
  local version
  version="$(awk -v module="$module" '
    $1 == module && $2 ~ /^v/ {
      print $2
      exit
    }
  ' "$pinned_versions_file")"
  if [[ -n "$version" ]]; then
    echo "$version"
    return 0
  fi
  git show HEAD:tools/renderwarm/go.mod 2>/dev/null \
    | awk -v module="$module" '
        $1 == module && $2 ~ /^v/ {
          print $2
          exit
        }
      '
}

override_version_for_module() {
  case "$1" in
    goforj.dev) echo "v0.58.0" ;;
    github.com/a-h/templ) echo "v0.3.1118" ;;
    go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp) echo "v0.73.0" ;;
    google.golang.org/grpc) echo "v1.86.0" ;;
    github.com/andybalholm/brotli) echo "v1.3.0" ;;
    go.opentelemetry.io/proto/otlp) echo "v1.12.0" ;;
    go.opentelemetry.io/otel/log|go.opentelemetry.io/otel/sdk/log|go.opentelemetry.io/otel/sdk) echo "v1.48.0" ;;
    github.com/charmbracelet/x/cellbuf) echo "v0.0.15" ;;
    github.com/goforj/auth/authapp) echo "v0.0.0-20261222224623-8bbeaf589874" ;;
    github.com/goforj/authz) echo "v0.3.1" ;;
    github.com/goforj/authz/rbac/ormrbac) echo "v0.1.0" ;;
    goforj.dev/orm) echo "v0.14.0" ;;
    goforj.dev/orm/plugins/pgx) echo "v0.1.0" ;;
    goforj.dev/feature) echo "v0.3.0" ;;
    goforj.dev/notification) echo "v0.2.1" ;;
    goforj.dev/search|goforj.dev/search/driver/blevesearch) echo "v0.3.0" ;;
    goforj.dev/cache) echo "v0.10.2" ;;
    goforj.dev/cache/cachecore) echo "v0.10.2" ;;
    goforj.dev/cache/driver/rediscache) echo "v0.10.2" ;;
    goforj.dev/events) echo "v0.5.2" ;;
    goforj.dev/events/eventscore) echo "v0.5.2" ;;
    goforj.dev/events/driver/gcppubsubevents) echo "v0.5.2" ;;
    goforj.dev/events/driver/kafkaevents) echo "v0.5.2" ;;
    goforj.dev/events/driver/natsevents) echo "v0.5.2" ;;
    goforj.dev/events/driver/natsjetstreamevents) echo "v0.5.2" ;;
    goforj.dev/events/driver/redisevents) echo "v0.5.2" ;;
    goforj.dev/events/driver/snsevents) echo "v0.5.2" ;;
    goforj.dev/godump) echo "v1.11.0" ;;
    goforj.dev/httpclient) echo "v0.6.0" ;;
    github.com/imroc/req/v3) echo "v3.61.0" ;;
    goforj.dev/mail) echo "v0.4.1" ;;
    goforj.dev/mail/mailses) echo "v0.4.0" ;;
    goforj.dev/metrics) echo "v0.3.0" ;;
    github.com/goforj/null/v6) echo "v6.0.2" ;;
    goforj.dev/queue/driver/redisqueue) echo "v0.8.0" ;;
    goforj.dev/storage/driver/redisstorage) echo "v0.21.0" ;;
    goforj.dev/storage) echo "v0.21.0" ;;
    goforj.dev/storage/storagecore) echo "v0.21.0" ;;
    goforj.dev/storage/storagetest) echo "v0.21.1" ;;
    goforj.dev/queue) echo "v0.8.1" ;;
    goforj.dev/scheduler/v2) echo "v2.6.0" ;;
    goforj.dev/validation) echo "v0.5.0" ;;
    goforj.dev/web) echo "v0.14.0" ;;
    github.com/klauspost/compress) echo "v1.21.0" ;;
    github.com/labstack/echo/v4) echo "v4.16.0" ;;
    github.com/labstack/echo/v5) echo "v5.5.0" ;;
    github.com/gomodule/redigo) echo "v1.9.3" ;;
    golang.org/x/net) echo "v0.65.0" ;;
    golang.org/x/tools) echo "v0.54.0" ;;
    *)
      return 1
      ;;
  esac
}

version_for_module() {
  local module="$1"
  local version
  version="$(root_version_for_module "$module")"
  if [[ -n "$version" ]]; then
    echo "$version"
    return 0
  fi
  version="$(override_version_for_module "$module" || true)"
  if [[ -n "$version" ]]; then
    echo "$version"
    return 0
  fi
  version="$(generated_version_for_module "$module")"
  if [[ -n "$version" ]]; then
    echo "$version"
    return 0
  fi
  return 1
}

cd "$repo_root"

find templates -path templates/legacy -prune -o -type f \( -name '*.go.tmpl' -o -name 'embed.go' \) -print | sort > "$go_files_file"

if [[ ! -s "$go_files_file" ]]; then
  echo "no Go template files found" >&2
  exit 1
fi

# Model hooks add imports when a user runs make:model after the initial render.
echo "makecmd/model_crypt.go" >> "$go_files_file"

: > "$raw_imports_file"
while IFS= read -r path; do
  if [[ "$path" == *_test.go.tmpl ]]; then
    awk '
      /^[[:space:]]*import[[:space:]]*\(/ {
        in_import = 1
        next
      }
      in_import && /^[[:space:]]*\)/ {
        in_import = 0
        next
      }
      in_import {
        print
        next
      }
      /^[[:space:]]*import[[:space:]]+/ {
        print
      }
    ' "$path" | grep -hEo '"(charm\.land/[^"]+|github\.com/[^"]+|go\.opentelemetry\.io/[^"]+|golang\.org/x/[^"]+|gopkg\.in/[^"]+)"' >> "$raw_imports_file" || true
    continue
  fi
  grep -hEo '"(charm\.land/[^"]+|github\.com/[^"]+|go\.opentelemetry\.io/[^"]+|golang\.org/x/[^"]+|gopkg\.in/[^"]+)"' "$path" >> "$raw_imports_file" || true
done < "$go_files_file"

{
  sed 's/^"//' "$raw_imports_file" \
    | sed 's/"$//' \
    | grep -Ev '^$' \
    | grep -E '^(charm\.land|github\.com|go\.opentelemetry\.io|golang\.org/x|gopkg\.in)/[A-Za-z0-9._/~+-]+(/[A-Za-z0-9._/~+-]+)*$' \
    | grep -Ev '^github\.com/goforj/goforj(/|$)'
  # Framework import paths also occur in telemetry scope strings. Select actual import lines.
  while IFS= read -r path; do
    awk '
      /^[[:space:]]*import[[:space:]]*\(/ { imports = 1 }
      /^[[:space:]]*\)/ { imports = 0 }
      imports || /^[[:space:]]*import[[:space:]]+/ {
        if (match($0, /"goforj\.dev\/[^"]+"/)) {
          print substr($0, RSTART + 1, RLENGTH - 2)
        }
      }
    ' "$path"
  done < "$go_files_file" | grep -v '/internal/'
  # The database generator selects SQL drivers outside the embedded templates.
  echo "goforj.dev/sqlite"
  echo "goforj.dev/orm/plugins/pgx"
  echo "github.com/go-sql-driver/mysql"
  # Feature managers are generated from Go source templates outside the .tmpl inventory.
  echo "goforj.dev/feature"
  echo "github.com/fsnotify/fsnotify"
  echo "golang.org/x/text/unicode/norm"
  # Notification managers are generated from Go source templates rather than embedded .tmpl files.
  echo "goforj.dev/notification"
  echo "goforj.dev/notification/driver/log"
  echo "goforj.dev/notification/driver/webhook"
  echo "github.com/gomodule/redigo/redis"
  echo "goforj.dev/events/driver/redisevents"
  echo "goforj.dev/queue/driver/redisqueue"
  echo "goforj.dev/storage/driver/redisstorage"
  echo "goforj.dev/cache/driver/rediscache"
  # Search managers are generated from Go source templates and have independently pinned backend modules.
  echo "goforj.dev/search/driver/blevesearch"
  echo "goforj.dev/search/driver/meilisearch"
  echo "goforj.dev/validation/input"
} | sort -u > "$imports_file"

if [[ ! -s "$imports_file" ]]; then
  echo "no external Go imports found" >&2
  exit 1
fi

{
  while IFS= read -r pkg; do
    module_for_import "$pkg"
  done < "$imports_file"
  # Align the generated build cache with the GoDump version validated by the host module.
  echo "goforj.dev/godump"
  # Keep the Storage core on the same revision as the root when warming generated builds.
  echo "goforj.dev/storage/storagecore"
  # The published framework can still require older versions of these host dependencies.
  echo "github.com/rogpeppe/go-internal"
  echo "github.com/shirou/gopsutil/v4"
  echo "golang.org/x/sys"
  # Lip Gloss v1 remains in generated framework graphs and needs the cell buffer compatible with ANSI v0.11.
  echo "github.com/charmbracelet/x/cellbuf"
  echo "google.golang.org/grpc"
  echo "github.com/andybalholm/brotli"
  # Template dependencies can otherwise select transitive releases with known archive and TLS defects.
  echo "filippo.io/edwards25519"
  echo "github.com/jackc/pgx/v5"
  echo "github.com/labstack/echo/v5"
  echo "github.com/moby/go-archive"
  # Pin the SQLite dependencies used by generated applications.
  echo "modernc.org/sqlite"
  echo "github.com/mattn/go-isatty"
  echo "github.com/quic-go/quic-go"
  echo "github.com/refraction-networking/utls"
  echo "golang.org/x/mod"
} | sort -u > "$modules_file"

mkdir -p "$out_dir"

{
  echo "// Code generated by scripts/generate-renderwarm.sh; DO NOT EDIT."
  echo
  echo "module goforj.dev/tools/renderwarm"
  echo
  awk '/^go / { print; exit }' "$repo_root/go.mod"
  echo
  echo "require ("
  while IFS= read -r module; do
    version="$(version_for_module "$module" || true)"
    if [[ -z "$version" ]]; then
      echo "missing pinned version for module: $module" >&2
      exit 1
    fi
    printf "\t%s %s\n" "$module" "$version"
  done < "$modules_file"
  echo ")"
  echo
  # Warm the framework sources that produced these templates, including unreleased changes.
  echo "replace goforj.dev => ../.."
} > "$generated_go_mod"
mv "$generated_go_mod" "$out_dir/go.mod"

{
  echo "// Code generated by scripts/generate-renderwarm.sh; DO NOT EDIT."
  echo
  echo "package main"
  echo
  echo "import ("
  while IFS= read -r pkg; do
    printf '\t_ "%s"\n' "$pkg"
  done < "$imports_file"
  echo ")"
  echo
  echo "func main() {}"
} > "$out_dir/main.go"

# The checked-in module must be directly consumable by read-only security and
# inventory tools, not only by the render cache job that previously tidied it.
(
  cd "$out_dir"
  GOWORK=off go mod tidy
)

echo "generated tools/renderwarm for $(wc -l < "$imports_file" | tr -d ' ') imports"

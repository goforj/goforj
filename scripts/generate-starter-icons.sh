#!/usr/bin/env bash

set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
starter_root="$repo_root/templates/starter-kits"
tmp_dir="$(mktemp -d)"
trap 'rm -rf "$tmp_dir"' EXIT

# Browser tabs and home screens use the same white mark in both themes.
sed -e '/^<!--/d' -e 's/#0C0A0E/#FFFFFF/g' -e 's/GoForj .* Tile/GoForj/' \
  "$starter_root/vue/frontend/src/assets/goforj-tile-dark.svg" > "$tmp_dir/goforj-icon.svg"
magick -background none -density 288 "$tmp_dir/goforj-icon.svg" \
  -resize 180x180 -strip "PNG32:$tmp_dir/goforj-touch-icon.png"

for kit in vue react templ-htmx; do
  cp "$tmp_dir/goforj-icon.svg" "$tmp_dir/goforj-touch-icon.png" "$starter_root/$kit/frontend/public/"
done

for kit in react templ-htmx; do
  for theme in light dark; do
    cp "$starter_root/react/frontend/src/assets/goforj-tile-$theme.svg" \
      "$starter_root/$kit/frontend/public/goforj-tile-$theme.svg"
  done
done

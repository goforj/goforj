#!/usr/bin/env bash
set -euo pipefail

# Go embeds real dependency trees under templates, even when Git ignores them.
# Install outside the checkout so a concurrent CLI build never sees a partial tree.
mkdir -p "$1"
cache="$(cd "$1" && pwd -P)/frontends"
if [[ "$cache" == "$(pwd -P)/templates/"* ]]; then
    echo "NODE_CACHE_DIR must be outside templates" >&2
    exit 1
fi
runtime=$(node -p '[process.platform, process.arch, process.versions.modules].join("-")')

link_frontend() {
    local frontend=$1 root key install modules backup
    root="$cache/$frontend"
    modules="$frontend/node_modules"
    key=$(cd "$frontend" && shasum -a 256 package.json package-lock.json | shasum -a 256 | cut -d' ' -f1)
    install="$root/$runtime-$key"

    if [[ ! -d "$install/node_modules" ]]; then
        mkdir -p "$root"
        local stage
        stage=$(mktemp -d "$root/install.XXXXXXXX")
        cp "$frontend/package.json" "$frontend/package-lock.json" "$stage/"
        (cd "$stage" && npm ci --include=dev --prefer-offline --no-audit --no-fund)
        if [[ -e "$install" ]]; then
            # A partially cleared cache may still contain the old manifests.
            mv "$install" "$(mktemp -d "$root/previous.XXXXXXXX")/incomplete"
        fi
        mv "$stage" "$install"
    fi

    if [[ -L "$modules" ]]; then
        if [[ $(readlink "$modules") == "$install/node_modules" ]]; then
            echo "Cached $frontend"
            return
        fi
        unlink "$modules"
    elif [[ -e "$modules" ]]; then
        # Preserve an existing local install, including any untracked changes.
        backup=$(mktemp -d "$root/previous.XXXXXXXX")
        mv "$modules" "$backup/node_modules"
        echo "Saved $modules in $backup"
    fi
    ln -s "$install/node_modules" "$modules"
    echo "Linked $frontend"
}

link_frontend "$2"
while IFS= read -r -d '' manifest; do
    link_frontend "${manifest%/package.json}"
done < <(find templates -name node_modules -prune -o -type f -path '*/frontend/package.json' -print0)

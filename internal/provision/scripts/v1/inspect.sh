set -eu
# Inspect the daemon on this machine, even if the login shell selects a remote context.
unset DOCKER_HOST DOCKER_CONTEXT DOCKER_TLS_VERIFY DOCKER_CERT_PATH
if command -v docker >/dev/null && docker --context default info >/dev/null 2>&1; then
    if docker compose version --short >/dev/null 2>&1; then
        echo ready
        exit 0
    fi
    . /etc/os-release
    if ! kind=$(missing_compose_package); then
        echo incomplete
        exit 0
    fi
else
    kind=$(installation_kind)
    if [ "$kind" = existing ]; then
        if command -v docker >/dev/null; then echo inaccessible; else echo existing; fi
        exit 0
    fi
    . /etc/os-release
fi
printf '%s %s %s %s %s\n' "$kind" "$ID" "$VERSION_ID" "$(uname -m)" "$(id -u)"

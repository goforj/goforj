set -eu
# Inspect the daemon on this machine, even if the login shell selects a remote context.
unset DOCKER_HOST DOCKER_CONTEXT DOCKER_TLS_VERIFY DOCKER_CERT_PATH
if command -v docker >/dev/null; then
    if ! docker --context default info >/dev/null 2>&1; then
        echo inaccessible
    elif ! docker compose version --short >/dev/null 2>&1; then
        echo incomplete
    else
        echo ready
    fi
elif command -v dockerd >/dev/null || command -v containerd >/dev/null ||
     command -v podman >/dev/null || command -v docker-compose >/dev/null ||
     [ -e /run/docker.sock ] || [ -d /var/lib/docker ] || [ -d /etc/docker ]; then
    echo existing
else
    . /etc/os-release
    printf 'fresh %s %s %s %s\n' "$ID" "$VERSION_ID" "$(uname -m)" "$(id -u)"
fi

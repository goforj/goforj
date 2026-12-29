set -eu
export DEBIAN_FRONTEND=noninteractive
# Serialize the host check and package transaction across simultaneous clients.
exec 9>/run/forj-provision.lock
flock -n 9 || { echo 'Host provisioning is already running' >&2; exit 1; }
. /etc/os-release
case "$ID:$VERSION_ID" in
    debian:13) packages="docker.io docker-cli docker-buildx docker-compose" ;;
    ubuntu:24.04) packages="docker.io docker-buildx docker-compose-v2" ;;
    *) echo 'Unsupported distribution' >&2; exit 1 ;;
esac
plugin=
case "$2" in
    fresh|client) current=$(installation_kind) ;;
    docker-compose|docker-compose-v2|docker-compose-plugin)
        unset DOCKER_HOST DOCKER_CONTEXT DOCKER_TLS_VERIFY DOCKER_CERT_PATH DOCKER_CONFIG
        current=$(missing_compose_package) || current=incomplete
        plugin=$2
        ;;
    *) echo 'Unknown installation plan' >&2; exit 1 ;;
esac
if [ "$current" != "$2" ]; then
    echo 'Container installation changed since inspection. Run host:provision --dry-run again.' >&2
    exit 1
fi
apt-get -o Acquire::Retries=2 -o APT::Update::Error-Mode=any update
if [ -n "$plugin" ]; then
    # Decline any transaction that needs additional package changes.
    if ! NEEDRESTART_MODE=l apt-get --trivial-only --no-upgrade --no-remove --no-install-recommends install "$plugin"; then
        echo "Could not install $plugin alone. Review the plan on the host with apt-get -s --no-install-recommends install $plugin" >&2
        exit 1
    fi
    exit 0
fi
apt-get -y --no-upgrade --no-remove --no-install-recommends install $packages
systemctl enable --now docker
docker --context default info >/dev/null
docker compose version
if [ "$1" = grant ]; then
    usermod -aG docker "${SUDO_USER:?missing sudo login}"
fi

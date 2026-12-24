set -eu
export DEBIAN_FRONTEND=noninteractive
# Serialize the host check and package transaction across simultaneous clients.
exec 9>/run/forj-provision.lock
flock -n 9 || { echo 'Host provisioning is already running' >&2; exit 1; }
# Recheck after privilege elevation. A login user's PATH can omit system daemons.
if command -v docker >/dev/null || command -v dockerd >/dev/null ||
   command -v containerd >/dev/null || command -v podman >/dev/null ||
   [ -e /run/docker.sock ] || [ -d /var/lib/docker ] || [ -d /etc/docker ]; then
    echo 'Existing container installation detected. Check the host manually.' >&2
    exit 1
fi
. /etc/os-release
case "$ID:$VERSION_ID" in
    debian:13) packages="docker.io docker-cli docker-buildx docker-compose" ;;
    ubuntu:24.04) packages="docker.io docker-buildx docker-compose-v2" ;;
    *) echo 'Unsupported distribution' >&2; exit 1 ;;
esac
apt-get -o Acquire::Retries=2 -o APT::Update::Error-Mode=any update
apt-get -y --no-remove --no-install-recommends install $packages
systemctl enable --now docker
docker --context default info >/dev/null
docker compose version
if [ "$1" = grant ]; then
    usermod -aG docker "${SUDO_USER:?missing sudo login}"
fi

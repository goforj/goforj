# A client can be installed for remote builds without a local engine. Recheck
# under sudo because the login shell may not include the daemon's directory.
installation_kind() {
    if command -v dockerd >/dev/null || command -v containerd >/dev/null ||
       command -v podman >/dev/null || [ -e /run/docker.sock ] ||
       [ -d /var/lib/docker ] || [ -d /etc/docker ] || [ -d /var/lib/containerd ] ||
       [ -e /run/containerd/containerd.sock ] || [ -f /usr/lib/systemd/system/docker.service ] ||
       [ -f /etc/systemd/system/docker.service ]; then
        echo existing
    elif command -v docker >/dev/null; then
        if [ "$(command -v docker)" = /usr/bin/docker ] &&
           [ "$(dpkg-query -S /usr/bin/docker 2>/dev/null)" = 'docker-cli: /usr/bin/docker' ] &&
           { ! command -v docker-compose >/dev/null ||
             [ "$(dpkg-query -S "$(command -v docker-compose)" 2>/dev/null)" = 'docker-compose: /usr/bin/docker-compose' ]; }; then
            echo client
        else
            echo existing
        fi
    elif command -v docker-compose >/dev/null; then
        echo existing
    else
        echo fresh
    fi
}

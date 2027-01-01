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

# A failed version check can mean a broken or shadowed plugin. Only add a
# package when Docker can list its plugins and the CLI has a known apt owner.
missing_compose_package() {
    [ "$(command -v docker)" = /usr/bin/docker ] || return 1
    ! command -v docker-compose >/dev/null || return 1
    owner=$(dpkg-query -S /usr/bin/docker 2>/dev/null) || return 1
    case "$ID:$owner" in
        'debian:docker-cli: /usr/bin/docker') package=docker-compose ;;
        'ubuntu:docker.io: /usr/bin/docker') package=docker-compose-v2 ;;
        'debian:docker-ce-cli: /usr/bin/docker'|'ubuntu:docker-ce-cli: /usr/bin/docker') package=docker-compose-plugin ;;
        *) return 1 ;;
    esac
    if dpkg-query -W -f='${db:Status-Status}\n' docker-compose docker-compose-v2 docker-compose-plugin 2>/dev/null |
        grep -qvE '^(not-installed|config-files)$'; then
        return 1
    fi
    found=$(docker --context default info --format '{{range .ClientInfo.Plugins}}{{if eq .Name "compose"}}present{{end}}{{end}}' 2>/dev/null) || return 1
    [ -z "$found" ] || return 1
    echo "$package"
}

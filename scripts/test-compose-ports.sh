#!/usr/bin/env bash
# Exercise the real CLI with both transports on one host port. Keep the test listeners on loopback.
set -euo pipefail
umask 077
if [[ $# -gt 1 || ${1:-} == -* ]]; then
  echo "Usage: $0 [USER@HOST]" >&2
  exit 2
fi
cd "$(dirname "$0")/.."
host=${1:-}
if [[ -n "$host" ]]; then
  unset DOCKER_CONTEXT
  export DOCKER_HOST="ssh://$host"
fi

# The client runs on the Docker host, even when the CLI runs on another architecture.
host_python() {
  if [[ -n "$host" ]]; then
    ssh -o BatchMode=yes "$host" python3 - "$@"
  else
    python3 - "$@"
  fi
}
port=$(host_python <<'PY'
import socket
with socket.socket() as tcp, socket.socket(type=socket.SOCK_DGRAM) as udp:
    tcp.bind(("127.0.0.1", 0))
    udp.bind(tcp.getsockname())
    print(tcp.getsockname()[1])
PY
)
[[ $port =~ ^[0-9]+$ ]]
work=$(mktemp -d /tmp/forj-ports.XXXXXXXX)
name=ports$(echo "${work##*.}" | tr '[:upper:]' '[:lower:]')
project=$name-production
bundle=$work/source/deploy/production
select_project="label=com.docker.compose.project=$project"
cleanup_ports() {
  local result=$?
  set +e
  if [[ -f "$bundle/compose.yaml" ]]; then
    docker compose -p "$project" -f "$bundle/compose.yaml" down --volumes --remove-orphans || result=1
    for network in $(docker network ls --filter "$select_project" -q); do
      docker network rm "$network" >/dev/null || result=1
    done
    for tag in "$project-app" "$project-forj-ports"; do
      if docker image inspect "$tag" >/dev/null 2>&1; then
        docker image rm "$tag" >/dev/null || result=1
      fi
    done
  fi
  rm -rf -- "$work"
  exit "$result"
}
trap cleanup_ports EXIT
test -z "$(docker ps -aq --filter "$select_project")"
test -z "$(docker volume ls -q --filter "$select_project")"
test -z "$(docker network ls -q --filter "$select_project")"
go build -o "$work/forj" ./cmd/forj
export PATH="$work:$PATH"
cd "$work"
forj new --name "$name" --module example.com/ports --path source --components cli,web_api,docker --no-global --atlas skip --no-interaction
cd source
cat >cmd/app/echo.go <<'GO'
package main

import (
	"bytes"
	"net"
	"os"
)

// init gives the test App a UDP endpoint without binding a socket for health or CLI commands.
func init() {
	if len(os.Args) != 1 {
		return
	}
	conn, err := net.ListenPacket("udp4", ":7000")
	if err != nil {
		panic(err)
	}
	go func() {
		var buf [16]byte
		for {
			n, sender, err := conn.ReadFrom(buf[:])
			if err != nil {
				return
			}
			if bytes.Equal(buf[:n], []byte("ping")) {
				conn.WriteTo([]byte("pong"), sender)
			}
		}
	}()
}
GO

probe_ports() {
  host_python "$port" "$1" <<'PY'
import http.client, socket, sys
port = int(sys.argv[1])
for _ in range(int(sys.argv[2])):
    client = http.client.HTTPConnection("127.0.0.1", port, timeout=4)
    client.request("GET", "/api/v1/hello")
    response = client.getresponse()
    assert (response.status, response.read()) == (200, b"Hello, World!")
    client.close()
    with socket.socket(type=socket.SOCK_DGRAM) as udp:
        udp.settimeout(3)
        udp.connect(("127.0.0.1", port))
        udp.send(b"ping")
        assert udp.recv(16) == b"pong"
print(f"Verified {sys.argv[2]} TCP and UDP round trips on port {port}.")
PY
}
check_listeners() {
  grep -Fq "\"tcp:$port\":\"app:3000\"" "$1"
  grep -Fq "\"udp:$port\":\"app:7000\"" "$1"
}
first_deploy() {
  if [[ -n "$host" ]]; then
    forj deploy --host "$host" "$@"
  else
    forj deploy "$@"
  fi
}

first_deploy --publish "$port:3000/tcp" --publish "$port:7000/udp" --dry-run --json >"$work/preview"
check_listeners "$work/preview"
test ! -d "$bundle"
first_deploy --no-interaction --json >"$work/initial"
cp deploy/production.yml "$work/private-binding"
cp _data/forj/production-releases.json "$work/private-history"
cat >"$bundle/compose.override.yaml" <<YAML
services:
  forj-ports:
    ports: !override
      - "127.0.0.1:$port:$port/tcp"
      - "127.0.0.1:$port:$port/udp"
YAML
first_deploy --publish "$port:3000/tcp" --publish "$port:7000/udp" --json >"$work/deployed"
check_listeners "$work/deployed"
probe_ports 20
cp "$bundle/.env" "$work/first.env"
docker ps --filter "$select_project" -q | sort >"$work/before"
test "$(wc -l <"$work/before")" -eq 2

# A second Project must leave both listeners alone, even when its App cannot build.
(
  cd "$work"
  forj new --name "other$name" --module example.com/other --path other --components cli,web_api,docker --no-global --atlas skip --no-interaction
  cd other
  printf 'package main\n\nvar _ = missingSymbol\n' >cmd/app/broken.go
  for protocol in tcp udp; do
    if first_deploy --publish "$port:7000/$protocol" --json >"$work/result" 2>"$work/conflict"; then
      echo "Second Project unexpectedly published $port/$protocol" >&2
      exit 1
    fi
    grep -Fiq "$protocol port $port is already published by Docker container" "$work/conflict"
    test ! -s "$work/result"
    test ! -e deploy/production
    test ! -e deploy/production.yml
  done
)
time forj deploy --json >"$work/repeat"
check_listeners "$work/repeat"
docker ps --filter "$select_project" -q | sort >"$work/after"
cmp "$work/before" "$work/after"
cmp "$work/first.env" "$bundle/.env"
forj deploy:status --json >"$work/status"
check_listeners "$work/status"
forj --env production restart forj-ports
forj --env production up
probe_ports 20

# A clean CI checkout needs to carry the publication decision across deployments.
mv deploy/production.yml "$work/binding"
mv _data/forj/production-releases.json "$work/releases"
if first_deploy --no-interaction >"$work/ci.log" 2>&1; then
  echo "A clean checkout forgot the live public ports" >&2
  exit 1
fi
grep -Fq "FORJ_PUBLISH" "$work/ci.log"
# A previous private checkout has valid history for the same daemon but no knowledge of these ports.
cp "$work/private-binding" deploy/production.yml
cp "$work/private-history" _data/forj/production-releases.json
if first_deploy --no-interaction >"$work/stale.log" 2>&1; then
  echo "A stale checkout left public ports on a private deployment" >&2
  exit 1
fi
grep -Fq "FORJ_PUBLISH" "$work/stale.log"
mv "$work/binding" deploy/production.yml
mv "$work/releases" _data/forj/production-releases.json
probe_ports 10

rm "$bundle/compose.override.yaml"
forj deploy --publish none --json >"$work/private"
forj deploy:status --json >"$work/status"
if grep -q '"listeners"' "$work/status" "$work/private"; then
  echo "Port publication was not withdrawn" >&2
  exit 1
fi
test -z "$(docker ps -aq --filter "$select_project" --filter label=com.docker.compose.service=forj-ports)"
test -z "$(docker network ls -q --filter "$select_project" --filter label=com.docker.compose.network=ports)"
cmp "$work/first.env" "$bundle/.env"
forj --env production app about --json >"$work/about"
grep -Eq '"environment":[[:space:]]*"production"' "$work/about"
echo "Verified private deployment, publication, port conflicts, restart, missing or stale settings, port removal and private App access."

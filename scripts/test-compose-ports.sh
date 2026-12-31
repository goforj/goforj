#!/usr/bin/env bash
# Exercise the real CLI with both transports on one host port. Keep the test listeners on loopback.
set -euo pipefail
umask 077
usage() {
  echo "Usage: [FORJ_PORTS_CONTEXT=CONTEXT] $0 [--soak-minutes N] [USER@HOST]" >&2
  exit 2
}
soak_minutes=0
if [[ ${1:-} == --soak-minutes ]]; then
  [[ ${2:-} =~ ^[1-9][0-9]*$ ]] || usage
  soak_minutes=$2
  shift 2
fi
if [[ $# -gt 1 || ${1:-} == -* ]]; then
  usage
fi
cd "$(dirname "$0")/.."
host=${1:-${FORJ_PORTS_HOST:-}}
context=${FORJ_PORTS_CONTEXT:-${DOCKER_CONTEXT:-}}
if [[ -n $host && -n ${FORJ_PORTS_CONTEXT:-} ]]; then usage; fi
export GOWORK=off
unset CI FORJ_HOST FORJ_DOMAIN FORJ_INGRESS FORJ_PUBLISH FORJ_INGRESS_IMAGE
if [[ -n $host ]]; then
  unset DOCKER_CONTEXT
  export DOCKER_HOST="ssh://$host"
  destination_key=host
  destination=$host
else
  context=${context:-$(docker context show)}
  unset DOCKER_HOST
  export DOCKER_CONTEXT=$context
  destination_key=context
  destination=$context
fi
[[ $destination =~ ^[a-zA-Z0-9_.@:/-]+$ ]] || usage
probe_host=${FORJ_PORTS_PROBE_HOST:-$host}

# host_python runs probes on the Docker host. Remote contexts can set FORJ_PORTS_PROBE_HOST.
host_python() {
  if [[ -n "$probe_host" ]]; then
    ssh -o BatchMode=yes "$probe_host" python3 - "$@"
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
projects=("$project" "other$name-production" "portable$name-production")
bundle=$work/portable/deploy/production
select_project="label=com.docker.compose.project=$project"
# cleanup_ports removes only exact fixture project resources, including host recovery volumes.
cleanup_ports() {
  local result=$? fixture id
  trap - EXIT
  set +e
  for fixture in "${projects[@]}"; do
    while read -r id; do
      [[ -z $id ]] || docker rm -fv "$id" >/dev/null || result=1
    done < <(docker ps -aq --filter "label=com.docker.compose.project=$fixture")
    while read -r id; do
      [[ -z $id ]] || docker network rm "$id" >/dev/null || result=1
    done < <(docker network ls -q --filter "label=com.docker.compose.project=$fixture")
    while read -r id; do
      [[ -z $id ]] || docker volume rm "$id" >/dev/null || result=1
    done < <(docker volume ls -q --filter "label=com.docker.compose.project=$fixture")
    if docker volume inspect "forj-deploy-state-$fixture" >/dev/null 2>&1; then
      docker volume rm "forj-deploy-state-$fixture" >/dev/null || result=1
    fi
    while read -r id; do
      [[ -z $id ]] || docker image rm --no-prune "$id" >/dev/null || result=1
    done < <(docker image ls --format '{{.Repository}}:{{.Tag}}' --filter "label=com.docker.compose.project=$fixture" | sort -u)
    while read -r id; do
      [[ -z $id ]] || docker image rm --no-prune "$id" >/dev/null || result=1
    done < <(docker image ls -aq --filter "label=com.docker.compose.project=$fixture" --filter dangling=true | sort -u)
  done
  if [[ $result != 0 ]]; then
    echo "Port acceptance failed. Private transcripts retained at $work" >&2
  else
    rm -rf -- "$work"
  fi
  exit "$result"
}
for fixture in "${projects[@]}"; do
  test -z "$(docker ps -aq --filter "label=com.docker.compose.project=$fixture")"
  test -z "$(docker volume ls -q --filter "label=com.docker.compose.project=$fixture")"
  test -z "$(docker network ls -q --filter "label=com.docker.compose.project=$fixture")"
  if docker volume inspect "forj-deploy-state-$fixture" >/dev/null 2>&1; then
    echo "Refusing existing state for $fixture" >&2
    exit 1
  fi
done
trap cleanup_ports EXIT
export FORJ_CONFIG_DIR=$work/settings
if [[ -n ${FORJ_INTEGRATION_FORJ_PATH:-} ]]; then
  cp "$FORJ_INTEGRATION_FORJ_PATH" "$work/forj"
else
  go build -o "$work/forj" ./cmd/forj
fi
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
			if n == 12 && bytes.Equal(buf[:4], []byte("ping")) {
				copy(buf[:4], "pong")
				conn.WriteTo(buf[:n], sender)
			}
		}
	}()
}
GO

probe_ports() {
  host_python "$port" "$1" "${2:-0}" "${3:-both}" <<'PY'
import http.client, socket, sys, time
port, rounds, minutes = map(int, sys.argv[1:4])

def check_tcp():
    client = http.client.HTTPConnection("127.0.0.1", port, timeout=4)
    client.request("GET", "/api/v1/hello")
    response = client.getresponse()
    if (response.status, response.read()) != (200, b"Hello, World!"):
        raise RuntimeError(f"Unexpected TCP response with status {response.status}")
    client.close()

def open_udp():
    udp = socket.socket(type=socket.SOCK_DGRAM)
    udp.settimeout(3)
    udp.connect(("127.0.0.1", port))
    return udp

def check_udp(udp, sequence):
    tag = sequence.to_bytes(8, "big")
    udp.send(b"ping" + tag)
    if udp.recv(16) != b"pong" + tag:
        raise RuntimeError(f"Unexpected UDP reply for sequence {sequence}")

if sys.argv[4] == "tcp-only":
    check_tcp()
    with open_udp() as udp:
        udp.settimeout(1)
        try:
            check_udp(udp, 0)
        except (ConnectionRefusedError, socket.timeout):
            sys.exit(0)
        raise RuntimeError(f"UDP port {port} still serves traffic")

for i in range(rounds):
    check_tcp()
    with open_udp() as udp:
        check_udp(udp, i)
if rounds:
    print(f"Verified {rounds} TCP and UDP round trips on port {port}.")
if minutes:
    # The second sender keeps its source port across the proxy's five-second idle timeout.
    with open_udp() as active, open_udp() as occasional:
        start = time.monotonic()
        for tick in range(1, minutes * 60 + 1):
            time.sleep(max(0, start + tick - time.monotonic()))
            check_tcp()
            check_udp(active, 2 * tick)
            if tick % 10 == 0:
                check_udp(occasional, 2 * tick + 1)
            if tick % 60 == 0:
                print(f"Minute {tick // 60}/{minutes} verified {tick} TCP and {tick + tick // 10} UDP exchanges.", flush=True)
PY
}
service_instances() {
  docker ps --filter "$select_project" -q | while read -r container; do
    docker inspect --format '{{.Id}} {{.State.StartedAt}} {{.RestartCount}}' "$container"
  done | sort
}
check_listeners() {
  grep -Fq "\"tcp:$port\":\"app:3000\"" "$1"
  grep -Fq "\"udp:$port\":\"app:7000\"" "$1"
}
check_withdrawal() {
  local proxies networks
  proxies=$(docker ps -aq --filter "$select_project" --filter label=com.docker.compose.service=forj-ports)
  networks=$(docker network ls -q --filter "$select_project" --filter label=com.docker.compose.network=ports)
  [[ -z $proxies && -z $networks ]]
}
# first_deploy keeps each source mutation explicit and repeatable across checkouts.
first_deploy() {
  forj deploy --target production --no-interaction "$@"
}
# configure_target shares only transport and requested exposure, never release state.
configure_target() {
  cat >deploy.yaml <<YAML
targets:
  production:
    $destination_key: $destination
YAML
}
# app_key compares production settings without depending on checkout-local secrets.
app_key() {
  local id
  id=$(docker ps -q --filter "$select_project" --filter label=com.docker.compose.service=app)
  test -n "$id"
  docker exec "$id" printenv APP_KEY
}
expect_refusal() {
  local message=$1
  shift
  if "$@" >"$work/refusal.log" 2>&1; then
    echo "Unexpected success running $* from $PWD" >&2
    exit 1
  fi
  if ! grep -Fq "$message" "$work/refusal.log"; then
    echo "Expected $* to report '$message' from $PWD" >&2
    tail -n 5 "$work/refusal.log" >&2
    exit 1
  fi
}

configure_target
first_deploy --publish "$port:3000/tcp" --publish "$port:7000/udp" --dry-run --json >"$work/preview"
check_listeners "$work/preview"
test ! -d deploy
first_deploy --json >"$work/initial"
test ! -e deploy/production/compose.yaml
app_key >"$work/first.key"
mkdir -p deploy/production
cat >deploy/production/compose.override.yaml <<YAML
services:
  forj-ports:
    ports: !override
      - "127.0.0.1:$port:$port/tcp"
      - "127.0.0.1:$port:$port/udp"
YAML
first_deploy --publish "$port:3000/tcp" --publish "$port:7000/udp" --json >"$work/deployed"
check_listeners "$work/deployed"
probe_ports 20
docker ps --filter "$select_project" -q | sort >"$work/before"
test "$(wc -l <"$work/before")" -eq 2

# Conflicts precede compilation, even for a second Project with invalid App source.
(
  cd "$work"
  forj new --name "other$name" --module example.com/other --path other --components cli,web_api,docker --no-global --atlas skip --no-interaction
  cd other
  configure_target
  printf 'package main\n\nvar _ = missingSymbol\n' >cmd/app/broken.go
  for protocol in tcp udp; do
    expect_refusal "$(printf %s "$protocol" | tr '[:lower:]' '[:upper:]') port $port is already published by Docker container" first_deploy --publish "$port:7000/$protocol" --json
    test ! -e deploy/production/compose.yaml
    test ! -e deploy/production.yml
  done
)
time first_deploy --json >"$work/repeat"
check_listeners "$work/repeat"
docker ps --filter "$select_project" -q | sort >"$work/after"
cmp "$work/before" "$work/after"
app_key >"$work/repeat.key"
cmp "$work/first.key" "$work/repeat.key"
forj deploy:status --target production --json >"$work/status"
check_listeners "$work/status"
forj use production --no-interaction restart forj-ports
forj use production --no-interaction up
probe_ports 20
if [[ $soak_minutes != 0 ]]; then
  service_instances >"$work/started"
  test "$(wc -l <"$work/started")" -eq 2
  probe_ports 0 "$soak_minutes"
  service_instances >"$work/finished"
  cmp "$work/started" "$work/finished"
fi

# A fresh identity receives source, shared transport and loopback intent, never local release files.
git init -q
git add -- .gitignore .goforj.yml .env.example app cmd go.mod go.sum internal containers docker-compose.yml deploy.yaml
git add -f -- deploy/production/compose.override.yaml
git -c core.hooksPath=/dev/null -c user.name=Fixture -c user.email=fixture@example.com commit --no-gpg-sign -qm 'test: prepare ports team checkout'
git clone -q --no-local . "$work/fresh"
(
  cd "$work/fresh"
  export CI=true FORJ_CONFIG_DIR=$work/fresh-settings
  test ! -e deploy/production/.env
  test ! -e deploy/production/compose.yaml
  test ! -e _data/forj/production-releases.json
  forj deploy:status --target production --json >"$work/fresh-status"
  check_listeners "$work/fresh-status"
  forj use production --no-interaction up
  first_deploy --json >"$work/fresh-deployed"
  check_listeners "$work/fresh-deployed"
  test ! -e deploy/production/compose.yaml
)
probe_ports 10
app_key >"$work/fresh.key"
cmp "$work/first.key" "$work/fresh.key"

rm deploy/production/compose.override.yaml
expect_refusal 'remove forj-ports from deploy/production/compose.override.yaml' first_deploy --publish none
probe_ports 2
: >deploy/production/compose.override.yaml
first_deploy --publish none --json >"$work/private"
forj deploy:status --target production --json >"$work/status"
if grep -q '"listeners"' "$work/status" "$work/private"; then
  echo "Port publication was not withdrawn" >&2
  exit 1
fi
check_withdrawal
# The CI checkout can still declare the original public mappings. Only an
# explicit publish action should reopen either protocol on this host.
printf '    publish: ["%s:3000/tcp", "%s:7000/udp"]\n' "$port" "$port" >>deploy.yaml
CI=true FORJ_CONFIG_DIR="$work/withdrawn-settings" first_deploy --json >"$work/still-private"
check_withdrawal
cp "$work/fresh/deploy/production/compose.override.yaml" deploy/production/compose.override.yaml
first_deploy --publish "$port:3000/tcp" --publish "$port:7000/udp" --json >"$work/reopened"
check_listeners "$work/reopened"
probe_ports 2
# Replace the pair with TCP alone, leaving both defaults in the CI checkout.
cat >deploy/production/compose.override.yaml <<YAML
services:
  forj-ports:
    ports: !override
      - "127.0.0.1:$port:$port/tcp"
YAML
first_deploy --publish "$port:3000/tcp" --json >"$work/tcp-only"
CI=true FORJ_CONFIG_DIR="$work/tcp-settings" first_deploy --json >"$work/tcp-repeat"
forj deploy:status --target production --json >"$work/tcp-status"
for report in "$work/tcp-only" "$work/tcp-repeat" "$work/tcp-status"; do
  grep -Fq "\"tcp:$port\":\"app:3000\"" "$report"
  if grep -q '"udp:' "$report"; then
    echo "A closed UDP listener returned after a TCP-only deploy" >&2
    exit 1
  fi
done
probe_ports 1 0 tcp-only
: >deploy/production/compose.override.yaml
first_deploy --publish none --json >"$work/closed-again"
check_withdrawal
echo "Verified CI kept TCP and UDP closed until explicitly republished."
app_key >"$work/private.key"
cmp "$work/first.key" "$work/private.key"
forj use production app about --json >"$work/about"
grep -Eq '"environment":[[:space:]]*"production"' "$work/about"

# Portable deployment has its own Project and needs no source host record.
# Both private and public bundles use the same App build and production settings.
cp cmd/app/echo.go "$work/echo.go"
cd "$work"
forj new --name "portable$name" --module example.com/portable --path portable --components cli,web_api,docker --no-global --atlas skip --no-interaction
cd portable
cp "$work/echo.go" cmd/app/echo.go
arch=$(docker version --format '{{.Server.Arch}}')
forj deploy:render --arch "$arch"
cp -R "$bundle" "$work/private-bundle"
cat >"$bundle/compose.override.yaml" <<YAML
services:
  forj-ports:
    ports: !override
      - "127.0.0.1:$port:$port/tcp"
      - "127.0.0.1:$port:$port/udp"
YAML
forj deploy:render --arch "$arch" --publish "$port:3000/tcp" --publish "$port:7000/udp"
project=portable$name-production
select_project="label=com.docker.compose.project=$project"
(cd "$bundle" && forj --confirm "$project" deploy)
probe_ports 10
(
  cd "$work/private-bundle"
  for operation in up deploy; do
    expect_refusal 'forj deploy --publish none' forj --confirm "$project" "$operation"
  done
  forj --confirm "$project" deploy --publish none
  check_withdrawal
  forj about --json >"$work/bundle-about"
  grep -Eq '"environment":[[:space:]]*"production"' "$work/bundle-about"
)
(cd "$bundle" && forj --confirm "$project" deploy)
probe_ports 10
(cd "$work/private-bundle" && forj --confirm "$project" deploy --publish none)
check_withdrawal
echo "Verified host-backed publication, conflicts, restart, fresh-checkout recovery, settings preservation, source withdrawal, and portable publication and withdrawal."

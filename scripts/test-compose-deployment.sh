#!/usr/bin/env bash
# Exercise the source CLI and real Compose against an isolated ACME issuer.
set -Eeuo pipefail
umask 077
sqlite=false
while [[ ${1:-} == --sqlite ]]; do
  sqlite=true
  shift
done
if [[ $# != 1 && ( $# != 2 || -z ${2:-} ) ]]; then
  echo "Usage: DOCKER_CONTEXT=isolated $0 [--sqlite] TRUSTED_INGRESS_IMAGE [USER@HOST]" >&2
  exit 2
fi
cd "$(dirname "$0")/.."
export GOWORK=off
unset CI FORJ_HOST FORJ_DOMAIN FORJ_INGRESS FORJ_PUBLISH FORJ_INGRESS_IMAGE
target=${2:-}
recovery_source_ready=false
recovery_alpine=alpine@sha256:469c9ea410b9215eaee7976ba6c0639039b444be8e5d638f7abbada189971eb2
if [[ -n ${FORJ_RECOVERY_SOURCE_HOST:-} ]]; then
  if ! $sqlite || [[ -n $target || -z ${DOCKER_CONTEXT:-} || ! $FORJ_RECOVERY_SOURCE_HOST =~ ^[a-zA-Z0-9_.-]+@[a-zA-Z0-9_.-]+$ ]]; then
    echo "Recovery proof requires --sqlite, an explicit local DOCKER_CONTEXT and FORJ_RECOVERY_SOURCE_HOST=user@host." >&2
    exit 2
  fi
  source scripts/test-deployment-recovery.sh
fi
if [[ -n "$target" ]]; then
  # All fixture resources and commands use the same isolated daemon.
  unset DOCKER_CONTEXT
  export DOCKER_HOST="ssh://$target"
  destination_key=host
  destination=$target
else
  if [[ -z ${DOCKER_CONTEXT:-} ]]; then
    echo "Set DOCKER_CONTEXT to an isolated named context or pass USER@HOST." >&2
    exit 2
  fi
  unset DOCKER_HOST
  destination_key=context
  destination=$DOCKER_CONTEXT
fi
if [[ ! $destination =~ ^[a-zA-Z0-9_.@:/-]+$ ]]; then
  echo "Use an SSH destination or Docker context without YAML special characters." >&2
  exit 2
fi
command -v python3 >/dev/null
source_deploy() {
  forj deploy --target production --no-interaction "$@"
}
# shared_target commits destination intent before any clone or CI deployment.
shared_target() {
  cat >deploy.yaml <<CONFIG
targets:
  production:
    $destination_key: $destination
CONFIG
}
image=$(docker image inspect --format '{{.Id}}' -- "$1")
owner=go-v1
https=(--domain shop.lab.test)
if [[ $(docker image inspect --format '{{index .Config.Labels "dev.goforj.ingress"}}' "$image") != go-v1 ]]; then
  echo "Use a trusted GoForj Ingress image." >&2
  exit 2
fi
labels=(--label "dev.goforj.proxy=$owner")
existing=$(docker ps -aq --filter 'name=^/forj-(ingress|proxy)$')
if [[ -n "$existing" ]]; then
  echo "Use an isolated Docker daemon without forj-ingress or forj-proxy." >&2
  exit 1
fi

work=$(mktemp -d /tmp/forj-deployment.XXXXXXXX)
suffix=$(echo "${work##*.}" | tr '[:upper:]' '[:lower:]')
# Exercise both DNS limits throughout deploy, recovery and rollback.
name=shop-with-a-long-project-name-for-ingress-routing-$suffix
ledger=ledger$suffix
project=$name-production
bundle=$work/shop/deploy/production
net=$name-edge
edge= issuer= probe= network_id=
completed=false
for fixture in "$project" "$ledger-production"; do
  if [[ -n $(docker ps -aq --filter "label=com.docker.compose.project=$fixture") ]] ||
     [[ -n $(docker network ls -q --filter "label=com.docker.compose.project=$fixture") ]] ||
     [[ -n $(docker volume ls -q --filter "label=com.docker.compose.project=$fixture") ]] ||
     docker volume inspect "forj-deploy-state-$fixture" >/dev/null 2>&1 ||
     docker network inspect "$fixture-ingress" >/dev/null 2>&1; then
    echo "Refusing to reuse existing resources for fixture $fixture" >&2
    rm -rf -- "$work"
    exit 1
  fi
done
# cleanup_project uses exact fixture labels, including host recovery volumes.
cleanup_project() {
  local project=$1 result=0 id state="forj-deploy-state-$1"
  while read -r id; do
    [[ -z $id ]] || docker rm -fv "$id" >/dev/null || result=1
  done < <(docker ps -aq --filter "label=com.docker.compose.project=$project")
  while read -r id; do
    [[ -z $id ]] || docker rm -fv "$id" >/dev/null || result=1
  done < <(docker ps -aq --filter "label=dev.goforj.handoff=$project")
  while read -r id; do
    [[ -z $id ]] || docker network rm "$id" >/dev/null || result=1
  done < <(docker network ls -q --filter "label=com.docker.compose.project=$project")
  if [[ $(docker network inspect --format '{{index .Labels "dev.goforj.proxy"}}' "$project-ingress" 2>/dev/null) == "$project" ]]; then
    docker network rm "$project-ingress" >/dev/null || result=1
  fi
  while read -r id; do
    [[ -z $id ]] || docker volume rm "$id" >/dev/null || result=1
  done < <(docker volume ls -q --filter "label=com.docker.compose.project=$project")
  if docker volume inspect "$state" >/dev/null 2>&1; then
    if [[ $(docker volume inspect --format '{{index .Labels "dev.goforj.deploy.project"}}|{{index .Labels "dev.goforj.deploy.state"}}' "$state") == "$project|1" ]]; then
      docker volume rm "$state" >/dev/null || result=1
    else
      echo "Refusing to remove a state volume with unexpected ownership: $state" >&2
      result=1
    fi
  fi
  while read -r id; do
    [[ -z $id || $id == *'<none>'* ]] || docker image rm --no-prune "$id" >/dev/null || result=1
  done < <(docker image ls --format '{{.Repository}}:{{.Tag}}' --filter "label=com.docker.compose.project=$project" | sort -u)
  while read -r id; do
    [[ -z $id ]] || docker image rm --no-prune "$id" >/dev/null || result=1
  done < <(docker image ls -aq --filter "label=com.docker.compose.project=$project" --filter dangling=true | sort -u)
  return "$result"
}
cleanup_deployment() {
  local result=$? id
  trap - EXIT ERR
  set +e
  # Some shells run the EXIT trap with the last command's status after a parse failure.
  if ! $completed && [[ $result == 0 ]]; then result=1; fi
  [[ -z "$probe" || -z "$issuer" ]] || docker exec "$issuer" touch /tmp/stop >/dev/null
  while read -r id; do
    [[ -z $id ]] || docker rm -fv "$id" >/dev/null || result=1
  done < <(docker ps -aq --filter "label=dev.goforj.test=$work")
  [[ -z "$edge" ]] || docker rm -fv "$edge" >/dev/null || result=1
  [[ -z "$issuer" ]] || docker rm -fv "$issuer" >/dev/null || result=1
  if [[ -n "$probe" ]]; then
    wait "$probe" || result=1
  fi
  if $recovery_source_ready; then
    (unset DOCKER_CONTEXT; export DOCKER_HOST="ssh://$FORJ_RECOVERY_SOURCE_HOST"; cleanup_project "$project") || result=1
  fi
  cleanup_project "$project" || result=1
  cleanup_project "$ledger-production" || result=1
  [[ -z "$network_id" ]] || docker network rm "$network_id" >/dev/null || result=1
  if [[ $result == 0 ]]; then
    rm -rf -- "$work"
  else
    echo "HTTPS acceptance failed. Private transcripts retained at $work" >&2
  fi
  exit "$result"
}
trap cleanup_deployment EXIT
trap 'echo "HTTPS acceptance stopped at line $LINENO" >&2' ERR

unset FORJ_INGRESS_IMAGE
if [[ -n ${FORJ_INTEGRATION_FORJ_PATH:-} ]]; then
  cp "$FORJ_INTEGRATION_FORJ_PATH" "$work/forj"
else
  go build -o "$work/forj" ./cmd/forj
fi
export PATH="$work:$PATH"
export FORJ_CONFIG_DIR=$work/settings-a
cd "$work"
components=cli,web_api,docker
files=(containers docker-compose.yml)
if $sqlite; then
  components=cli,web_api,database_sqlite
  files=(migrations)
fi
forj new --name "$name" --module "example.com/$name" --path source --components "$components" --atlas skip --no-global --no-interaction
if ! $sqlite; then
  # Both Apps import the same example controller. A change must reach both images.
  (cd source && forj make:app admin --components web-api --skip-wire)
fi
# Exercise the exact step emitted for a self-hosted runner. No workflow is pushed to GitHub.
(
  cd source
  shared_target
  mkdir -p .github/workflows
  printf 'name: CI\non: push\njobs:\n  test:\n    runs-on: self-hosted\n    steps:\n      - run: go test ./...\n' >.github/workflows/build.yml
  forj deploy:ci
  awk '/^ +run: \|$/ {step=1; next} /^ +shell: bash$/ {exit} step' .github/workflows/forj-deploy.yml >"$work/deploy-step.sh"
  grep -q 'forj deploy "' "$work/deploy-step.sh"
  bash -n "$work/deploy-step.sh"
)
files+=(.github/workflows)
# A CI checkout has shared destination intent and no private deployment artifacts.
git -C source init -q
git -C source add -- .gitignore .goforj.yml .env.example app cmd go.mod go.sum internal deploy.yaml "${files[@]}"
git -C source -c core.hooksPath=/dev/null -c user.name=Fixture -c user.email=fixture@example.com \
  commit --no-gpg-sign -qm 'test: prepare a disposable deployment'
git clone -q --local source shop
cd shop
revision=$(git rev-parse HEAD)
source_deploy "${https[@]}" --dry-run --json
test ! -e "$bundle"

expect_missing_environment() {
  if source_deploy --revision "$revision" --json >"$work/foreign.json" 2>"$work/foreign.log"; then
    echo "Expected the fresh clone to require the original credentials" >&2
    exit 1
  fi
  test ! -s "$work/foreign.json"
  grep -F "already has data volumes for $project" "$work/foreign.log"
  test ! -e deploy/production/.env
  test ! -e deploy/production.yml
}

# Both ways of starting a rendered bundle must still reject credentials generated offline.
expect_offline_refusal() {
  forj deploy:render --arch "$(docker version --format '{{.Server.Arch}}')"
  cp deploy/production/.env "$work/offline.env"
  # The portable build must leave an ordinary source deployment usable.
  if source_deploy --json >"$work/offline.json" 2>"$work/offline.log"; then
    echo "A render bypassed the existing volume check" >&2
    exit 1
  fi
  test ! -s "$work/offline.json"
  grep -F "already has data volumes for $project" "$work/offline.log" || { cat "$work/offline.log" >&2; exit 1; }
  if (cd deploy/production && forj --confirm "$project" deploy) >"$work/copied.log" 2>&1; then
    echo "A copied bundle replaced existing credentials" >&2
    exit 1
  fi
  grep -F "already has data volumes for $project" "$work/copied.log" || { cat "$work/copied.log" >&2; exit 1; }
  cmp deploy/production/.env "$work/offline.env"
  test ! -e deploy/production.yml
}

# A volume restored by name can contain the only copy of the SQLite database.
if $sqlite; then
  (
    restored=${project}_app-data
    docker volume create --label "dev.goforj.test=$work" "$restored" >/dev/null
    test "$(docker volume inspect --format '{{index .Labels "dev.goforj.test"}}' "$restored")" = "$work"
    trap 'docker volume rm "$restored" >/dev/null' EXIT
    expect_missing_environment
    git clone -q --local "$work/source" "$work/restored"
    (cd "$work/restored" && expect_offline_refusal)
  )
fi

if [[ -n ${FORJ_RECOVERY_SOURCE_HOST:-} ]]; then
  recovery_prepare_source
fi

# Only the disposable issuer and client share this network with ingress.
network_id=$(docker network create --internal "$net")
cat >"$work/Caddyfile" <<'CONFIG'
issuer.lab.test {
  tls internal
  acme_server
}
CONFIG
issuer=$(docker create --network "$net" --network-alias issuer.lab.test \
  caddy@sha256:003a97808e781aa9f7e75cc2f43d34d461099031faf5e20faefb9f61126836f0)
docker cp "$work/Caddyfile" "$issuer:/etc/caddy/Caddyfile"
docker start "$issuer" >/dev/null
ca=/data/caddy/pki/authorities/local/root.crt
mkdir "$work/ingress"
for _ in {1..50}; do
  if docker cp "$issuer:$ca" "$work/ingress/ca.pem" 2>/dev/null; then break; fi
  sleep 0.2
done
test -s "$work/ingress/ca.pem"
edge=$(docker create --name forj-ingress "${labels[@]}" \
  --network "$net" --network-alias shop.lab.test --network-alias ledger.lab.test \
  -e INGRESS_ACME_DIRECTORY=https://issuer.lab.test/acme/local/directory "$image")
docker cp "$work/ingress" "$edge:/etc/"
docker start "$edge" >/dev/null

# reject_migration leaves the host with a real failed migration and no App replacement.
reject_migration() {
  local migration=migrations/migrate_cmd.go
  sed '/streams := migrationPlan(c.Connection)/i\
  if !c.DryRun { return fmt.Errorf("test migration failed") }
' "$migration" >"$work/invalid-migration"
  mv "$work/invalid-migration" "$migration"
  if source_deploy --json >"$work/rejected" 2>"$work/error"; then
    echo "Expected a failed migration" >&2
    exit 1
  fi
  test ! -s "$work/rejected"
  grep -F 'migration migrate_app failed before App replacement' "$work/error"
}

first_deploy=("--revision" "$revision")
if $sqlite && [[ -z ${FORJ_RECOVERY_SOURCE_HOST:-} ]]; then
  # A second checkout must recover the first credentials from the host alone.
  git clone -q --local "$work/source" "$work/broken"
  (cd "$work/broken" && reject_migration)
  rm -rf -- "$work/broken"
  if forj deploy:status --target production --json >"$work/unfinished.json" 2>"$work/unfinished.log"; then
    echo 'Expected the first deployment to be unfinished' >&2
    exit 1
  fi
  grep -Fq '"live_state":"unfinished"' "$work/unfinished.json"
  grep -Fq 'forj deploy:settings --target production' "$work/unfinished.json"
  forj deploy:settings --target production --out "$work/pending" >"$work/pending.log" 2>&1
  grep -Fq 'Saved pending first deployment settings' "$work/pending.log"
  grep -Eq '^APP_KEY=.{16}' "$work/pending/.env"
  cp "$work/pending/.env" "$work/corrected.env"
  printf '\nFORJ_TEST_RECOVERY=corrected\n' >>"$work/corrected.env"
  first_deploy+=(--env-file "$work/corrected.env")
fi
if ! $sqlite; then
  cat >"$work/app-settings.env" <<'ENV'
APP_NAME="Shop"
ADMIN_APP_NAME="Shop Console"
APP_SHUTDOWN_TIMEOUT=90s
ADMIN_APP_SHUTDOWN_TIMEOUT=45s
ENV
  first_deploy+=(--env-file "$work/app-settings.env")
fi
if ! source_deploy "${https[@]}" "${first_deploy[@]}" --json >"$work/first.json" 2>"$work/first.log"; then
  cat "$work/first.log" >&2
  exit 1
fi
cat "$work/first.log" >&2
test ! -e "$bundle"
docker volume inspect "forj-deploy-state-$project" >/dev/null
forj use production </dev/null
if [[ -f $work/corrected.env ]]; then
  forj deploy:settings --target production --out "$work/recovered"
  cmp "$work/corrected.env" "$work/recovered/.env"
  echo 'Verified a fresh checkout recovered pending first-deployment credentials and applied corrected settings.'
fi
if [[ -n ${FORJ_RECOVERY_SOURCE_HOST:-} ]]; then
  recovery_verify_destination
fi
forj about --json >"$work/selected-about.json"
grep -Eq '"environment":[[:space:]]*"production"' "$work/selected-about.json"
grep -Fq "\"revision\":\"$revision\"" "$work/first.json"
grep -Fq '"route_state":"connected"' "$work/first.json"
grep -Fq '"readiness":"ready"' "$work/first.json"
test -z "$(git status --porcelain --untracked-files=all)"
forj use production about --json >"$work/about"
grep -Eq '"environment":[[:space:]]*"production"' "$work/about"
if [[ -n "$target" ]]; then
  grep -Fq "\"host\":\"$target\"" "$work/first.json"
fi
# A selected destination must survive conflicting workstation Docker overrides.
DOCKER_HOST="unix://$work/missing.sock" DOCKER_CONTEXT="$project-missing" \
  forj about --json >"$work/saved-destination.json"
grep -Eq '"environment":[[:space:]]*"production"' "$work/saved-destination.json"
echo "Verified the selected destination with conflicting Docker overrides."
url=https://shop.lab.test/api/v1/hello
read_app() {
  docker exec "$issuer" curl --max-time 5 -fsS --cacert "$ca" "$url"
}
service_id() {
  docker ps -q --filter "label=com.docker.compose.project=${1:-$project}" --filter "label=com.docker.compose.service=${2:-app}" \
    --filter 'label=com.docker.compose.oneoff=False' --filter health=healthy
}
read_admin() {
  docker exec "$(service_id "$project" admin)" wget -T 5 -qO- http://127.0.0.1:3001/api/v1/hello
}
test "$(read_app)" = 'Hello, World!'
forj deploy:status --json >"$work/serving.json"
grep -Fq '"ingress":"managed"' "$work/serving.json"
grep -Fq '"certificate":{' "$work/serving.json"
grep -Fq '"live_state":"current"' "$work/serving.json"
grep -Fq '"route_state":"connected"' "$work/serving.json"
web=$(python3 -c 'import json, sys; print(json.load(sys.stdin)["upstream"].split(":")[0])' <"$work/serving.json")
[[ ${#project} -gt 59 && ${#web} -le 63 && -n $web ]]

first=$(service_id)
test -n "$first"
docker exec "$first" sh -c 'test "$APP_URL" = https://shop.lab.test'
echo "Verified the generated App uses its managed HTTPS origin."
# Distinguish a missing container from image or configuration churn on a repeat deploy.
service_fingerprint() {
  docker inspect --format '{{.Id}} {{.Image}} {{index .Config.Labels "com.docker.compose.config-hash"}} {{index .Config.Labels "dev.goforj.build"}}' "$1"
  docker image inspect --format '{{.Created}} {{json .RootFS.Layers}} {{index .Config.Labels "com.docker.compose.service"}}' "$(docker inspect --format '{{.Image}}' "$1")"
}
service_fingerprint "$first" >"$work/first-container"
# runtime_image compares the platform manifest. BuildKit can attach fresh
# provenance to an identical build, changing the parent image index digest.
runtime_image() {
  docker inspect --format '{{with .ImageManifestDescriptor}}{{.Digest}}{{else}}{{.Image}}{{end}}' "$1" 2>/dev/null ||
    docker inspect --format '{{.Image}}' "$1"
}
expect_migration() {
  local current app image
  current=$(docker ps -aq --filter "label=com.docker.compose.project=$project" --filter label=com.docker.compose.service=migrate_app)
  test -n "$current"
  test "$current" != "${migration_id:-}"
  app=$(service_id)
  image=$(runtime_image "$app")
  if [[ $(docker inspect --format '{{.State.Status}} {{.State.ExitCode}}' "$current") != "exited 0" ||
        ! $image =~ ^sha256:[0-9a-f]{64}$ || $(runtime_image "$current") != "$image" ]]; then
    docker inspect --format 'Service {{.Name}} state={{.State.Status}} exit={{.State.ExitCode}} image={{.Image}}' "$current" "$app" >&2
    return 1
  fi
  migration_id=$current
}
if $sqlite; then
  expect_migration
  migrated_at=$(docker inspect --format '{{.State.StartedAt}}' "$migration_id")
  forj use production --no-interaction start app
  forj use production --no-interaction restart
  test "$(docker inspect --format '{{.State.StartedAt}}' "$migration_id")" = "$migrated_at"
  echo "Verified that start and restart left the completed migration alone."
fi
expect_original_app() {
  local current
  current=$(service_id)
  if [[ "$current" != "$first" ]]; then
    echo "Expected healthy App $first after an unchanged deploy, found ${current:-none}" >&2
    if [[ -n "$current" ]]; then
      service_fingerprint "$current" >"$work/repeat-container"
      diff -u "$work/first-container" "$work/repeat-container" >&2 || :
    fi
    return 1
  fi
  test "$(read_app)" = 'Hello, World!'
  if $sqlite; then expect_migration; fi
}
if ! $sqlite; then
  test "$(read_admin)" = 'Hello, World!'
  forj use production admin about --json >"$work/admin.json"
  grep -Eq '"app":[[:space:]]*"Shop"' "$work/selected-about.json"
  grep -Eq '"app":[[:space:]]*"Shop Console"' "$work/admin.json"
  test "$(docker inspect --format '{{.Config.StopTimeout}}' "$first")" = 185
  test "$(docker inspect --format '{{.Config.StopTimeout}}' "$(service_id "$project" admin)")" = 95
  echo "Verified base and named App display names and shutdown budgets."
else
  test "$(docker inspect --format '{{.Config.StopTimeout}}' "$first")" = 65
fi
# host_snapshot keeps private settings out of terminal output and compares active releases.
# The state file starts with a length and checksum header, followed by the JSON record.
host_snapshot() {
  local prefix=$1 state="forj-deploy-state-$project" helper
  test "$(docker volume inspect --format '{{index .Labels "dev.goforj.deploy.project"}}|{{index .Labels "dev.goforj.deploy.state"}}' "$state")" = "$project|1"
  helper=$(docker create --network none --log-driver none --read-only --cap-drop ALL \
    --security-opt no-new-privileges --label "dev.goforj.test=$work" \
    --mount "type=volume,src=$state,dst=/state,readonly" \
    alpine@sha256:469c9ea410b9215eaee7976ba6c0639039b444be8e5d638f7abbada189971eb2 \
    sh -ec 'tail -n +2 /state/state.json')
  docker start --attach "$helper" >"$prefix.json"
  docker rm "$helper" >/dev/null
  python3 - "$prefix" <<'PYTHON'
import base64
import json
import pathlib
import sys
prefix = pathlib.Path(sys.argv[1])
state = json.loads(prefix.with_suffix('.json').read_bytes())
prefix.with_suffix('.env').write_bytes(base64.b64decode(state['Environment']))
prefix.with_suffix('.yaml').write_text(state['History']['Active']['Manifest'])
PYTHON
}
host_snapshot "$work/first-state"
# A fresh runner reads credentials and routing from the host without copying private files.
git clone -q --local "$work/source" "$work/runner"
runner_deploy() {
  CI=true FORJ_CONFIG_DIR="$work/settings-ci" FORJ_HOST= FORJ_REVISION=$(git rev-parse HEAD) \
    FORJ_DOMAIN= FORJ_INGRESS= FORJ_PUBLISH= bash "$work/deploy-step.sh"
}
(
  cd "$work/runner"
  runner_deploy >"$work/runner-repeat.json" 2>"$work/runner-repeat.log"
  test ! -e deploy
  test ! -e .env
)
expect_original_app
echo "Verified that a fresh CI checkout reused the host settings and HTTPS route."
TIMEFORMAT='Repeat deployment took %3R seconds.'
if ! { time source_deploy --revision "$revision" --json >"$work/repeated.json"; } 2>"$work/repeated.log"; then
  cat "$work/repeated.log" >&2
  exit 1
fi
cat "$work/repeated.log" >&2
if grep -Fq 'Created .env with fresh local secrets' "$work/first.log" "$work/repeated.log"; then
  echo "Revision builds must not announce temporary development credentials" >&2
  exit 1
fi
test ! -e .env
host_snapshot "$work/repeated-state"
cmp "$work/repeated-state.env" "$work/first-state.env"
grep -Fq "\"revision\":\"$revision\"" "$work/repeated.json"
expect_original_app
echo "Verified a repeat deployment kept the healthy App container."

docker network disconnect "$project-ingress" "$edge"
forj deploy:status --json >"$work/disconnected.json"
grep -Fq '"route_state":"disconnected"' "$work/disconnected.json"
grep -Fq '"certificate":{' "$work/disconnected.json"
forj deploy:status | grep -F 'Repair   forj deploy'
echo "Verified a valid certificate did not hide a disconnected proxy."
docker stop -t 35 "$edge" >/dev/null
forj deploy:status >"$work/stopped.status"
grep -Fq 'Repair   forj deploy' "$work/stopped.status"
source_deploy --revision "$revision" --json >"$work/reconnected.json"
expect_original_app
echo "Verified that a repeat deploy restarted ingress and reconnected the Project network."

# A bundle rendered for a different proxy must not detach the live App from ingress.
forj deploy:render --ingress external
cp "$bundle/compose.yaml" "$work/portable.yaml"
host_snapshot "$work/before-refusal"
if $sqlite; then migrated_at=$(docker inspect --format '{{.State.StartedAt}}' "$migration_id"); fi
if forj use production deploy </dev/null >"$work/unapproved-deploy.log" 2>&1; then
  echo "A one-off source deployment bypassed confirmation" >&2
  exit 1
fi
grep -Fq "Confirmation required for $project" "$work/unapproved-deploy.log"
# A portable settings example is reviewable source. A pinned release must
# reject it until the checkout is clean, even with explicit approval.
one_off_deploy() {
  forj use production --no-interaction deploy --revision "$revision" --json
}
if one_off_deploy >"$work/dirty.json" 2>"$work/dirty.log"; then
  echo "A pinned deployment accepted untracked settings" >&2
  exit 1
fi
grep -Fq 'deployment source has local changes' "$work/dirty.log"
mv "$bundle/.env.example" "$work/portable.env.example"
host_snapshot "$work/after-refusal"
cmp "$work/before-refusal.json" "$work/after-refusal.json"
test "$(service_id)" = "$first"
if $sqlite; then
  test "$(docker inspect --format '{{.State.StartedAt}}' "$migration_id")" = "$migrated_at"
fi
one_off_deploy >"$work/one-off.json"
mv "$work/portable.env.example" "$bundle/.env.example"
grep -Fq "\"revision\":\"$revision\"" "$work/one-off.json"
expect_original_app
cmp "$bundle/compose.yaml" "$work/portable.yaml"
forj use production --no-interaction up
test "$(service_id)" = "$first"
test "$(read_app)" = 'Hello, World!'
forj use production --no-interaction down
forj use production --no-interaction up
test "$(read_app)" = 'Hello, World!'
cmp "$bundle/compose.yaml" "$work/portable.yaml"
echo "Verified HTTPS after rendering a portable bundle and recreating the deployed stack."

# A second Project should reuse the host's proxy with just --domain and keep serving its own body.
controller=internal/hello/controller.go
ledger_url=https://ledger.lab.test/api/v1/hello
(
  cd "$work"
  forj new --name "$ledger" --module "example.com/$ledger" --path ledger --components cli,web_api,docker --atlas skip --no-global --no-interaction
  cd ledger
  shared_target
  sed 's/Hello, World!/Ledger/' "$controller" >"$work/ledger-update"
  mv "$work/ledger-update" "$controller"
  source_deploy --domain ledger.lab.test --json >"$work/ledger.json"
)
ledger_instance() {
  docker inspect --format '{{.Id}} {{.State.StartedAt}} {{.RestartCount}}' "$(service_id "$ledger-production")"
}
ledger_before=$(ledger_instance)
test "$(docker exec "$issuer" curl --max-time 5 -fsS --cacert "$ca" "$ledger_url")" = Ledger

docker exec "$issuer" sh -ec '
  while [ ! -f /tmp/stop ]; do
    shop=$(curl --http1.1 --max-time 5 -fsS --cacert "$1" -w " %{http_code}" "$2")
    case "$shop" in "Hello, World! 200"|"Second release 200") ;; *) exit 2 ;; esac
    ledger=$(curl --max-time 5 -fsS --cacert "$1" -w " %{http_code}" "$3")
    test "$ledger" = "Ledger 200"
    echo "${shop% 200}"
    sleep 0.05
  done
' probe "$ca" "$url" "$ledger_url" >"$work/requests" &
probe=$!

# A quiet sampling interval could hide an ordinary stop-and-start replacement.
verify_handoff() {
  if ! forj "$@" --target production --no-interaction 2>"$work/progress"; then
    cat "$work/progress" >&2
    return 1
  fi
  cat "$work/progress" >&2
  if ! grep -Fq 'Checking replacement for shop.lab.test' "$work/progress"; then
    echo "Expected a live HTTPS handoff during $1" >&2
    return 1
  fi
  test -z "$(docker ps -aq --filter "label=dev.goforj.handoff=$project")"
}

sed 's/Hello, World!/Second release/' "$controller" >"$work/update"
mv "$work/update" "$controller"
if $sqlite; then
  # A workstation variable must not redirect either half of a production migration.
  export FORJ_TEST_DB_FILE=/workstation/other.db
  cp "$work/first-state.env" "$work/migration.env"
  printf '\nFORJ_TEST_DB_FILE=/data/_data/sqlite/app.db\nDB_DSN=${FORJ_TEST_DB_FILE}\n' >>"$work/migration.env"
fi
if $sqlite; then
  verify_handoff deploy --env-file "$work/migration.env" --json
else
  verify_handoff deploy --json
fi
test "$(read_app)" = 'Second release'
if $sqlite; then
  expect_migration
  for container in "$(service_id)" "$migration_id"; do
    docker inspect -f '{{range .Config.Env}}{{println .}}{{end}}' "$container" | grep -Fxq 'DB_DSN=/data/_data/sqlite/app.db'
  done
  echo "Verified the App and its migration used the same image and production database path."
  replacement=$(service_id)
  source_deploy --json >"$work/unchanged-handoff.json"
  test "$(service_id)" = "$replacement"
  expect_migration
  echo "Verified that a repeat after handoff reran migrations without replacing the App."
else
  test "$(read_admin)" = 'Second release'
fi
serving=$(service_id)
test -n "$serving"
host_snapshot "$work/serving-state"
app_tag=$(docker inspect -f '{{.Config.Image}}' "$serving")
[[ $app_tag == forj.local/release:* ]]
app_image=$(docker image inspect -f '{{.Id}}' "$app_tag")
if $sqlite; then
  # Reject a migration before a candidate can take traffic or replace the active image.
  reject_migration
  if forj deploy:settings --target production --out "$work/ambiguous" >"$work/ambiguous.log" 2>&1; then
    echo 'Expected settings export to refuse an active release with a pending update' >&2
    exit 1
  fi
  grep -Fq 'finish recovery before saving settings' "$work/ambiguous.log"
  test ! -e "$work/ambiguous"
  forj deploy:status --target production --json >"$work/failed-update.json"
  grep -Fq '"live_state":"current"' "$work/failed-update.json"
  grep -Fq '"operation":"deploy"' "$work/failed-update.json"
  grep -Fq '"rollback_available":false' "$work/failed-update.json"
  grep -Fq 'forj deploy --target production' "$work/failed-update.json"
  host_snapshot "$work/checked-state"
  cmp "$work/checked-state.yaml" "$work/serving-state.yaml"
  test "$(docker image inspect --format '{{.Id}}' "$app_tag")" = "$app_image"
  forj use production --no-interaction up
  test "$(service_id)" = "$serving"
  test "$(read_app)" = 'Second release'
  git show "$revision:migrations/migrate_cmd.go" >migrations/migrate_cmd.go
elif [[ "$owner" == go-v1 ]]; then
  # Reject the build after Docker writes its images, then reject promotion after the admin tag moves.
  mkdir "$work/reject"
  cat >"$work/reject/docker" <<'SH'
#!/bin/sh
set -eu
. "${0%/*}/fixture"
case "$*" in
  *"compose -p $PROJECT -f compose.yaml -f - build "*)
    if [ -n "${FAIL_AFTER_BUILD:-}" ]; then
      "$REAL_DOCKER" "$@"
      : >"$FAIL_AFTER_BUILD"
      echo 'fixture: rejected completed build' >&2
      exit 1
    fi;;
  *"image tag forj.local/handoff:"*" forj.local/release:"*)
    # The sibling is promoted first. Reject the HTTP App only after verifying
    # that the new sibling tag really points at a different build.
    if [ -s "$REJECTED" ]; then
      echo 'fixture: rejected HTTP promotion' >&2
      exit 1
    fi
    "$REAL_DOCKER" "$@"
    for destination do :; done
    case "$1" in
      --host|--context) set -- "$1" "$2";;
      *) set --;;
    esac
    test "$("$REAL_DOCKER" "$@" image inspect -f '{{index .Config.Labels "com.docker.compose.service"}}' "$destination")" = admin
    "$REAL_DOCKER" "$@" image inspect -f '{{.Id}}' "$destination" >"$REJECTED"
    exit 0;;
esac
exec "$REAL_DOCKER" "$@"
SH
  chmod 700 "$work/reject/docker"
  admin_tag=$(docker inspect -f '{{.Config.Image}}' "$(service_id "$project" admin)")
  [[ $admin_tag == forj.local/release:* ]]
  admin_image=$(docker image inspect -f '{{.Id}}' "$admin_tag")
  cp "$controller" "$work/second.go"
  sed 's/Hello from hello controller/Rejected sibling build/' "$work/second.go" >"$controller"
  real_docker=$(command -v docker)
  printf 'PROJECT=%q\nREAL_DOCKER=%q\nFAIL_AFTER_BUILD=%q\n' "$project" "$real_docker" "$work/built" >"$work/reject/fixture"
  if PATH="$work/reject:$PATH" \
      source_deploy --json >"$work/rejected" 2>"$work/error"; then
    echo "Expected the completed build to be rejected" >&2
    exit 1
  fi
  test -f "$work/built"
  test ! -s "$work/rejected"
  grep -F 'build replacement services' "$work/error"
  if grep -Fq 'Restoring the last healthy release' "$work/error"; then exit 1; fi
  test "$(docker image inspect -f '{{.Id}}' "$admin_tag")" = "$admin_image"
  test "$(docker image inspect -f '{{.Id}}' "$app_tag")" = "$app_image"
  test "$(service_id)" = "$serving"
  host_snapshot "$work/checked-state"
  cmp "$work/checked-state.yaml" "$work/serving-state.yaml"
  echo "Verified a rejected build left both service tags and the running App untouched."
  printf 'PROJECT=%q\nREAL_DOCKER=%q\nREJECTED=%q\n' "$project" "$real_docker" "$work/rejected-image" >"$work/reject/fixture"
  if PATH="$work/reject:$PATH" \
      source_deploy --json >"$work/rejected" 2>"$work/error"; then
    echo "Expected image promotion to fail" >&2
    exit 1
  fi
  test ! -s "$work/rejected"
  grep -F 'fixture: rejected HTTP promotion' "$work/error"
  grep -F 'Restored the last healthy release' "$work/error"
  test "$(cat "$work/rejected-image")" != "$admin_image"
  host_snapshot "$work/checked-state"
  cmp "$work/checked-state.yaml" "$work/serving-state.yaml"
  mv "$work/second.go" "$controller"
  docker rm -f "$(service_id "$project" admin)" >/dev/null
  forj use production --no-interaction up admin
  test "$(read_admin)" = 'Second release'
  test "$(docker inspect -f '{{.Image}}' "$(service_id "$project" admin)")" = "$admin_image"
  test "$(read_app)" = 'Second release'
  echo "Verified a recreated App used the previous image after promotion failed."
fi
launcher=internal/cmd/run_cmd.go
sed 's/if len(c.runtimes) == 0 {/if len(c.runtimes) > 0 {/' "$launcher" >"$work/unhealthy"
mv "$work/unhealthy" "$launcher"
if source_deploy --json >"$work/rejected" 2>"$work/error"; then
  echo "Expected startup failure" >&2
  exit 1
fi
test ! -s "$work/rejected"
grep -F 'HTTPS still points to the previous service' "$work/error"
host_snapshot "$work/checked-state"
cmp "$work/checked-state.yaml" "$work/serving-state.yaml"
forj use production --no-interaction up
test "$(service_id)" = "$serving"
test "$(read_app)" = 'Second release'

git clone -q --local "$work/source" "$work/recovery"
(cd "$work/recovery" && FORJ_CONFIG_DIR="$work/settings-recovery" forj use production </dev/null)
rollback_release() {
  (
    cd "$work/recovery"
    export FORJ_CONFIG_DIR=$work/settings-recovery
    forj deploy:rollback --target production --no-interaction "$@"
  )
}
if $sqlite; then
  if rollback_release >"$work/rollback.out" 2>"$work/rollback.err"; then
    echo "Expected automatic rollback to stay disabled after migrations" >&2
    exit 1
  fi
  grep -F 'Migrations disable automatic rollback and forj deploy:rollback, even for code-only updates.' "$work/rollback.err"
  git show "$revision:$launcher" >"$launcher"
  git show "$revision:$controller" >"$controller"
  verify_handoff deploy --json
  forj use production --no-interaction migrate --dry-run
elif [[ "$owner" == go-v1 ]]; then
  # Simulate losing the drain acknowledgment after each switch. All other Docker
  # commands, including traffic switches, use the real daemon from an independent clone.
  mkdir "$work/drain"
  cat >"$work/drain/docker" <<'SH'
#!/bin/sh
set -eu
. "${0%/*}/fixture"
case "$*" in
  *"exec forj-ingress ingress drain --domain shop.lab.test")
    n=0
    if [ -f "$COUNTER" ]; then read -r n <"$COUNTER"; fi
    echo "$((n+1))" >"$COUNTER"
    if [ "$((n+1))" = "$FAIL_DRAIN" ]; then echo "fixture: interrupted drain" >&2; exit 1; fi
    ;;
esac
exec "$REAL_DOCKER" "$@"
SH
  chmod 700 "$work/drain/docker"
  real_docker=$(command -v docker)
  for phase in 1 2; do
    printf 'REAL_DOCKER=%q\nFAIL_DRAIN=%q\nCOUNTER=%q\n' "$real_docker" "$phase" "$work/count-$phase" >"$work/drain/fixture"
    if PATH="$work/drain:$PATH" \
      rollback_release >"$work/retry.log" 2>&1; then
      echo "Expected interruption after rollback switch $phase" >&2
      exit 1
    fi
    grep -F 'fixture: interrupted drain' "$work/retry.log" || { cat "$work/retry.log" >&2; exit 1; }
    test "$(read_app)" = 'Hello, World!'
    forj deploy:status --json >"$work/retry.json"
    grep -Fq '"rollback_available":true' "$work/retry.json"
    if [[ $phase == 1 ]]; then
      grep -Fq '"route_state":"handoff"' "$work/retry.json"
      if forj deploy:unroute --target production --no-interaction >"$work/unfinished.log" 2>&1; then
        echo "Removed the route while a temporary App was serving" >&2
        exit 1
      fi
      grep -Fq 'finish any interrupted deployment' "$work/unfinished.log"
      test "$(read_app)" = 'Hello, World!'
    else
      grep -Fq '"route_state":"connected"' "$work/retry.json"
    fi
  done
  promoted=$(service_id)
  # The client can also disappear between stopping the temporary App and saving history.
  candidate=$(docker ps -q --no-trunc --filter "label=dev.goforj.handoff=$project")
  test -n "$candidate"
  docker stop "$candidate" >/dev/null
  # The release labels still match after an interruption, even if a sibling has stopped.
  admin=$(service_id "$project" admin)
  docker stop "$admin" >/dev/null
  rollback_release
  test "$(service_id)" = "$promoted"
  test "$(service_id "$project" admin)" = "$admin"
  test -z "$(docker ps -aq --filter "label=dev.goforj.handoff=$project")"
  echo "Verified rollback retry restored a stopped sibling without recreating the healthy App."
else
  verify_handoff deploy:rollback
fi
test "$(read_app)" = 'Hello, World!'
if ! $sqlite; then
  test "$(read_admin)" = 'Hello, World!'
fi
docker exec "$issuer" touch /tmp/stop
wait "$probe"
probe=
grep -qx 'Second release' "$work/requests"
grep -qx 'Hello, World!' "$work/requests"
echo "Verified $(wc -l <"$work/requests" | tr -d ' ') HTTPS responses per Project during deployment and recovery."

if ! $sqlite; then
  (
    cd "$work/runner"
    sed 's/Hello, World!/Runner release/' "$controller" >"$work/runner-edit"
    mv "$work/runner-edit" "$controller"
    git -c core.hooksPath=/dev/null -c user.name=Fixture -c user.email=fixture@example.com \
      commit --no-gpg-sign -qm 'test: deploy a different release from CI' -- "$controller"
    runner_deploy >"$work/runner.json"
    if [[ -n "$target" ]]; then test ! -e deploy/production/.env; fi
  )
  test "$(read_app)" = 'Runner release'
  running=$(service_id)
  forj deploy:status --json >"$work/host-current.json"
  grep -Fq '"live_state":"current"' "$work/host-current.json"
  grep -Fq '"rollback_available":true' "$work/host-current.json"
  forj about --json >"$work/runner-about.json"
  grep -Eq '"environment":[[:space:]]*"production"' "$work/runner-about.json"
  # Implicit mutations still require confirmation even with a persistent selection.
  for action in down restart; do
    if forj "$action" </dev/null >"$work/unapproved-$action.log" 2>&1; then
      echo "A redirected runtime mutation bypassed confirmation" >&2
      exit 1
    fi
    grep -Fq 'Confirmation required' "$work/unapproved-$action.log"
  done
  forj use production --no-interaction up
  test "$(service_id)" = "$running"
  test "$(read_app)" = 'Runner release'
  if (cd "$bundle" && forj --confirm "$project" up --build) >"$work/stale-bundle.log" 2>&1; then
    echo "An old portable bundle replaced the CI release" >&2
    exit 1
  fi
  grep -Fq 'has managed deployment state' "$work/stale-bundle.log"
  test "$(service_id)" = "$running"
  test "$(read_app)" = 'Runner release'
  echo "Verified host runtime commands, confirmation and portable bundle protection after CI deployment."
fi

# Keep the additional TCP endpoint on a private bridge shared only with the test client.
git show "$revision:$launcher" >"$launcher"
git show "$revision:$controller" >"$controller"
if [[ "$owner" == go-v1 ]]; then
  mkdir -p "$bundle"
  cat >"$bundle/compose.override.yaml" <<'YAML'
services:
  forj-ports:
    ports: !reset []
YAML
  source_deploy --publish 9000:3000/tcp --json >"$work/dual.json"
  test "$(read_app)" = 'Hello, World!'
  if ! $sqlite; then
    # The override forces a replacement without a temporary HTTP App. A one-shot
    # listener lets the real registry probe a stale port before it disappears.
    sed 's/Hello, World!/Port check/' "$controller" >"$work/port-edit"
    mv "$work/port-edit" "$controller"
    source_deploy --publish 9000:3000/tcp --json >"$work/dual-next.json"
    test "$(read_app)" = 'Port check'
    docker exec -d "$(service_id)" busybox nc -l -p 3100 -w 15
    docker exec "$edge" ingress register --project "$project" --domain shop.lab.test \
      --upstream "$web:3100" >"$work/stale-route.json"
    forj deploy:status --json >"$work/stale-port.json"
    grep -Fq '"route_state":"wrong-port"' "$work/stale-port.json"
    rollback_release
    test "$(read_app)" = 'Hello, World!'
    forj deploy:status --json >"$work/repaired-port.json"
    grep -Fq '"route_state":"connected"' "$work/repaired-port.json"
    grep -Fq "\"upstream\":\"$web:3000\"" "$work/repaired-port.json"
    git show "$revision:$controller" >"$controller"
    echo "Verified rollback repaired a stale HTTPS port with a private Compose override."
  fi
  docker network connect "${project}_ports" "$issuer"
  test "$(docker exec "$issuer" curl --max-time 5 -fsS http://forj-ports:9000/api/v1/hello)" = 'Hello, World!'
  if ! $sqlite; then
    printf 'REAL_DOCKER=%q\nFAIL_DRAIN=1\nCOUNTER=%q\n' "$real_docker" "$work/unroute-count" >"$work/drain/fixture"
    if PATH="$work/drain:$PATH" \
      forj deploy:unroute --target production --no-interaction >"$work/unroute-interrupted.log" 2>&1; then
      echo "Expected interruption while draining the withdrawn HTTPS route" >&2
      exit 1
    fi
    grep -Fiq 'retry forj deploy:unroute' "$work/unroute-interrupted.log"
    docker inspect -f '{{range $key, $_ := .NetworkSettings.Networks}}{{println $key}}{{end}}' "$edge" | grep -Fx "$project-ingress"
    forj deploy:status >"$work/unroute-status.log"
    grep -Fq 'forj deploy:unroute' "$work/unroute-status.log"
    forj deploy:status --json >"$work/unroute-next.json"
    if grep -Eq '"domain":' "$work/unroute-next.json"; then
      echo "An interrupted drain would republish the withdrawn domain." >&2
      exit 1
    fi
    if source_deploy --json >"$work/draining.json" 2>"$work/draining.log"; then
      echo "Unexpectedly replaced a release while HTTPS was draining." >&2
      exit 1
    fi
    grep -Fq 'Retry forj deploy:unroute' "$work/draining.log" || { cat "$work/draining.log" >&2; exit 1; }
    # Reopening the domain cannot bypass a drain left unfinished by unroute.
    printf 'REAL_DOCKER=%q\nFAIL_DRAIN=1\nCOUNTER=%q\n' "$real_docker" "$work/restore-count" >"$work/drain/fixture"
    if PATH="$work/drain:$PATH" source_deploy "${https[@]}" --json >"$work/reopen.json" 2>"$work/reopen.log"; then
      echo "Unexpectedly restored HTTPS while the previous requests were draining." >&2
      exit 1
    fi
    grep -Fq 'fixture: interrupted drain' "$work/reopen.log" || { cat "$work/reopen.log" >&2; exit 1; }
    grep -Fq 'Retry forj deploy:unroute --target production' "$work/reopen.log"
  fi
elif ! $sqlite; then
  # Take ownership back from the simulated CI runner before removing its route.
  source_deploy --json >"$work/reclaimed.json"
fi
forj deploy:unroute --target production --no-interaction
test "$(docker exec "$issuer" curl --max-time 5 -fsS --cacert "$ca" "$ledger_url")" = Ledger
test "$(ledger_instance)" = "$ledger_before"
(cd "$work/ledger" && forj deploy:unroute --target production --no-interaction)
echo "Verified that withdrawing Shop kept Ledger serving from the same running container."
test "$(docker exec "$edge" ingress list)" = '[]'
test -n "$(service_id)"
forj deploy:status --json >"$work/unrouted.json"
if grep -Eq '"domain":' "$work/unrouted.json"; then
  echo "The next deploy would reuse a withdrawn HTTPS route." >&2
  exit 1
fi
if [[ "$owner" == go-v1 ]]; then
  grep -Fq '"tcp:9000":"app:3000"' "$work/unrouted.json"
  forj use production --no-interaction up
  test "$(docker exec "$issuer" curl --max-time 5 -fsS http://forj-ports:9000/api/v1/hello)" = 'Hello, World!'
  docker network disconnect "${project}_ports" "$issuer"
  : >"$bundle/compose.override.yaml"
  # A clone can still declare both routes after another operator withdraws them.
  printf '    domain: shop.lab.test\n    publish: ["9000:3000/tcp"]\n' >>deploy.yaml
  cp deploy.yaml "$work/source/deploy.yaml"
  git -C "$work/source" -c core.hooksPath=/dev/null -c user.name=Fixture -c user.email=fixture@example.com \
    commit --no-gpg-sign -qm 'test: retain original public routing defaults' -- deploy.yaml
  source_deploy --publish none --json >"$work/private.json"
  test "$(docker exec "$edge" ingress list)" = '[]'
  echo "Verified independent HTTPS and TCP withdrawal."
fi

# Production remains recoverable after removing the deploying users and their selections.
forj use production --no-interaction down
if forj about --json >"$work/down.json" 2>"$work/down.log"; then exit 1; fi
test ! -s "$work/down.json"
grep -F 'Start the service with forj up app' "$work/down.log"
forj deploy:status >"$work/stopped"
grep -F 'forj use production up' "$work/stopped"
if grep -Fq 'deploy:status --target production --logs' "$work/stopped"; then exit 1; fi
host_snapshot "$work/before-recovery"
cd "$work"
rm -rf -- shop runner recovery settings-a settings-ci settings-recovery
export FORJ_CONFIG_DIR=$work/settings-b
git clone -q --local "$work/source" "$work/fresh"
cd "$work/fresh"
test ! -e deploy
test ! -e .env
forj use production </dev/null
forj ps >"$work/recovery-ps.log"
forj use production --no-interaction up
test -n "$(service_id)"
forj about --json >"$work/recovery-about.json"
grep -Eq '"environment":[[:space:]]*"production"' "$work/recovery-about.json"
forj deploy:status --json >"$work/restored-status.json"
grep -Fq '"live_state":"current"' "$work/restored-status.json"
grep -Fq '"health":"healthy"' "$work/restored-status.json"
host_snapshot "$work/after-recovery"
cmp "$work/before-recovery.env" "$work/after-recovery.env"
cmp "$work/before-recovery.yaml" "$work/after-recovery.yaml"
source_deploy --json >"$work/fresh-deploy.json"
if [[ "$owner" == go-v1 ]]; then
  test "$(docker exec "$edge" ingress list)" = '[]'
  test -z "$(docker ps -aq --filter "label=dev.goforj.ports=$project")"
  if grep -Eq '"domain":|"tcp:9000"' "$work/fresh-deploy.json"; then
    echo "A fresh checkout restored withdrawn HTTPS or TCP defaults" >&2
    exit 1
  fi
  echo "Verified that withdrawn routes stayed closed after two deployments from separate checkouts."
fi
test ! -e deploy
test ! -e .env
host_snapshot "$work/fresh-state"
cmp "$work/before-recovery.env" "$work/fresh-state.env"
forj deploy:status >"$work/restarted"
grep -F 'forj deploy:status --target production --logs' "$work/restarted"
if grep -Fq 'forj use production up' "$work/restarted"; then exit 1; fi
echo "Verified production settings and service recovery from a fresh operator checkout."
completed=true

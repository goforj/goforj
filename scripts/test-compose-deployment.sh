#!/usr/bin/env bash
# Exercise the source CLI and real Compose against an isolated ACME issuer.
set -euo pipefail
umask 077
variant=native
sqlite=false
while [[ ${1:-} == --pooled || ${1:-} == --sqlite ]]; do
  if [[ $1 == --sqlite ]]; then sqlite=true; else variant=pooled; fi
  shift
done
if [[ $# != 1 && ( $# != 2 || -z ${2:-} ) ]]; then
  echo "Usage: $0 [--pooled] [--sqlite] TRUSTED_INGRESS_IMAGE [USER@HOST]" >&2
  exit 2
fi
cd "$(dirname "$0")/.."
target=${2:-}
if [[ -n "$target" ]]; then
  # The issuer, proxy, probes and cleanup must all run on the daemon selected by --host.
  unset DOCKER_CONTEXT
  export DOCKER_HOST="ssh://$target"
fi
first_deploy() {
  if [[ -n "$target" ]]; then
    forj deploy --host "$target" "$@"
  else
    forj deploy "$@"
  fi
}
image=$(docker image inspect --format '{{.Id}}' -- "$1")
owner=nginx-v1
https=(--domain shop.lab.test)
if [[ $(docker image inspect --format '{{index .Config.Labels "dev.goforj.ingress"}}' "$image") == go-v1 ]]; then
  owner=go-v1
  https+=(--ingress "$variant")
elif [[ "$variant" == pooled ]]; then
  echo "--pooled requires a GoForj Ingress image built with --target pooled." >&2
  exit 2
fi
labels=(--label "dev.goforj.proxy=$owner")
if [[ "$variant" == pooled ]]; then labels+=(--label dev.goforj.ingress.variant=pooled); fi
existing=$(docker ps -aq --filter 'name=^/forj-(ingress|proxy)$')
if [[ -n "$existing" ]]; then
  echo "Use an isolated Docker daemon without forj-ingress or forj-proxy." >&2
  exit 1
fi

work=$(mktemp -d /tmp/forj-deployment.XXXXXXXX)
name=shop$(echo "${work##*.}" | tr '[:upper:]' '[:lower:]')
ledger=ledger${name#shop}
project=$name-production
bundle=$work/shop/deploy/production
net=$name-edge
edge= issuer= probe= network_id=
cleanup_project() {
  local project=$1 bundle=$2 result=0
  if [[ -f "$bundle/compose.yaml" ]]; then
    docker compose -p "$project" -f "$bundle/compose.yaml" down --volumes --remove-orphans || result=1
    # The App and its migration may now be two tags on one image.
    local label="label=com.docker.compose.project=$project"
    docker image ls --format '{{.Repository}}:{{.Tag}}' --filter "$label" --filter "reference=$project-*:latest" |
      while read -r tag; do docker image rm --no-prune "$tag" >/dev/null || exit 1; done || result=1
    docker image ls -aq --filter "$label" --filter dangling=true | sort -u |
      while read -r id; do docker image rm --no-prune "$id" >/dev/null || exit 1; done || result=1
  fi
  if [[ $(docker network inspect --format '{{index .Labels "dev.goforj.proxy"}}' "$project-ingress" 2>/dev/null) == "$project" ]]; then
    docker network rm "$project-ingress" >/dev/null || result=1
  fi
  return "$result"
}
cleanup_deployment() {
  local result=$?
  set +e
  [[ -z "$edge" ]] || docker rm -fv "$edge" >/dev/null || result=1
  [[ -z "$issuer" ]] || docker rm -fv "$issuer" >/dev/null || result=1
  if [[ -n "$probe" ]]; then
    wait "$probe"
    result=1
  fi
  cleanup_project "$project" "$bundle" || result=1
  cleanup_project "$ledger-production" "$work/ledger/deploy/production" || result=1
  [[ -z "$network_id" ]] || docker network rm "$network_id" >/dev/null || result=1
  rm -rf -- "$work"
  exit "$result"
}
trap cleanup_deployment EXIT

unset FORJ_INGRESS_IMAGE
go build -o "$work/forj" ./cmd/forj
export PATH="$work:$PATH"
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
if [[ -n "$target" ]]; then
  # Exercise the exact step emitted for a self-hosted runner. No workflow is pushed to GitHub.
  (
    cd source
    mkdir -p .github/workflows
    printf 'name: CI\non: push\njobs:\n  test:\n    runs-on: self-hosted\n    steps:\n      - run: go test ./...\n' >.github/workflows/build.yml
    forj deploy:ci
    awk '/^ +run: \|$/ {step=1; next} /^ +shell: bash$/ {exit} step' .github/workflows/forj-deploy.yml >"$work/deploy-step.sh"
    grep -q 'forj deploy "' "$work/deploy-step.sh"
    bash -n "$work/deploy-step.sh"
  )
  files+=(.github/workflows)
fi
# A CI checkout has no prior bundle, local environment or generated ignore file.
git -C source init -q
git -C source add -- .gitignore .goforj.yml .env.example app cmd go.mod go.sum internal "${files[@]}"
git -C source -c core.hooksPath=/dev/null -c user.name=Fixture -c user.email=fixture@example.com \
  commit --no-gpg-sign -qm 'test: prepare a disposable deployment'
git clone -q --local source shop
cd shop
revision=$(git rev-parse HEAD)
first_deploy "${https[@]}" --dry-run --json
test ! -e "$bundle"

expect_missing_environment() {
  if first_deploy --revision "$revision" --json >"$work/foreign.json" 2>"$work/foreign.log"; then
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
  # The portable build can refresh generated source. Exercise the ordinary deploy retry.
  if first_deploy --json >"$work/offline.json" 2>"$work/offline.log"; then
    echo "A render bypassed the existing volume check" >&2
    exit 1
  fi
  test ! -s "$work/offline.json"
  grep -F "already has data volumes for $project" "$work/offline.log" || { cat "$work/offline.log" >&2; exit 1; }
  if (cd deploy/production && forj deploy) >"$work/copied.log" 2>&1; then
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

if ! first_deploy "${https[@]}" --revision "$revision" --json >"$work/first.json" 2>"$work/first.log"; then
  cat "$work/first.log" >&2
  exit 1
fi
cat "$work/first.log" >&2
grep -Fq 'Back up deploy/production/.env privately' "$work/first.log"
grep -Fq "\"revision\":\"$revision\"" "$work/first.json"
grep -Fq '"route_state":"connected"' "$work/first.json"
grep -Fq '"readiness":"ready"' "$work/first.json"
test -z "$(git status --porcelain --untracked-files=all)"
forj use production about --json >"$work/about"
grep -Eq '"environment":[[:space:]]*"production"' "$work/about"
if [[ -n "$target" ]]; then
  grep -Fq "\"host\":\"$target\"" "$work/first.json"
  # A saved SSH binding must still reach the App with a conflicting workstation configuration.
  DOCKER_HOST="unix://$work/missing.sock" DOCKER_CONTEXT="$project-missing" \
    forj use production app about --json >"$work/saved-host.json"
  grep -Eq '"environment":[[:space:]]*"production"' "$work/saved-host.json"
  echo "Verified the saved SSH destination with conflicting Docker overrides."
fi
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
if [[ "$variant" == pooled ]]; then
  # Confirm that the supplied image actually uses the pooled HTTP/1.1 handler.
  response=$(docker exec "$issuer" curl --max-time 5 -sS --http1.1 --cacert "$ca" -X REPORT -w ' %{http_code}' "$url")
  if [[ "$response" != 'unsupported method 405' ]]; then
    echo "Expected the pooled HTTP/1.1 method limit. Check the image was built with --target pooled." >&2
    exit 1
  fi
  echo "Verified the pooled HTTP/1.1 method limit."
fi
forj deploy:status --json >"$work/serving.json"
grep -Fq '"ingress":"managed"' "$work/serving.json"
grep -Fq '"certificate":{' "$work/serving.json"
grep -Fq '"live_state":"current"' "$work/serving.json"
grep -Fq '"route_state":"connected"' "$work/serving.json"

first=$(service_id)
test -n "$first"
if ! $sqlite; then
  test "$(read_admin)" = 'Hello, World!'
  forj use production admin about --json >"$work/admin.json"
  grep -Eq '"app":[[:space:]]*"admin"' "$work/admin.json"
fi
cp "$bundle/.env" "$work/first.env"
# A fresh runner may have all required secrets and still be missing its domain variable.
git clone -q --local "$work/source" "$work/runner"
runner_deploy() {
  local domain=$1
  if [[ -n "$target" ]]; then
    FORJ_HOST=$target FORJ_REVISION=$(git rev-parse HEAD) FORJ_DOMAIN=$domain FORJ_INGRESS= FORJ_PUBLISH= \
      FORJ_PRODUCTION_ENV=$(cat "$work/first.env") bash "$work/deploy-step.sh"
  else
    local flags=(--revision "$(git rev-parse HEAD)" --json)
    if [[ -n "$domain" ]]; then flags+=("${https[@]}"); fi
    mkdir -p deploy/production
    cp "$work/first.env" deploy/production/.env
    first_deploy "${flags[@]}"
  fi
}
(
  cd "$work/runner"
  if runner_deploy "" >"$work/no-domain.json" 2>"$work/no-domain.log"; then
    echo "A fresh checkout disconnected a live HTTPS route" >&2
    exit 1
  fi
  test ! -s "$work/no-domain.json"
  grep -Fq 'FORJ_DOMAIN=shop.lab.test' "$work/no-domain.log"
  test ! -e deploy/production.yml
  if [[ -n "$target" ]]; then test ! -e deploy/production/.env; fi
)
test "$(service_id)" = "$first"
test "$(read_app)" = 'Hello, World!'
echo "Verified that omitting the CI domain kept the same container serving HTTPS."
TIMEFORMAT='Repeat deployment took %3R seconds.'
if ! { time forj deploy --revision "$revision" --json >"$work/repeated.json"; } 2>"$work/repeated.log"; then
  cat "$work/repeated.log" >&2
  exit 1
fi
cat "$work/repeated.log" >&2
if grep -Fq 'Created .env with fresh local secrets' "$work/first.log" "$work/repeated.log"; then
  echo "Revision builds must not announce temporary development credentials" >&2
  exit 1
fi
test ! -e .env
cmp "$bundle/.env" "$work/first.env"
grep -Fq "\"revision\":\"$revision\"" "$work/repeated.json"
test "$(service_id)" = "$first"
test "$(read_app)" = 'Hello, World!'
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
forj deploy --revision "$revision" --json >"$work/reconnected.json"
test "$(service_id)" = "$first"
test "$(read_app)" = 'Hello, World!'
echo "Verified that a repeat deploy restarted ingress and reconnected the Project network."

# A bundle rendered for a different proxy must not detach the live App from ingress.
forj deploy:render --ingress external
cp "$bundle/compose.yaml" "$work/portable.yaml"
if forj use production deploy >"$work/unsafe.out" 2>"$work/unsafe.err"; then
  echo "Expected a managed update to require forj deploy from source" >&2
  exit 1
fi
grep -F 'Run forj deploy from the Project root' "$work/unsafe.err"
forj use production up
test "$(service_id)" = "$first"
test "$(read_app)" = 'Hello, World!'
forj use production down
forj use production up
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
  sed 's/Hello, World!/Ledger/' "$controller" >"$work/ledger-update"
  mv "$work/ledger-update" "$controller"
  first_deploy --domain ledger.lab.test --json >"$work/ledger.json"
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
  if ! forj "$@" 2>"$work/progress"; then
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
  printf '\nFORJ_TEST_DB_FILE=/data/_data/sqlite/app.db\nDB_DSN=${FORJ_TEST_DB_FILE}\n' >>"$bundle/.env"
fi
verify_handoff deploy --json
test "$(read_app)" = 'Second release'
if $sqlite; then
  migration_id=$(docker ps -aq --filter "label=com.docker.compose.project=$project" --filter label=com.docker.compose.service=migrate_app)
  test -n "$migration_id"
  for container in "$(service_id)" "$migration_id"; do
    docker inspect -f '{{range .Config.Env}}{{println .}}{{end}}' "$container" | grep -Fxq 'DB_DSN=/data/_data/sqlite/app.db'
  done
  echo "Verified the App and its migration used the production database path."
else
  test "$(read_admin)" = 'Second release'
fi
serving=$(service_id)
test -n "$serving"
cp "$bundle/compose.yaml" "$work/serving.yaml"
if $sqlite; then
  # Reject a migration before a candidate can take traffic or replace the active image.
  app_image=$(docker image inspect --format '{{.Id}}' "$project-app")
  migration=migrations/migrate_cmd.go
  sed '/streams := migrationPlan(c.Connection)/i\
  if !c.DryRun { return fmt.Errorf("test migration failed") }
' "$migration" >"$work/invalid-migration"
  mv "$work/invalid-migration" "$migration"
  if forj deploy --json >"$work/rejected" 2>"$work/error"; then
    echo "Expected a failed migration" >&2
    exit 1
  fi
  test ! -s "$work/rejected"
  grep -F 'migration migrate_app failed before App replacement' "$work/error"
  cmp "$bundle/compose.yaml" "$work/serving.yaml"
  test "$(docker image inspect --format '{{.Id}}' "$project-app")" = "$app_image"
  test "$(docker image inspect --format '{{.Id}}' "$project-migrate_app")" = "$app_image"
  forj use production up
  test "$(service_id)" = "$serving"
  test "$(read_app)" = 'Second release'
  git show "$revision:$migration" >"$migration"
elif [[ "$owner" == go-v1 ]]; then
  # Reject the build after Docker writes its images, then reject promotion after the admin tag moves.
  mkdir "$work/reject"
  cat >"$work/reject/docker" <<'SH'
#!/bin/sh
set -eu
case "$*" in
  *"compose -p $PROJECT -f compose.yaml -f - build "*)
    if [ -n "${FAIL_AFTER_BUILD:-}" ]; then
      "$REAL_DOCKER" "$@"
      : >"$FAIL_AFTER_BUILD"
      echo 'fixture: rejected completed build' >&2
      exit 1
    fi;;
  *"image tag forj.local/handoff:"*" $PROJECT-app")
    case "$1" in
      --host|--context) set -- "$1" "$2";;
      *) set --;;
    esac
    "$REAL_DOCKER" "$@" image inspect -f '{{.Id}}' "$PROJECT-admin" >"$REJECTED"
    echo 'fixture: rejected HTTP promotion' >&2
    exit 1;;
esac
exec "$REAL_DOCKER" "$@"
SH
  chmod 700 "$work/reject/docker"
  admin_image=$(docker image inspect -f '{{.Id}}' "$project-admin")
  cp "$controller" "$work/second.go"
  sed 's/Hello from hello controller/Rejected sibling build/' "$work/second.go" >"$controller"
  real_docker=$(command -v docker)
  app_image=$(docker image inspect -f '{{.Id}}' "$project-app")
  if PROJECT=$project REAL_DOCKER=$real_docker FAIL_AFTER_BUILD="$work/built" PATH="$work/reject:$PATH" \
      forj deploy --json >"$work/rejected" 2>"$work/error"; then
    echo "Expected the completed build to be rejected" >&2
    exit 1
  fi
  test -f "$work/built"
  test ! -s "$work/rejected"
  grep -F 'build replacement services' "$work/error"
  if grep -Fq 'Restoring the last healthy release' "$work/error"; then exit 1; fi
  test "$(docker image inspect -f '{{.Id}}' "$project-admin")" = "$admin_image"
  test "$(docker image inspect -f '{{.Id}}' "$project-app")" = "$app_image"
  test "$(service_id)" = "$serving"
  cmp "$bundle/compose.yaml" "$work/serving.yaml"
  echo "Verified a rejected build left both service tags and the running App untouched."
  if PROJECT=$project REAL_DOCKER=$real_docker REJECTED="$work/rejected-image" PATH="$work/reject:$PATH" \
      forj deploy --json >"$work/rejected" 2>"$work/error"; then
    echo "Expected image promotion to fail" >&2
    exit 1
  fi
  test ! -s "$work/rejected"
  grep -F 'fixture: rejected HTTP promotion' "$work/error"
  grep -F 'Restored the last healthy release' "$work/error"
  test "$(cat "$work/rejected-image")" != "$admin_image"
  cmp "$bundle/compose.yaml" "$work/serving.yaml"
  mv "$work/second.go" "$controller"
  docker rm -f "$(service_id "$project" admin)" >/dev/null
  forj use production up admin
  test "$(read_admin)" = 'Second release'
  test "$(docker inspect -f '{{.Image}}' "$(service_id "$project" admin)")" = "$admin_image"
  test "$(read_app)" = 'Second release'
  echo "Verified a recreated App used the previous image after promotion failed."
fi
launcher=internal/cmd/run_cmd.go
sed 's/if len(c.runtimes) == 0 {/if len(c.runtimes) > 0 {/' "$launcher" >"$work/unhealthy"
mv "$work/unhealthy" "$launcher"
if forj deploy --json >"$work/rejected" 2>"$work/error"; then
  echo "Expected startup failure" >&2
  exit 1
fi
test ! -s "$work/rejected"
grep -F 'HTTPS still points to the previous service' "$work/error"
cmp "$bundle/compose.yaml" "$work/serving.yaml"
forj use production up
test "$(service_id)" = "$serving"
test "$(read_app)" = 'Second release'

if $sqlite; then
  if forj deploy:rollback >"$work/rollback.out" 2>"$work/rollback.err"; then
    echo "Expected automatic rollback to stay disabled after migrations" >&2
    exit 1
  fi
  grep -F 'automatic rollback is disabled for releases with migrations' "$work/rollback.err"
  git show "$revision:$launcher" >"$launcher"
  git show "$revision:$controller" >"$controller"
  verify_handoff deploy --json
  forj use production migrate --dry-run
elif [[ "$owner" == go-v1 ]]; then
  # Simulate losing the drain acknowledgment after each switch. All other Docker
  # commands, including traffic switches, run on the real daemon with a broken checkout.
  mkdir "$work/drain"
  cat >"$work/drain/docker" <<'SH'
#!/bin/sh
set -eu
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
    if REAL_DOCKER=$real_docker FAIL_DRAIN=$phase COUNTER="$work/count-$phase" PATH="$work/drain:$PATH" \
      forj deploy:rollback >"$work/retry.log" 2>&1; then
      echo "Expected interruption after rollback switch $phase" >&2
      exit 1
    fi
    grep -F 'fixture: interrupted drain' "$work/retry.log" || { cat "$work/retry.log" >&2; exit 1; }
    test "$(read_app)" = 'Hello, World!'
    forj deploy:status --json >"$work/retry.json"
    grep -Fq '"rollback_available":true' "$work/retry.json"
    if [[ $phase == 1 ]]; then
      grep -Fq '"route_state":"handoff"' "$work/retry.json"
      if forj deploy:unroute >"$work/unfinished.log" 2>&1; then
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
  forj deploy:rollback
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
    runner_deploy shop.lab.test >"$work/runner.json"
    if [[ -n "$target" ]]; then test ! -e deploy/production/.env; fi
  )
  test "$(read_app)" = 'Runner release'
  running=$(service_id)
  forj deploy:status --json >"$work/stale.json"
  grep -Fq '"live_state":"different"' "$work/stale.json"
  grep -Fq '"rollback_available":false' "$work/stale.json"
  for action in deploy:rollback deploy:unroute 'use production up' \
    'use production start' 'use production stop' 'use production restart' 'use production down'; do
    read -ra args <<<"$action"
    if forj "${args[@]}" >"$work/stale.log" 2>&1; then
      echo "A stale checkout ran $action against the CI release" >&2
      exit 1
    fi
    grep -Fq 'This checkout last deployed' "$work/stale.log"
  done
  test "$(service_id)" = "$running"
  test "$(read_app)" = 'Runner release'
  echo "Verified that a stale checkout could not change the runner's services or HTTPS route."
fi

# Keep the additional TCP endpoint on a private bridge shared only with the test client.
git show "$revision:$launcher" >"$launcher"
git show "$revision:$controller" >"$controller"
if [[ "$owner" == go-v1 ]]; then
  cat >"$bundle/compose.override.yaml" <<'YAML'
services:
  forj-ports:
    ports: !reset []
YAML
  forj deploy --publish 9000:3000/tcp --json >"$work/dual.json"
  test "$(read_app)" = 'Hello, World!'
  docker network connect "${project}_ports" "$issuer"
  test "$(docker exec "$issuer" curl --max-time 5 -fsS http://forj-ports:9000/api/v1/hello)" = 'Hello, World!'
  if ! $sqlite; then
    if REAL_DOCKER=$real_docker FAIL_DRAIN=1 COUNTER="$work/unroute-count" PATH="$work/drain:$PATH" \
      forj deploy:unroute >"$work/unroute-interrupted.log" 2>&1; then
      echo "Expected interruption while draining the withdrawn HTTPS route" >&2
      exit 1
    fi
    grep -Fq 'retry forj deploy:unroute' "$work/unroute-interrupted.log"
    docker inspect -f '{{range $key, $_ := .NetworkSettings.Networks}}{{println $key}}{{end}}' "$edge" | grep -Fx "$project-ingress"
    forj deploy:status >"$work/unroute-status.log"
    grep -Fq 'forj deploy:unroute' "$work/unroute-status.log"
    forj deploy --dry-run --json >"$work/unroute-next.json"
    if grep -Eq '"domain":|"ingress":"(native|pooled)"' "$work/unroute-next.json"; then
      echo "An interrupted drain would republish the withdrawn domain." >&2
      exit 1
    fi
    if forj deploy --json >"$work/draining.json" 2>"$work/draining.log"; then
      echo "Unexpectedly replaced a release while HTTPS was draining." >&2
      exit 1
    fi
    grep -Fq 'Retry forj deploy:unroute' "$work/draining.log" || { cat "$work/draining.log" >&2; exit 1; }
  fi
elif ! $sqlite; then
  # Take ownership back from the simulated CI runner before removing its route.
  forj deploy --json >"$work/reclaimed.json"
fi
forj deploy:unroute
test "$(docker exec "$issuer" curl --max-time 5 -fsS --cacert "$ca" "$ledger_url")" = Ledger
test "$(ledger_instance)" = "$ledger_before"
(cd "$work/ledger" && forj deploy:unroute)
echo "Verified that withdrawing Shop kept Ledger serving from the same running container."
test "$(docker exec "$edge" ingress list)" = '[]'
test -n "$(service_id)"
forj deploy --dry-run --json >"$work/unrouted.json"
if grep -Eq '"domain":|"ingress":"(native|pooled)"' "$work/unrouted.json"; then
  echo "The next deploy would reuse a withdrawn HTTPS route." >&2
  exit 1
fi
if [[ "$owner" == go-v1 ]]; then
  grep -Fq '"tcp:9000":"app:3000"' "$work/unrouted.json"
  forj use production up
  test "$(docker exec "$issuer" curl --max-time 5 -fsS http://forj-ports:9000/api/v1/hello)" = 'Hello, World!'
  docker network disconnect "${project}_ports" "$issuer"
  rm "$bundle/compose.override.yaml"
  forj deploy --publish none --json >"$work/private.json"
  test "$(docker exec "$edge" ingress list)" = '[]'
  echo "Verified independent HTTPS and TCP withdrawal."
fi

# After down the App has no logs. Follow the command shown by status.
forj use production down
if forj use production about --json >"$work/down.json" 2>"$work/down.log"; then exit 1; fi
test ! -s "$work/down.json"
grep -F 'Start the service with forj use production up app' "$work/down.log"
if (cd "$bundle" && forj about --json) >"$work/bundle-down.json" 2>"$work/bundle-down.log"; then exit 1; fi
test ! -s "$work/bundle-down.json"
grep -F 'Start the service with forj up app' "$work/bundle-down.log"
forj deploy:status >"$work/stopped"
grep -F 'forj use production up' "$work/stopped"
if grep -Fq 'deploy:status --logs' "$work/stopped"; then exit 1; fi
# A second checkout has no history, but down has preserved the first App's data.
git clone -q --local "$work/source" "$work/fresh"
(cd "$work/fresh" && expect_missing_environment && expect_offline_refusal)
forj use production up
test -n "$(service_id)"
forj deploy:status >"$work/restarted"
grep -F 'forj deploy:status --logs' "$work/restarted"
if grep -Fq 'forj use production up' "$work/restarted"; then exit 1; fi

# Restoring the private settings is enough to adopt the same named volumes from a fresh checkout.
(
  cd "$work/fresh"
  cp "$bundle/.env" deploy/production/.env
  first_deploy --json >"$work/restored-release.json"
  cmp "$bundle/.env" deploy/production/.env
  forj deploy:status --json >"$work/restored-status.json"
  grep -Fq '"live_state":"current"' "$work/restored-status.json"
  grep -Fq '"health":"healthy"' "$work/restored-status.json"
)
restored_app=$(service_id)
test -n "$restored_app"
if forj use production up app >"$work/stale-private.log" 2>&1; then
  echo "An old private release replaced the restored App" >&2
  exit 1
fi
grep -Fq 'This checkout last deployed' "$work/stale-private.log"
test "$(service_id)" = "$restored_app"
mv _data/forj/production-releases.json "$work/old-releases.json"
if forj use production up --build >"$work/stale-copy.log" 2>&1; then
  echo "A copied binding without history replaced the restored App" >&2
  exit 1
fi
if (cd "$bundle" && forj up --build) >"$work/stale-bundle.log" 2>&1; then
  echo "A stale bundle replaced the restored App during startup" >&2
  exit 1
fi
for log in "$work/stale-copy.log" "$work/stale-bundle.log"; do
  grep -Fq 'service differs from this deployment' "$log"
done
test "$(service_id)" = "$restored_app"
echo "Verified that restoring the original environment adopted existing volumes and protected the new private release."

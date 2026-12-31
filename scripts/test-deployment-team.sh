#!/usr/bin/env bash
# Prove that production belongs to the Docker host, across disposable team checkouts.
set -euo pipefail
umask 077

cd "$(dirname "$0")/.."
if [[ $# != 0 || ( -z ${FORJ_TEAM_HOST:-} && -z ${FORJ_TEAM_CONTEXT:-} ) || ( -n ${FORJ_TEAM_HOST:-} && -n ${FORJ_TEAM_CONTEXT:-} ) ]]; then
  echo "Usage: FORJ_TEAM_CONTEXT=orbstack $0" >&2
  echo "   or: FORJ_TEAM_HOST=user@host $0" >&2
  exit 2
fi
export GOWORK=off
unset CI FORJ_HOST FORJ_DOMAIN FORJ_INGRESS FORJ_PUBLISH FORJ_INGRESS_IMAGE
unset FORJ_WEBHOOK_SECRET FORJ_TEAM_ACCEPTANCE_WORK FORJ_TEAM_ACCEPTANCE_SHOP
if [[ -n ${FORJ_TEAM_HOST:-} ]]; then
  unset DOCKER_CONTEXT
  export DOCKER_HOST="ssh://$FORJ_TEAM_HOST"
  destination_key=host
  destination=$FORJ_TEAM_HOST
else
  unset DOCKER_HOST
  export DOCKER_CONTEXT=$FORJ_TEAM_CONTEXT
  destination_key=context
  destination=$FORJ_TEAM_CONTEXT
fi
# Keep the YAML scalar unambiguous without requiring a YAML editing dependency.
if [[ ! $destination =~ ^[a-zA-Z0-9_.@:/-]+$ ]]; then
  echo "Use an SSH destination or Docker context without YAML special characters." >&2
  exit 2
fi
docker info >/dev/null
docker compose version
work=$(mktemp -d /tmp/forj-team.XXXXXXXX)
suffix=$(echo "${work##*.}" | tr '[:upper:]' '[:lower:]')
shop=teamshop$suffix
ledger=teamledger$suffix
bundle=teambundle$suffix
bundle_lock=forj-deploy-lock-$bundle-production
projects=("$shop-production" "$ledger-production" "$bundle-production")
for project in "${projects[@]}"; do
  if [[ -n $(docker ps -aq --filter "label=com.docker.compose.project=$project") ]] ||
     [[ -n $(docker network ls -q --filter "label=com.docker.compose.project=$project") ]] ||
     [[ -n $(docker volume ls -q --filter "label=com.docker.compose.project=$project") ]] ||
     docker volume inspect "forj-deploy-state-$project" >/dev/null 2>&1 ||
     docker volume inspect "forj-deploy-lock-$project" >/dev/null 2>&1; then
    echo "Refusing to reuse existing resources for fixture $project" >&2
    exit 1
  fi
done

# fixture_lock checks ownership before removing the simulated competing writer.
fixture_lock() {
  [[ $(docker volume inspect --format '{{index .Labels "dev.goforj.deploy.owner"}}' "$bundle_lock" 2>/dev/null) == "$bundle" ]]
}

# cleanup removes only resources bearing an exact fixture project label or state name.
cleanup() {
  local result=$? project id listener_pid
  trap - EXIT
  set +e
  if fixture_lock; then
    docker volume rm "$bundle_lock" >/dev/null || result=1
  fi
  # The PID records a private process group, including a deploy interrupted mid-build.
  if [[ -f $work/webhook.pid ]]; then
    read -r listener_pid <"$work/webhook.pid"
    if [[ $listener_pid =~ ^[1-9][0-9]*$ ]]; then
      kill -TERM -- "-$listener_pid" 2>/dev/null
      kill -KILL -- "-$listener_pid" 2>/dev/null
    fi
  fi
  for project in "${projects[@]}"; do
    while read -r id; do
      [[ -z $id ]] || docker rm -fv "$id" >/dev/null || result=1
    done < <(docker ps -aq --filter "label=com.docker.compose.project=$project")
    while read -r id; do
      [[ -z $id ]] || docker network rm "$id" >/dev/null || result=1
    done < <(docker network ls -q --filter "label=com.docker.compose.project=$project")
    while read -r id; do
      [[ -z $id ]] || docker volume rm "$id" >/dev/null || result=1
    done < <(docker volume ls -q --filter "label=com.docker.compose.project=$project")
    if docker volume inspect "forj-deploy-state-$project" >/dev/null 2>&1; then
      docker volume rm "forj-deploy-state-$project" >/dev/null || result=1
    fi
    while read -r id; do
      [[ -z $id ]] || docker image rm --no-prune "$id" >/dev/null || result=1
    done < <(docker image ls --format '{{.Repository}}:{{.Tag}}' --filter "label=com.docker.compose.project=$project" | sort -u)
    while read -r id; do
      [[ -z $id ]] || docker image rm --no-prune "$id" >/dev/null || result=1
    done < <(docker image ls -aq --filter "label=com.docker.compose.project=$project" --filter dangling=true | sort -u)
  done
  if [[ $result != 0 ]]; then
    echo "Team deployment acceptance failed. Private transcripts retained at $work" >&2
  else
    rm -rf -- "$work"
  fi
  exit "$result"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

if [[ -n ${FORJ_TEAM_CLI:-} ]]; then
  cp "$FORJ_TEAM_CLI" "$work/forj"
else
  go build -o "$work/forj" ./cmd/forj
fi
export PATH="$work:$PATH"
mkdir -p "$work/settings-a" "$work/settings-ci" "$work/settings-b"
export FORJ_CONFIG_DIR=$work/settings-a

# seed commits only shared source and destination intent, never local production artifacts.
seed() {
  local name=$1 body=$2
  forj new --name "$name" --module "example.com/$name" --path "$work/seed-$name" \
    --components cli,web_api,docker --atlas skip --no-global --no-interaction
  (
    cd "$work/seed-$name"
    sed "s/Hello, World!/$body/" internal/hello/controller.go >"$work/controller"
    mv "$work/controller" internal/hello/controller.go
    cat >deploy.yaml <<CONFIG
targets:
  production:
    $destination_key: $destination
    ingress: external
CONFIG
    git init -q -b main
    git add -- .gitignore .goforj.yml .env.example app cmd go.mod go.sum internal containers docker-compose.yml deploy.yaml
    git -c core.hooksPath=/dev/null -c user.name=Fixture -c user.email=fixture@example.com \
      commit --no-gpg-sign -qm 'test: prepare a disposable team deployment'
  )
}

# clone checks that an identity receives neither ignored files nor another user's selection.
clone() {
  git clone -q --no-local "$work/seed-$1" "$2"
  test ! -e "$2/deploy"
  test ! -e "$2/.env"
  test ! -e "$2/.forj"
}

# publish advances the disposable source repository without sharing ignored artifacts.
publish() {
  local name=$1 checkout=$2 revision
  revision=$(git -C "$checkout" rev-parse HEAD)
  git -C "$work/seed-$name" fetch -q --no-tags "$checkout" main
  git -C "$work/seed-$name" -c core.hooksPath=/dev/null merge -q --ff-only FETCH_HEAD
  test "$(git -C "$work/seed-$name" rev-parse HEAD)" = "$revision"
}

# app_id scopes every observation to one unique Compose project.
app_id() {
  docker ps -q --filter "label=com.docker.compose.project=$1-production" \
    --filter label=com.docker.compose.service=app --filter label=com.docker.compose.oneoff=False --filter health=healthy
}

# expect_body uses the real HTTP endpoint without publishing a host port or sharing ingress.
expect_body() {
  local name=$1 expected=$2 id body
  id=$(app_id "$name")
  test -n "$id"
  if [[ $name == "$shop" ]]; then
    docker exec "$id" sh -c 'test "$FORJ_TEAM_MARKER" = host-only'
    test "$(docker inspect --format '{{.Config.StopTimeout}}' "$id")" = 365
  fi
  body=$(docker exec "$id" wget -T 5 -qO- http://127.0.0.1:3000/api/v1/hello)
  if [[ $body != "$expected" ]]; then
    echo "Unexpected HTTP response for $name: $body" >&2
    return 1
  fi
}

# expect_environment verifies plain command routing through the public App command.
expect_environment() {
  local expected=$1 output=$2
  forj about --json >"$output"
  grep -Eq "\"environment\":[[:space:]]*\"$expected\"" "$output"
}

# expect_refusal requires an actionable failure and proves that no service was changed.
expect_refusal() {
  local label=$1
  shift
  if "$@" </dev/null >"$work/$label.log" 2>&1; then
    echo "Expected $label to refuse the operation" >&2
    return 1
  fi
  grep -Eiq 'confirm|interact|approval|terminal|personal selections' "$work/$label.log"
  test "$(app_id "$shop")" = "$shop_before"
  test "$(app_id "$ledger")" = "$ledger_before"
}

seed "$shop" 'Original team release'
seed "$ledger" 'Untouched ledger'
clone "$shop" "$work/a-shop"
clone "$ledger" "$work/a-ledger"
echo 'Developer A: deploy two independent Projects to the same host.'
mkdir -p "$work/a-shop/deploy/production"
cat >"$work/a-shop/deploy/production/compose.override.yaml" <<'YAML'
services:
  app:
    env_file: ./operator.env
    stop_grace_period: ${TEAM_GRACE:-365s}
YAML
# A teammate's shell must never change the saved stop policy.
export TEAM_GRACE=1s
printf 'FORJ_TEAM_MARKER=host-only\nAPP_NAME="Team Shop"\nAPP_SHUTDOWN_TIMEOUT=180s\n' >"$work/a-shop/deploy/production/operator.env"
(
  cd "$work/a-shop"
  before=$(git status --porcelain --untracked-files=all)
  forj deploy --target production --no-interaction --json >"$work/a-shop.json"
  test "$(git status --porcelain --untracked-files=all)" = "$before"
)
(
  cd "$work/a-ledger"
  if [[ $destination_key == host ]]; then
    # On a new host, naming the SSH destination is enough to get started.
    rm deploy.yaml
    forj deploy --host "$destination" --ingress external --json >"$work/a-ledger.json"
    test -s deploy.yaml
  else
    forj deploy --target production --no-interaction --json >"$work/a-ledger.json"
  fi
)
test ! -e "$work/a-shop/.env"
test ! -e "$work/a-shop/deploy/production/.env"
test ! -e "$work/a-ledger/deploy"
original=$(sed -n 's/.*"release":"\([0-9a-f]*\)".*/\1/p' "$work/a-shop.json")
test "${#original}" = 12
expect_body "$shop" 'Original team release'
expect_body "$ledger" 'Untouched ledger'
ledger_before=$(app_id "$ledger")
docker volume inspect "forj-deploy-state-$shop-production" >/dev/null

# A client file cannot back a running service after the release workspace is removed.
(
  cd "$work/a-shop"
  shop_before=$(app_id "$shop")
  override=deploy/production/compose.override.yaml
  cp "$override" "$work/original.yaml"
  for key in configs secrets volumes; do
    if [[ $key == volumes ]]; then
      printf "services: {app: {volumes: ['./operator.env:/etc/app/settings:ro']}}\n" >"$override"
    else
      printf 'services: {app: {%s: [sample]}}\n%s: {sample: {file: operator.env}}\n' "$key" "$key" >"$override"
    fi
    if forj deploy --target production --no-interaction --json >"$work/$key.log" 2>&1; then
      echo "Unexpectedly activated a temporary $key mount" >&2
      exit 1
    fi
    grep -Fq "services.app.$key" "$work/$key.log"
    test "$(app_id "$shop")" = "$shop_before"
  done
  mv "$work/original.yaml" "$override"
  expect_body "$shop" 'Original team release'
  forj use production --no-interaction stop app
  forj use production --no-interaction start app
  for ((attempt = 0; attempt < 30; attempt++)); do
    [[ $(app_id "$shop") == "$shop_before" ]] && break
    sleep 1
  done
  test "$(app_id "$shop")" = "$shop_before"
  expect_body "$shop" 'Original team release'
  echo 'Verified refused client mounts left the original container healthy and restartable.'
)

if [[ $destination_key == host ]]; then
  # Losing the shared file must not turn the same SSH command into consent.
  (
    cd "$work/a-ledger"
    rm deploy.yaml
    shop_before=$(app_id "$shop")
    expect_refusal missing-target forj deploy --host "$destination" --ingress external --json
    grep -Fq "Confirmation required for $ledger-production" "$work/missing-target.log"
    test ! -e deploy.yaml
    echo 'Verified SSH bootstrap and refusal to replace an existing release without confirmation.'
  )
fi

# CI starts from committed source. No environment file, bundle or history is copied.
echo 'CI: deploy an edited API response from a fresh clone with CI=true.'
clone "$shop" "$work/ci-shop"
(
  export CI=true FORJ_CONFIG_DIR=$work/settings-ci
  cd "$work/ci-shop"
  sed 's/Original team release/CI team release/' internal/hello/controller.go >"$work/controller"
  mv "$work/controller" internal/hello/controller.go
  git add -- internal/hello/controller.go
  git -c core.hooksPath=/dev/null -c user.name=Fixture -c user.email=fixture@example.com \
    commit --no-gpg-sign -qm 'test: change the team API response'
  forj deploy --target production --revision "$(git rev-parse HEAD)" --no-interaction --json >"$work/ci.json"
  test -z "$(git status --porcelain --untracked-files=all)"
)
ci_revision=$(git -C "$work/ci-shop" rev-parse HEAD)
updated=$(sed -n 's/.*"release":"\([0-9a-f]*\)".*/\1/p' "$work/ci.json")
test "${#updated}" = 12
test "$original" != "$updated"
test ! -e "$work/ci-shop/.env"
test ! -e "$work/ci-shop/deploy"
publish "$shop" "$work/ci-shop"
expect_body "$shop" 'CI team release'
expect_body "$ledger" 'Untouched ledger'
test "$(app_id "$ledger")" = "$ledger_before"

# A copied bundle with the actual settings and older source still cannot take
# ownership of the managed release. Check before discarding both checkouts.
(
  cd "$work/a-shop"
  current=$(app_id "$shop")
  forj deploy:settings --target production --out "$work/private-inputs"
  cp "$work/private-inputs/.env" deploy/production/.env
  forj deploy:render --arch "$(docker version --format '{{.Server.Arch}}')" --ingress external
  for action in deploy up restart down; do
    if (cd deploy/production && forj --confirm "$shop-production" "$action") >"$work/blocked-$action.log" 2>&1; then
      echo "Portable $action changed a managed deployment" >&2
      exit 1
    fi
    grep -Fq 'has managed deployment state' "$work/blocked-$action.log"
  done
  test "$(app_id "$shop")" = "$current"
  expect_body "$shop" 'CI team release'
  forj deploy:status --target production --json >"$work/after-bundle.json"
  grep -Fq '"live_state":"current"' "$work/after-bundle.json"
  grep -Fq "\"live_release\":\"$updated\"" "$work/after-bundle.json"
  rm -rf -- "$work/private-inputs"
  echo 'Verified an older bundle with matching settings cannot replace the CI release.'
)

# Delete both previous identities, including every ignored artifact and user selection.
rm -rf -- "$work/a-shop" "$work/a-ledger" "$work/ci-shop" "$work/settings-a" "$work/settings-ci"
clone "$shop" "$work/b-shop"
test "$(git -C "$work/b-shop" rev-parse HEAD)" = "$ci_revision"
clone "$ledger" "$work/b-ledger"
export FORJ_CONFIG_DIR=$work/settings-b
unset CI
echo 'Developer B: select production and inspect and roll back using only host state.'
(
  cd "$work/b-shop"
  # Redirecting selection must succeed without a terminal or a previous local deployment.
  forj use production </dev/null >"$work/b-use.log"
  expect_environment production "$work/b-about.json"
  grep -Eq '"app":[[:space:]]*"Team Shop"' "$work/b-about.json"
  forj ps >"$work/b-ps.log"
  forj ps app >"$work/b-app-ps.log"
  grep -Fq "$shop-production" "$work/b-app-ps.log"
  forj logs --tail 20 app >"$work/b-logs.log"
  forj deploy:status --json >"$work/b-status.json"
  grep -Fq "$shop-production" "$work/b-status.json"
  grep -Fq '"target":"production"' "$work/b-status.json"
  grep -Fq "\"revision\":\"$ci_revision\"" "$work/b-status.json"
  grep -Fq '"rollback_available":true' "$work/b-status.json"
  test ! -e .env
  test ! -e deploy
  expect_body "$shop" 'CI team release'
  shop_before=$(app_id "$shop")
  # A verified restart needs no binary download, even with a saved override.
  mkdir "$work/no-download"
  command -v docker >"$work/no-download/executable"
  cat >"$work/no-download/docker" <<'SH'
#!/bin/sh
case "$*" in
  *'dd iflag=fullblock if="$p"'*) echo "Unexpected build download" >&2; exit 1;;
esac
IFS= read -r executable <"${0%/*}/executable"
exec "$executable" "$@"
SH
  chmod 700 "$work/no-download/docker"
  PATH="$work/no-download:$PATH" forj use production --no-interaction up app
  test "$(app_id "$shop")" = "$shop_before"
  echo 'Verified healthy startup reused the running image without a binary download.'
  expect_refusal redirected-down forj down
  grep -Fq 'forj use production --no-interaction down' "$work/redirected-down.log"
  expect_refusal ci-down env CI=true forj down
  expect_refusal ci-clear env CI=true forj use local
  grep -F 'CI cannot change personal selections' "$work/ci-clear.log" >/dev/null
  forj use | grep -F '* production' >/dev/null
  # An explicit local switch restores ordinary local App execution.
  forj use local </dev/null >"$work/b-local.log"
  APP_ENV=local expect_environment local "$work/b-local-about.json"
  forj use production </dev/null >"$work/b-reselect.log"
  expect_environment production "$work/b-reselected-about.json"

  # Reproduce an image tag moved to the other Project's executable. Keep
  # the shop's original Compose build label to exercise artifact verification.
  tag=$(docker inspect -f '{{.Config.Image}}' "$shop_before")
  [[ $tag == forj.local/release:* ]]
  build=$(docker inspect -f '{{index .Config.Labels "dev.goforj.build"}}' "$shop_before")
  docker image tag "$(docker inspect -f '{{.Image}}' "$ledger_before")" "$tag"
  docker compose -p "$shop-production" -f - up --detach --no-build --pull never --force-recreate app <<YAML
services:
  app:
    image: "$tag"
    labels:
      dev.goforj.build: "$build"
YAML
  forj deploy:status --json >"$work/wrong-image.json"
  grep -Fq '"live_state":"unverified"' "$work/wrong-image.json"
  grep -Fq '"rollback_available":false' "$work/wrong-image.json"
  if forj use production --no-interaction restart app >"$work/wrong-restart.log" 2>&1; then
    echo "Restart accepted a different Project's image" >&2
    exit 1
  fi
  grep -Fq 'cannot verify the live release' "$work/wrong-restart.log"
  forj use production --no-interaction up --build=false app
  forj deploy:status --json >"$work/repaired.json"
  grep -Fq '"live_state":"current"' "$work/repaired.json"
  grep -Fq "\"live_release\":\"$updated\"" "$work/repaired.json"
  expect_body "$shop" 'CI team release'
  test "$(app_id "$ledger")" = "$ledger_before"
  echo 'Verified wrong-image detection and repair from a fresh checkout without touching the other Project.'
)
(
  cd "$work/b-ledger"
  # A selection for Shop cannot silently select production for another Project.
  APP_ENV=local expect_environment local "$work/ledger-local-about.json"
  forj use production </dev/null >"$work/ledger-use.log"
  expect_environment production "$work/ledger-production-about.json"
  forj ps >"$work/ledger-ps.log"
)
(
  cd "$work/b-shop"
  expect_environment production "$work/shop-isolated-about.json"
  forj deploy:rollback --target production --no-interaction --json >"$work/b-rollback.json"
  grep -Fq "\"id\":\"$original\"" "$work/b-rollback.json"
  forj deploy:status --json >"$work/b-restored-status.json"
)
expect_body "$shop" 'Original team release'
expect_body "$ledger" 'Untouched ledger'
test "$(app_id "$ledger")" = "$ledger_before"

# The receiver gets its own clean clone before the next source revision exists.
echo 'Webhook: deploy a signed loopback event from an independent dedicated clone.'
clone "$shop" "$work/hook-shop"
clone "$shop" "$work/hook-author"
(
  cd "$work/hook-author"
  sed 's/CI team release/Webhook team release/' internal/hello/controller.go >"$work/controller"
  mv "$work/controller" internal/hello/controller.go
  git add -- internal/hello/controller.go
  git -c core.hooksPath=/dev/null -c user.name=Fixture -c user.email=fixture@example.com \
    commit --no-gpg-sign -qm 'test: change the webhook API response'
)
publish "$shop" "$work/hook-author"
mkdir -p "$work/settings-hook"
FORJ_TEAM_ACCEPTANCE_WORK=$work FORJ_TEAM_ACCEPTANCE_SHOP=$shop \
  FORJ_CONFIG_DIR=$work/settings-hook \
  go test -count=1 -timeout 25m -run '^TestDeploymentTeamWebhookAcceptance$' ./internal/deploy
expect_body "$shop" 'Webhook team release'
expect_body "$ledger" 'Untouched ledger'
test "$(app_id "$ledger")" = "$ledger_before"

# A separate CI identity restores host history with no copied state or target selection.
echo 'CI rollback: restore the previous release from another fresh clone.'
rm -rf -- "$work/hook-shop" "$work/hook-author" "$work/settings-hook"
clone "$shop" "$work/ci-rollback-shop"
mkdir -p "$work/settings-ci-rollback"
(
  export CI=true FORJ_CONFIG_DIR=$work/settings-ci-rollback
  cd "$work/ci-rollback-shop"
  forj deploy:rollback --target production --no-interaction --json >"$work/ci-rollback.json"
  grep -Fq "\"id\":\"$original\"" "$work/ci-rollback.json"
  forj deploy:status --target production --json >"$work/ci-rollback-status.json"
)
expect_body "$shop" 'Original team release'
expect_body "$ledger" 'Untouched ledger'
test "$(app_id "$ledger")" = "$ledger_before"

# Exercise real SQLite App commands in an independent, generated portable bundle.
forj new --name "$bundle" --module "example.com/$bundle" --path "$work/$bundle" \
  --components cli,web_api,database_sqlite --atlas skip --no-global --no-interaction
(
  cd "$work/$bundle"
  forj deploy:render --arch "$(docker version --format '{{.Server.Arch}}')" --ingress external
  cd deploy/production
  forj --confirm "$bundle-production" deploy
  docker volume create --label "dev.goforj.deploy.owner=$bundle" --label dev.goforj.deploy.operation=deploy "$bundle_lock" >/dev/null
  fixture_lock
  if forj --confirm "$bundle-production" migrate >"$work/busy-migrate.log" 2>&1; then
    echo 'A portable migration ran while another operation held the deployment lock' >&2
    exit 1
  fi
  grep -Fq 'deployment lock held' "$work/busy-migrate.log"
  expect_environment production "$work/portable-about.json"
  fixture_lock
  docker volume rm "$bundle_lock" >/dev/null
  forj --confirm "$bundle-production" migrate
  if forj down </dev/null >"$work/portable-down.log" 2>&1; then
    echo 'A portable teardown accepted redirected input' >&2
    exit 1
  fi
  grep -Fq "forj --confirm $bundle-production down" "$work/portable-down.log"
  expect_environment production "$work/portable-still-running.json"
  forj --confirm "$bundle-production" down
  test -z "$(docker volume ls -q --filter "name=^$bundle_lock$")"
  echo 'Verified portable inspection, write exclusion, successful retry and lock release.'
)
echo "PASS: $original -> $updated -> $original. Fresh CI deployment and rollback, signed webhook deployment, host-backed team recovery, portable writes and Project isolation."

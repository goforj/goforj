#!/usr/bin/env bash
# Sourced by test-compose-deployment.sh for the optional two-daemon SQLite proof.

# recovery_source_docker pins cleanup and inspection to the SSH source daemon.
recovery_source_docker() {
  (unset DOCKER_CONTEXT; export DOCKER_HOST="ssh://$FORJ_RECOVERY_SOURCE_HOST"; docker "$@")
}

# recovery_owned_volume refuses implicit creation or reuse of a foreign data volume.
recovery_owned_volume() {
  test "$(docker volume inspect --format '{{index .Labels "com.docker.compose.project"}}|{{index .Labels "com.docker.compose.volume"}}' "${project}_app-data")" = "$project|app-data"
}

# recovery_app identifies exactly one fixture App, including a stopped instance.
recovery_app() {
  local id
  id=$(docker ps -aq --filter "label=com.docker.compose.project=$project" \
    --filter label=com.docker.compose.service=app --filter label=com.docker.compose.oneoff=False) || return 1
  [[ -n $id && $id != *$'\n'* ]] || return 1
  test "$(docker inspect --format '{{range .Mounts}}{{if eq .Destination "/data"}}{{.Name}}{{end}}{{end}}' "$id")" = "${project}_app-data" || return 1
  printf '%s\n' "$id"
}

# recovery_row checks the real SQLite database without displaying private data.
recovery_row() {
  test "$(sqlite3 -readonly "$1" 'SELECT value FROM forj_recovery_proof WHERE id = 1;')" = "$suffix"
}

# recovery_prepare_source leaves an owned, stopped source and a private data backup.
recovery_prepare_source() {
  local source_id destination_id containers networks volumes images handoffs volume_owner
  local volume_labels=()
  command -v sqlite3 >/dev/null
  [[ $(docker context inspect "$DOCKER_CONTEXT" --format '{{.Endpoints.docker.Host}}') == unix://* ]]
  destination_id=$(docker info --format '{{.ID}}')
  source_id=$(recovery_source_docker info --format '{{.ID}}')
  [[ -n $source_id && -n $destination_id && $source_id != "$destination_id" ]]
  containers=$(recovery_source_docker ps -aq --filter "label=com.docker.compose.project=$project")
  networks=$(recovery_source_docker network ls -q --filter "label=com.docker.compose.project=$project")
  volumes=$(recovery_source_docker volume ls -q --filter "label=com.docker.compose.project=$project")
  images=$(recovery_source_docker image ls -q --filter "label=com.docker.compose.project=$project")
  handoffs=$(recovery_source_docker ps -aq --filter "label=dev.goforj.handoff=$project")
  if [[ -n $containers || -n $networks || -n $volumes || -n $images || -n $handoffs ]] ||
     recovery_source_docker volume inspect "${project}_app-data" >/dev/null 2>&1 ||
     recovery_source_docker volume inspect "forj-deploy-state-$project" >/dev/null 2>&1 ||
     recovery_source_docker network inspect "$project-ingress" >/dev/null 2>&1; then
    echo "Refusing to reuse existing recovery source resources." >&2
    return 1
  fi
  recovery_source_ready=true
  git clone -q --local "$work/source" "$work/recovery-source"
  (
    unset DOCKER_CONTEXT
    export DOCKER_HOST="ssh://$FORJ_RECOVERY_SOURCE_HOST"
    cd "$work/recovery-source"
    printf 'targets:\n  production:\n    host: %s\n' "$FORJ_RECOVERY_SOURCE_HOST" >deploy.yaml
    mkdir -p deploy/production
    printf 'services:\n  app:\n    env_file: .env.recovery\n' >deploy/production/compose.override.yaml
    printf 'FORJ_RECOVERY_OVERRIDE=%s\n' "$suffix" >deploy/production/.env.recovery
    git add -- deploy.yaml deploy/production/compose.override.yaml
    git check-ignore -q deploy/production/.env.recovery
    git -c core.hooksPath=/dev/null -c user.name=Fixture -c user.email=fixture@example.com \
      commit --no-gpg-sign -qm 'test: configure disposable recovery source'
    base=$(git rev-parse HEAD)
    source_deploy --ingress loopback --revision "$base" --json >"$work/source-first.json" 2>"$work/source-first.log"
    forj use production </dev/null >"$work/source-selected.log"
    forj deploy:settings --target production --out "$work/generated-settings" >"$work/source-settings.log" 2>&1
    cp "$work/generated-settings/.env" "$work/changed.env"
    # Appending one unused setting preserves every generated credential byte.
    printf '\nFORJ_RECOVERY_SETTING=%s\n' "$suffix" >>"$work/changed.env"
    source_deploy --revision "$base" --env-file "$work/changed.env" --json >"$work/source-settings.json" 2>"$work/source-settings-deploy.log"
    forj deploy:settings --target production --out "$work/saved" >"$work/source-saved.log" 2>&1
    cmp "$work/changed.env" "$work/saved/.env"
    cmp deploy/production/.env.recovery "$work/saved/.env.recovery"
    cmp deploy/production/compose.override.yaml "$work/saved/compose.override.yaml"
    recovery_owned_volume
    forj use production --no-interaction stop app >"$work/source-stop.log" 2>&1
    app=$(recovery_app)
    test "$(docker inspect --format '{{.State.Running}}' "$app")" = false
    docker cp "$app:/data/_data/sqlite/app.db" "$work/seed.db"
    sqlite3 "$work/seed.db" "CREATE TABLE forj_recovery_proof (id INTEGER PRIMARY KEY, value TEXT NOT NULL); INSERT INTO forj_recovery_proof VALUES (1, '$suffix');"
    docker cp "$work/seed.db" "$app:/data/_data/sqlite/app.db"
    docker run --rm --network none --label "com.docker.compose.project=$project" \
      --mount "type=volume,src=${project}_app-data,dst=/data,volume-nocopy" "$recovery_alpine" \
      sh -ec 'printf "%s\n" "$1" >/data/recovery-marker; chown 65532:65532 /data/_data/sqlite/app.db /data/recovery-marker' sh "$suffix"
    forj use production --no-interaction start app >"$work/source-start.log" 2>&1
    for version in one two; do
      sed "s/Hello, World!/Recovery $version/; s/Recovery one/Recovery $version/" internal/hello/controller.go >"$work/source-controller"
      mv "$work/source-controller" internal/hello/controller.go
      git -c core.hooksPath=/dev/null -c user.name=Fixture -c user.email=fixture@example.com \
        commit --no-gpg-sign -qm "test: code-only recovery update $version" -- internal/hello/controller.go
      test -z "$(git status --porcelain --untracked-files=all)"
      source_deploy --revision "$(git rev-parse HEAD)" --json >"$work/source-$version.json" 2>"$work/source-$version.log"
    done
    if forj deploy:rollback --target production --no-interaction >"$work/source-rollback.out" 2>"$work/source-rollback.err"; then
      echo "Expected code-only SQLite releases to reject automatic rollback." >&2
      exit 1
    fi
    grep -Fq 'Migrations disable automatic rollback and forj deploy:rollback, even for code-only updates.' "$work/source-rollback.err"
    git checkout -q --detach "$base"
    source_deploy --revision "$base" --json >"$work/source-forward.json" 2>"$work/source-forward.log"
    grep -Fq "\"revision\":\"$base\"" "$work/source-forward.json"
    forj use production --no-interaction stop app >"$work/source-backup-stop.log" 2>&1
    app=$(recovery_app)
    test "$(docker inspect --format '{{.State.Running}}' "$app")" = false
    recovery_owned_volume
    docker cp "$app:/data/_data/sqlite/app.db" "$work/source-row.db"
    recovery_row "$work/source-row.db"
    docker run --rm --network none --label "com.docker.compose.project=$project" \
      --mount "type=volume,src=${project}_app-data,dst=/data,readonly,volume-nocopy" "$recovery_alpine" \
      tar -czf - -C /data . >"$work/recovery-data.tar.gz"
  )
  test -s "$work/recovery-data.tar.gz"
  chmod 600 "$work/recovery-data.tar.gz"
  # The destination must remain empty until the explicit restore creates this volume.
  if docker volume inspect "${project}_app-data" >/dev/null 2>&1; then
    echo "Refusing to overwrite an existing destination data volume." >&2
    return 1
  fi
  volume_owner=$(recovery_source_docker volume inspect --format '{{index .Labels "dev.goforj.volume"}}' "${project}_app-data")
  if [[ -n $volume_owner ]]; then volume_labels=(--label "dev.goforj.volume=$volume_owner"); fi
  docker volume create ${volume_labels[@]+"${volume_labels[@]}"} --label "com.docker.compose.project=$project" \
    --label com.docker.compose.volume=app-data --label "dev.goforj.test=$work" "${project}_app-data" >/dev/null
  recovery_owned_volume
  docker run --rm -i --network none --label "com.docker.compose.project=$project" \
    --mount "type=volume,src=${project}_app-data,dst=/data,volume-nocopy" "$recovery_alpine" \
    tar -xzf - -C /data <"$work/recovery-data.tar.gz"
  (
    cd "$work/recovery-source"
    shared_target
    if forj about --json >"$work/stale-selection.json" 2>"$work/stale-selection.log"; then
      echo "A source selection followed the changed destination." >&2
      exit 1
    fi
    grep -Fq 'destination for production changed' "$work/stale-selection.log"
    forj use local >"$work/recovery-local.log"
  )
  recovery_restore_inputs
  echo "Verified source forward recovery and restored its private SQLite backup on a different daemon."
}

# recovery_restore_inputs tests a private recovery before opting back into HTTPS.
recovery_restore_inputs() (
  git clone -q --local "$work/source" "$work/restore-inputs"
  cd "$work/restore-inputs"
  mkdir -p deploy/production
  cp -p "$work/saved/compose.override.yaml" "$work/saved/.env.recovery" deploy/production/
  # An old checkout may still publish ports that were closed on the source.
  printf "    publish: ['9000:3000/tcp', '9000:3000/udp']\n" >>deploy.yaml
  source_deploy --ingress loopback --publish none --dry-run --json >"$work/restore-preview.json"
  grep -Fq '"withdraw_listeners":true' "$work/restore-preview.json"
  if grep -Fq '"listeners":' "$work/restore-preview.json"; then return 1; fi
  shared_target
  source_deploy --ingress loopback --publish none --env-file "$work/saved/.env" --json \
    >"$work/private-restore.json" 2>"$work/private-restore.log"
  forj deploy:settings --target production --out "$work/private-settings" >"$work/private-settings.log" 2>&1
  diff -qr "$work/saved" "$work/private-settings" >"$work/settings-diff.log"
  docker inspect --format '{{range .Config.Env}}{{println .}}{{end}}' "$(recovery_app)" |
    grep -Fx "FORJ_RECOVERY_OVERRIDE=$suffix" >/dev/null
  # The shared handoff fixture below deliberately uses only generated services.
  : >deploy/production/compose.override.yaml
  source_deploy --ingress loopback --publish none --json >"$work/withdraw-override.json" 2>"$work/withdraw-override.log"
  echo "Verified private override recovery, referenced files and explicit port withdrawal."
)

# recovery_verify_destination checks credentials and data before later smoke-test changes.
recovery_verify_destination() {
  local app
  (cd "$work/recovery-source" && forj use production </dev/null >"$work/destination-reselected.log")
  forj deploy:settings --target production --out "$work/restored-settings" >"$work/restored-settings.log" 2>&1
  cmp "$work/saved/.env" "$work/restored-settings/.env"
  test ! -e "$work/restored-settings/compose.override.yaml"
  test ! -e "$work/restored-settings/.env.recovery"
  recovery_owned_volume
  forj use production --no-interaction stop app >"$work/restored-stop.log" 2>&1
  app=$(recovery_app)
  test "$(docker inspect --format '{{.State.Running}}' "$app")" = false
  docker cp "$app:/data/_data/sqlite/app.db" "$work/destination-row.db"
  docker cp "$app:/data/recovery-marker" "$work/destination-marker"
  recovery_row "$work/destination-row.db"
  test "$(cat "$work/destination-marker")" = "$suffix"
  forj use production --no-interaction start app >"$work/restored-start.log" 2>&1
  for _ in {1..60}; do
    if [[ $(docker inspect --format '{{.State.Health.Status}}' "$app") == healthy ]]; then
      echo "Verified identical restored settings, SQLite row and data file before HTTPS checks."
      return
    fi
    sleep 1
  done
  echo "Restored App did not become healthy." >&2
  return 1
}

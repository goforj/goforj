# Deploy with Docker Compose

Run `forj deploy` to ship a Project to a Linux host over SSH or through a Docker context. Commit the resulting `deploy.yaml`. Anyone with access to the repository and the host can then inspect the running Apps, ship a change, or restore a compatible previous release from a fresh clone.

Install the Project build tools and the Docker CLI with the Compose plugin on the machine running `forj`. Give each Project sharing a host a distinct Project name.

GoForj generates production Compose services from the Apps and components in `.goforj.yml`. Services you add only to the development `docker-compose.yml` stay in development. Put extra production services in `deploy/production/compose.override.yaml`. To operate an existing stack, [bind its Compose files](#use-a-compose-override-or-custom-binding).

## Deploy a Project

If the App needs an existing database, [prepare its connection settings](#connect-an-existing-database) first.

Run `forj deploy` from the Project root. The first interactive deployment asks where to run the Project and how to expose its default HTTP App. On a new SSH host, GoForj checks for Docker and Compose and offers to install missing packages. On subsequent deploys, confirm the full Compose project name when prompted.

```sh
forj deploy
```

On Debian 13 and Ubuntu 24.04, you can review the host changes separately.

```sh
forj host:provision deploy@shop.example.com --dry-run
```

For a fresh Docker Engine install, sign in as root or use an account with passwordless sudo and explicitly grant it Docker group membership. Membership gives root-equivalent access. If you approve that access for `deploy`, run the following command.

```sh
forj deploy --host deploy@shop.example.com --provision --grant-docker-access
```

For a root login, use `forj deploy --host root@shop.example.com --provision`. If the SSH user can already run Docker and only Compose is missing, use `--provision` alone. GoForj installs the matching plugin and leaves Docker group membership unchanged.

GoForj builds for the host architecture, runs configured migrations, starts the runtime services, and checks readiness. A public HTTP App uses managed HTTPS when you provide a domain. Without a domain, GoForj binds HTTP to loopback. For SSH hosts and SSH-backed Docker contexts, start the printed tunnel in another terminal before opening the URL. If the endpoint is unavailable, open the loopback URL on the Docker host. For workers and schedulers, check service state and logs.

Use `--dry-run` to review the checkout and `deploy.yaml` without builds, file changes, or host access. An offline preview cannot see private settings, overrides or route changes held only by the daemon. `--json` writes one report to standard output and progress to standard error. To preview and redeploy the saved production target, run these commands from a terminal. Check the services after the update.

```sh
forj deploy --target production --dry-run
forj deploy --target production --json
forj deploy:status --target production --json
```

On high-latency SSH connections, you can reuse one authenticated connection for multiple Docker commands. To enable this for one server, add a host entry to your private SSH config. GoForj leaves that file alone.

```sshconfig
Host shop.example.com
    ControlMaster auto
    ControlPath ~/.ssh/forj-%C
    ControlPersist 30s
```

## Share targets and select a runtime

Commit `deploy.yaml` to share target transport and routing settings with the team. Each target names exactly one SSH host or Docker context. It can also define a managed domain, external or loopback ingress, and published TCP or UDP ports.

```yaml
targets:
  production:
    host: deploy@shop.example.com
    domain: shop.example.com
  staging:
    context: staging-docker
    ingress: external
```

GoForj saves the selection in your user configuration directory. It follows this checkout across terminals and branch switches. Other clones and worktrees start local, even when a new clone replaces a previous one at the same path.

`forj use local` switches runtime commands back to your machine. If `deploy.yaml` contains one target, `forj deploy` still defaults to that destination. Run `forj use` to see both choices.

`forj use production` selects the target for runtime commands such as `ps`, `logs`, `about`, and `down`. Commands that build or edit source, such as `build`, `dev`, and `make:controller`, stay local. Framework `backup:*` commands use the checkout's database and storage configuration. Check it with `forj backup:plan` before making changes.

```sh
forj use
forj use production
forj ps
forj use staging about
forj use staging deploy:status
forj use staging deploy --dry-run
forj use local
```

`forj use` lists configured destinations offline. An asterisk (`*`) marks your selection. If you see `!`, review the destination and select it again or return to local development. Check the live release with `forj deploy:status`. Tab completion uses the checkout for target and App names. The running release determines which Apps can execute a command.

`forj logs -f` starts with the last 100 lines per service, both locally and on a target. Use `forj logs --tail all app` for the full log. To run the default App's own `logs` command, use `forj app logs`. With no local services, `forj ps --format json` returns `[]` and `forj ps -q` prints no IDs.

With production selected, `forj use staging deploy:status` checks staging once. The preview command `forj use staging deploy --dry-run` is equivalent to `forj deploy --target staging --dry-run`. Both leave production selected. Combining `use staging` and `--target` on a release command fails before host access.

If an App shares a name with a CLI command, put `--` before the App name. For example, `forj -- logs --help` shows help for the deployed App named `logs`. Use `forj use staging -- build about` to inspect an App named `build` on staging.

Naming the selected target again, including with `--target production`, keeps the same Docker daemon check. Review `deploy.yaml` before deploying from another branch. If the file is missing, choosing a host still requires confirmation before replacing an existing or interrupted deployment.

CI ignores personal selections and cannot set or clear them. For unattended changes, name the target and pass `--no-interaction`. For a first deployment in CI, supply `--host` or commit a named Docker context first.

| Task | CI command |
| --- | --- |
| Inspect services | `forj use production ps` |
| Restart services | `forj use production --no-interaction restart` |
| Deploy | `forj deploy --target production --no-interaction` |
| Roll back | `forj deploy:rollback --target production --no-interaction` |

Generated deployments run with `APP_ENV=production`, including targets named `staging` or `qa`. Each target gets a separate Compose project, settings and release history. Run `forj use production --help` for supported service controls and App commands.

The CLI records the selected target together with its transport, Compose project, and Docker daemon identity. When a command uses your selection, GoForj verifies the saved identity. Runtime commands print the destination to standard error. It asks for the full Compose project name before a change, including an App command it cannot classify as read-only. If you intentionally change the destination, review `deploy.yaml` and select the target again. Do not point a saved production target at another daemon to recover a release.

An App prefix gives the App its own commands. For example, `forj admin deploy` runs the `admin` App's command named `deploy`. Run `forj deploy` to ship the Project.

With `local` selected, the first `forj up` initializes a missing `.env` from `.env.example`. An existing `.env` with an empty `COMPOSE_PROFILES` keeps local services disabled.

### Stop and restart services

With production selected, `forj stop app` stops the existing App container. Use `forj start app` to start it again or `forj restart app` to restart it. Neither command runs the generated migration. `forj down` removes the containers and networks and keeps named volumes.

On a selected target, `forj admin down` stops with a hint. Use `forj stop admin` for one service or `forj down` for the whole stack. If the App defines its own `down` command, run `forj use production -- admin down`.

Use `forj up` to recreate missing services from the saved release and wait for readiness. Compose can run a migration dependency again. GoForj checks the generated images on the host and downloads build inputs only for images that need repair. Use `forj deploy` from the Project root to ship source changes.

Use `--revision` to build a full Git commit from a clean checkout. GoForj stages the build in a temporary worktree and checks the original checkout again before activation.

```sh
forj deploy --target production --revision "$(git rev-parse HEAD)"
```

A Project in `apps/shop` can depend on a submodule in `libraries/shared`. With `--revision`, GoForj checks tracked changes across the repository and stages the pinned dependencies, including siblings. Run `git submodule update --init --recursive` in a trusted checkout first. Previews never fetch dependencies or copy ignored files. The generated GitHub Actions workflow checks out submodules recursively, so the runner needs read access to each repository.

### Inspect a database or cache

The generated App image leaves out database and cache clients. With production selected, `local` in a client command refers to the App container. Add `--print` to see the client invocation without opening a shell. GoForj may ask you to confirm the target before running the App command.

```sh
forj db --method local --print
forj cache --method local --print
```

Use the command for your configured driver. An in-memory cache has no external client. For Redis or an external database, use a trusted client that can reach the private endpoint and supply credentials separately. For SQLite, inspect a consistent backup with `sqlite3`.

For the generated PostgreSQL service, run the following on the Docker host. Replace `shop-production` with the Compose project shown by `forj deploy:status`. Check that the lookup returns one container.

```sh
db=$(docker ps -q --filter label=com.docker.compose.project=shop-production \
  --filter label=com.docker.compose.service=database_app)
docker exec -it "$db" psql -U app -d app
```

For the generated MariaDB service, use `docker exec -it "$db" mariadb -u app -p app` and enter the password at the prompt.

## Inspect and recover a deployment

Run status from any checkout of the Project. It compares live Docker state with release history stored on the host.

```sh
forj deploy:status
forj deploy:status --json
forj deploy:status --logs
```

Check service state and health, live release identity, route status, and rollback availability. `--logs` includes the last 20 lines per container. Logs can contain private data. JSON output cannot be combined with `--logs`.

In JSON, `current` identifies the last completed release. A healthy App may still serve that release after a failed update. Check `pending.operation`, `pending.release` and `pending.recovery` whenever `pending` is present. An unfinished first deploy returns JSON with `live_state: "unfinished"`, an empty current ID and no service observations, then exits unsuccessfully. Use `forj use production ps -a` and `forj use production logs --tail 30` before retrying.

If the connection dropped after a release started serving, `forj deploy` checks the services and any HTTPS route before building. When it can verify the pending release, it saves that release to history and exits with a nonzero status. Check `forj deploy:status`. Run `forj deploy` again only if you still want to ship the current checkout.

If status shows a different live release or a mix of builds, run `forj use production ps -a`. Wait for any active deployment to finish. Compare the live and recorded release IDs and check who owns the containers and the `forj-deploy-state-<compose-project>` volume. GoForj refuses to replace a release it cannot identify. If only services are missing and the remaining builds match, follow the `up` command in status.

A healthy container can run the wrong executable if someone moves its Docker image tag. GoForj checks the generated image against the saved build. If status reports `unverified` and suggests `up`, run the suggested command and check status again. The live release ID should match the saved release. An override that supplies its own Dockerfile controls that image's contents.

In the JSON report, `"route_state": "connected"` means the proxy and the running App share a Docker network. It does not verify public DNS or the response from your App. If you see `wrong-port`, the proxy points to a different port than the live release declares. Run `forj deploy:status` without `--json` and follow the recovery command for that target.

The host pulls a pinned Alpine image for generated Apps and the helper that reads deployment state. Keep this image cached on hosts without registry access.

The host stores deployment settings, saved Compose inputs, release metadata, and recovery artifacts in a Docker volume named `forj-deploy-state-<compose-project>`. Keep this volume when you remove containers or replace a runner. App data volumes and the Ingress data volume remain separate and need their own backups. Release recovery requires the same Project and daemon, compatible production settings, and available release artifacts. The CLI checks the daemon identity before it uses saved history.

### Change one production setting

On first deployment, GoForj reads `deploy/<target>/.env` or generates settings on the host. Later deployments reuse the host copy. `--env-file` replaces the entire file. To preserve generated keys and database passwords, save the current settings outside the checkout.

```sh
forj deploy:settings --target production --out "$HOME/shop-settings"
cp "$HOME/shop-settings/.env" "$HOME/shop-settings/next.env"
```

Edit `next.env`. Keep the generated App keys and database passwords. The export shows a preview command for the original `.env`. To check your edited copy offline, use its path instead.

```sh
forj deploy --target production --env-file "$HOME/shop-settings/next.env" --dry-run
```

Check that nobody else has changed the host settings since your export. When you are ready to replace them, run the command from the preview.

```sh
forj deploy --target production --env-file "$HOME/shop-settings/next.env"
```

The output directory must be new. It contains plaintext credentials, the saved Compose override and its referenced files. Protect it like a password. Keep encrypted backups separate from the host. If you restore a managed database volume, supply its original password before deploying.

If the **first deploy** failed after saving settings on the host, `deploy:settings` labels the export as pending. Check the services and any migration logs before retrying. Follow the same steps to correct the file and preserve the generated keys and passwords. If an active release and a pending update both exist, finish recovery before exporting settings.

`APP_NAME` sets the display name. For an App named `admin`, set `ADMIN_APP_NAME` to give it a different name. You still run `forj admin about`.

Set `APP_SHUTDOWN_TIMEOUT` in the production settings before deploying. The default gives the App 30 seconds to drain work and 30 seconds to clean up resources. GoForj adds five seconds for the process to exit, so Docker waits up to 65 seconds. For example, `ADMIN_APP_SHUTDOWN_TIMEOUT=45s` gives `admin` up to 95 seconds. If a Compose override changes the timeout, set its `stop_grace_period` too. Rollback uses the saved policy.

When you omit `DB_SUPPORTED_DRIVERS`, GoForj infers each App's driver from its settings and components. Setting `DB_DRIVER` for the default App still lets a `reports` App use its own PostgreSQL component. Before deployment, GoForj checks that the generated App and its migration support the production driver.

To use a different database in production, set `DB_DRIVER` to `sqlite`, `postgres` or `mysql` in the production settings. The App and its migration use the same driver. For example, to develop with SQLite and deploy with PostgreSQL, include `postgres` in the Project's `DB_SUPPORTED_DRIVERS`, run `forj generate --db` and set `DB_DRIVER=postgres` in the production file. For `--revision` builds, commit the supported driver list in `.env.example`. GoForj checks the drivers available in that revision. Switching drivers does not transfer data.

### Connect an existing database

You can supply `DB_DRIVER=postgres` and a complete `DB_DSN` in the private settings file. Leave `DB_HOST` unset when you use a DSN. The App and its migration use the same external connection. GoForj skips the managed database for that App.

To make a named connection the default, set `DB_DEFAULT=reports`, `DB_REPORTS_DRIVER=postgres` and `DB_REPORTS_DSN`. Prefix those keys with `ADMIN_` to select the connection only for the `admin` App. Check `forj deploy --dry-run --env-file PATH` before deploying. The preview shows the driver and who manages the database. It omits the connection string.

For SQLite, GoForj stores the database in the App's persistent volume. Keep explicit `DB_DSN` or `DB_SQLITE_DATABASE` paths under `/data/` so migrations and the running App share one file.

A Project with `database_postgres` and no `docker` component expects an external database. For a **first deploy**, create a private settings file outside Git. Use an address the App container can reach. Replace the host, database and username below.

```sh
settings=$(mktemp -d "$HOME/shop-settings.XXXXXXXX")
cat > "$settings/.env.example" <<'ENV'
APP_KEY=
APP_DIAG_TOKEN=
API_JWT_SECRET_KEY=
DB_HOST=db.example.com
DB_PORT=5432
DB_DATABASE=shop
DB_USERNAME=shop
DB_PASSWORD=
ENV
(cd "$settings" && forj env:init && forj env:set DB_PASSWORD)
```

`env:init` creates fresh App secrets. Enter the database password at the hidden prompt. Add any other settings the App requires to `$settings/.env`. For a named App such as `admin`, use `ADMIN_DB_HOST`, `ADMIN_DB_PORT`, `ADMIN_DB_DATABASE`, `ADMIN_DB_USERNAME` and `ADMIN_DB_PASSWORD`. Prefix `DB_DRIVER` too if you override it. For MariaDB, use the `mysql` driver and the server's port, usually `3306`.

```sh
forj deploy --host deploy@shop.example.com --env-file "$settings/.env" --dry-run
forj deploy --host deploy@shop.example.com --env-file "$settings/.env"
```

GoForj skips the managed database for this connection. Later deploys reuse the host settings. To change an existing deployment, export its current settings before using `--env-file` again.

### Choose a recovery path

Check `rollback_available` and `rollback_reason`. For a compatible release, confirm that the previous code can handle queued jobs and current data. Restore it from the Docker host without rebuilding source.

```sh
forj deploy:rollback
```

GoForj checks the previous release's images on the host. For a generated stack without overrides, it reuses verified images and restores missing or mismatched ones from saved build inputs. A Compose override can require a full rebuild.

**A generated database App runs a migration service even for code-only updates.** Migration services block both automatic rollback and `forj deploy:rollback`. Choose a known-good commit compatible with the current schema. If the database needs repair, follow your database recovery plan first.

Set `GOOD_REVISION` to the compatible commit. Start from a clean checkout and verify the destination after switching commits. `--revision` checks that Git already has the requested commit checked out.

```sh
git switch --detach "$GOOD_REVISION"
forj use
forj deploy --target production --revision "$(git rev-parse HEAD)"
forj deploy:status --target production
```

If you press Ctrl+C or CI sends SIGTERM, let GoForj finish cleanup. After a confirmed failure, GoForj can restore the last compatible release. Recovery allows three minutes by default and more time for longer shutdown budgets. If Docker never confirms the outcome, GoForj keeps the lock. Check `forj deploy:status --target production` before retrying.

A migration can keep running after the CLI exits. GoForj blocks changes to that deployment until the migration finishes. During first-time setup, the CLI records the SSH host or named Docker context in `deploy.yaml` once the host saves the release for activation.

If a migration fails, the CLI reports the service and exit code. App logs stay out of the default deployment output. To inspect the default App's migration on production, run these commands even if the first deployment failed.

```sh
forj use production ps -a
forj use production logs --tail 30 migrate_app
```

Correct the failure and run `forj deploy --target production`. GoForj reruns the migration even when the App binary is unchanged. If the failed update created a managed database, the host keeps its password for the retry. Supply `--env-file` again for other changes to production settings. Automatic rollback stays disabled while a release with migrations is unfinished.

If deployment or rollback stops during HTTPS handoff, do not remove either App container. Run status and follow its retry command against the same target. GoForj keeps a temporary App available until it can verify readiness and route state. If rollback has completed and status reports only a stopped temporary container for removal, remove only that named container as directed.

An App command such as `forj migrate` can finish in the container after your terminal disconnects. Check its result before retrying. GoForj waits up to 30 seconds for the container to confirm that the command exited. If it cannot confirm the exit, the error names the container and the lock that GoForj kept.

### Check a retained deployment lock

Docker can finish a service or ingress change after the client disconnects. GoForj keeps the deployment lock when it loses confirmation of a write. Run `forj use production ps -a` and check the operation, creation time and any GitHub Actions run ID in the lock error. Verify the Docker host and the Compose project before inspecting the lock. For example, on the target host for `shop-production`, run these commands.

```sh
docker volume inspect --format '{{json .Labels}}' forj-deploy-lock-shop-production
docker ps -a --filter label=com.docker.compose.project=shop-production
```

Check the CI run and ask other operators about active work. For an App command, inspect its process with `docker top <container-id> -eo pid,comm`. The lock's age cannot tell you whether the operation finished.

Only after confirming Docker has finished and the `dev.goforj.deploy.owner` label is unchanged, remove the specific `forj-deploy-lock-<compose-project>` volume named in the error. Keep the deployment state and App data volumes. Check status again and follow the recovery command for that target. If GoForj recovers a pending release, verify its ID before deploying again or rolling back.

If Docker cannot start the helper that reads state, check access to that daemon. When the pinned Alpine image is missing, use the `docker pull` command in the error on that same target. Registry access is required to fetch it.

### Replace a Docker host

1. Save the deployed settings and record live routing with `forj deploy:status --target production --json`. The export omits routes, databases, App volumes and Ingress state. Back those up separately. Stop writes before the final backup.
2. Keep the replacement isolated while you verify it. Restore App volumes and databases under the original Compose project and volume names, preserving labels and ownership. Restore `forj-ingress-data` only for a whole-host recovery. It holds all Projects' routes and private keys. Review each route before admitting traffic. The new daemon starts a new release history. Leave the old deployment state volume on its original daemon.
3. If the export contains `compose.override.yaml`, copy it and its referenced files into `deploy/production/`, preserving relative paths and executable permissions. Review any exposed ports. Never commit private files.
4. Run `forj use local`. Verify the replacement and update `deploy.yaml`. Remove obsolete domains and published ports. A fresh daemon has no record of withdrawals. For a private first deploy, remove `domain` from the shared target before using loopback.

```sh
forj deploy --target production --ingress loopback --publish none \
  --env-file "$HOME/shop-settings/.env"
forj use production
forj deploy:status
```

Verify a known row and App file. Restore the intended ingress mode, domain and full list of published ports explicitly. Verify HTTPS before retiring the original host. The [transition table](../designs/compose-deployment-transitions.md) links each recovery step to its regression tests.

## Route traffic

Set a DNS name in the target or pass `--domain` to route the default HTTP App through GoForj Ingress. Point the name at the host and allow inbound ports 80 and 443. New HTTPS hosts use GoForj Ingress. Existing hosts keep their managed proxy.

```sh
forj deploy --target production --domain shop.example.com
curl -fsS https://shop.example.com/-/ready
```

GoForj sets `APP_URL` on the default HTTP App to the managed HTTPS URL. Password reset links and OAuth callbacks follow the domain on the next deployment. For a separate frontend, set `APP_URL` in the target settings or Compose override. An explicit value takes precedence. Withdrawing a route leaves the running App's environment unchanged.

For an eligible HTTP-only default App, GoForj starts the replacement, checks readiness and switches HTTPS through GoForj Ingress before retiring the old container. A single generated HTTP App with a migration can use the same handoff. Keep schema changes compatible with both versions.

Check `forj deploy --dry-run` for handoff eligibility. The preview works offline, so the actual deploy checks the active route and any saved override on the host. **Any Compose override disables the handoff**, even one that only supplies `env_file`. Compose can stop the old container before the new one is ready. The CLI warns before replacement. Plan for an interruption with combined worker or scheduler roles, external proxies and raw ports.

Use `--ingress external` when an existing container proxy connects to the Project network. The App listens on its internal port, which deployment output reports. Use `--ingress loopback` for private host access. An existing managed domain stays public until you run `forj deploy:unroute`. This leaves the App running. If the command times out while requests are draining, rerun it after those requests finish, even if you plan to change the domain.

Publish raw TCP or UDP ports with one `--publish` flag per mapping. A named App in a mapping must fit Docker's 63-character DNS label limit. The public listener uses all IPv4 interfaces. The App owns authentication and encryption for these connections. Published HTTP ports do not use managed HTTPS. An explicit list replaces the target's saved mappings. Use `none` to clear them. If your override customizes `forj-ports`, remove that service from the override in the same deployment.

```sh
forj deploy --target production \
  --publish 9000:7000/tcp \
  --publish 9001:7000/udp
forj deploy --target production --publish none
```

Once the host has a saved port list, omitting `--publish` reuses it. For example, after publishing TCP and UDP, deploy with only `--publish 9000:7000/tcp` to close UDP. A later deployment from a checkout that still lists both protocols keeps UDP closed. To restore access, pass `--domain` for HTTPS or the complete `--publish` list for raw ports. The generated CI workflow passes `FORJ_DOMAIN` and `FORJ_PUBLISH` as explicit flags, so clear the corresponding variable before withdrawing a route.

Keep `deploy.yaml` up to date for new hosts and offline previews. Check the live routes with `forj deploy:status --target production`.

## Deploy from CI or signed webhooks

If a workflow named `CI` runs on pushes to `main`, deploy production after it succeeds.

```sh
forj deploy:ci --target production
```

GoForj checks the build workflow's push branch filters. Review and commit `deploy.yaml` and the generated workflow. At the repository root, production uses `.github/workflows/forj-deploy.yml`. Each other target gets a separate file. For example, to deploy staging after `Tests` succeeds on a push to `staging`, run the following command.

```sh
forj deploy:ci --target staging --workflow Tests --branch staging
```

Staging now has its own `.github/workflows/forj-deploy-staging.yml` and production stays enabled. A nested Project gets its own workflow and concurrency group per target. For example, deploying `services/shop` to production creates `.github/workflows/forj-deploy.services.shop.production.yml`.

For a new workflow, `--on push` deploys without waiting for a build and `--on release` deploys published releases.

To switch triggers, run `forj deploy:ci` with the same target and the new trigger. Follow the CLI's backup instructions for that target, rerun the command, then reapply your customizations and review the diff before committing. Regeneration updates the event, job condition and checked-out revision together.

If you rename a generated workflow, keep its deploy step `id` and `working-directory`. GoForj uses them to detect a second workflow for the same Project and target.

Without `--target`, GoForj uses the active target, the only shared target, or `production` for a new Project.

The workflow uses a trusted self-hosted runner labeled `forj-deploy`, checks out the selected revision, and serializes deployments per target. It invokes `forj deploy --target NAME --revision SHA --no-interaction --json`. The runner needs its own SSH access or the named Docker context. `FORJ_HOST` can supply a different SSH login for the same address. Edit `deploy.yaml` to change the destination. `FORJ_DOMAIN`, `FORJ_INGRESS` and `FORJ_PUBLISH` supply optional routing choices. The runner reads the release settings from the host and needs no copied `.env`.

### Run a signed webhook listener

For direct event delivery, use a dedicated clean clone on the production branch. Deploy the first release before starting the listener. Set `FORJ_WEBHOOK_SECRET` to a dedicated random secret of at least 32 bytes in the listener process environment. Configure GitHub with the same secret and forward HTTPS requests to the loopback listener. Preserve GitHub's request body and signature headers.

```sh
forj deploy:listen owner/shop --target production
```

The listener verifies `X-Hub-Signature-256` before it accepts events. It defaults to successful `CI` workflow runs on pushes to `main`. Use `--workflow` for a different build name or `--on push` to accept push events directly. The listener binds on loopback port 9417 by default and accepts `POST /deploy`. A `202` response means the revision was queued. Check listener output and `forj deploy:status` for the deployment result.

The listener fixes its destination at startup. If you omit `--target`, it uses the selection or the only shared target. A change to the SSH address, Docker context, daemon, Project name or Go module stops deployment. Review the change before restarting the listener. Do not use developer or runner shell variables for Compose override interpolation. Store required production values in the saved target settings, and keep transport credentials in the Docker or SSH client configuration.

The listener updates submodules to the commits pinned by the verified branch tip. If a dependency update fails, stop the listener and check the repository URLs and access in its dedicated clone. Run `git submodule sync --recursive`, then `git submodule update --init --recursive --checkout`. Check `git status` before restarting.

The listener reports delivery counts at startup and retries queue errors after 1, 2 and 4 seconds. Redelivery wakes a pending revision and skips completed ones. If a timeout, lost connection or missing migration result leaves a delivery **unconfirmed**, the listener keeps its record across restarts and skips redelivery. Check `forj deploy:status --target production` and verify the migration result before deciding whether to deploy manually.

On Windows, a power loss can interrupt queue updates even after the listener has acknowledged an event. Check release history before redelivery.

The listener runs in the foreground. GitHub Actions works without it. For a persistent listener, run one supervised process per checkout. Keep the checkout and its `_data/forj/hooks` queue across restarts.

On a systemd host, save this example as `/etc/systemd/system/shop-deploy.service`. Adjust the repository, paths and user. The service account needs a writable clone, Git and Docker access, the Project build tools and access to the target. Put `FORJ_WEBHOOK_SECRET` in the root-owned file `/etc/forj/shop-webhook.env` with mode `0600`.

```ini
[Unit]
Description=Shop deployment listener
Wants=network-online.target
After=network-online.target

[Service]
User=deploy
WorkingDirectory=/srv/shop
EnvironmentFile=/etc/forj/shop-webhook.env
Environment=PATH=/usr/local/go/bin:/usr/local/bin:/usr/bin:/bin
ExecStart=/usr/local/bin/forj deploy:listen owner/shop --target production
KillMode=mixed
TimeoutStopSec=6min
Restart=on-failure
RestartSec=10

[Install]
WantedBy=multi-user.target
```

On shutdown, `KillMode=mixed` signals the listener first. The six-minute grace period allows cleanup with the default App shutdown budget. Increase `TimeoutStopSec` for longer shutdowns. If the result of a change is still unknown, GoForj keeps the lock for inspection.

Enable the service, restart it while idle and check that the listener rejects an unsigned request with HTTP `401`. If startup fails, read `sudo journalctl -u shop-deploy -n 30`.

```sh
sudo systemctl daemon-reload
sudo systemctl enable --now shop-deploy
sudo systemctl restart shop-deploy
systemctl is-active shop-deploy
curl --retry 10 --retry-connrefused -sS -o /dev/null -w '%{http_code}\n' \
  -X POST http://127.0.0.1:9417/deploy
```

## Render a portable Compose bundle

Use `forj deploy:render` to build a portable Linux Compose directory without contacting Docker. Choose `amd64` or `arm64` for the target host. Transfer every listed file privately, including `.env`, the generated Compose files, binding, image directories, and files referenced by an override.

```sh
forj deploy:render --arch amd64
```

Run `forj deploy` from the copied directory to activate the bundle. Keep its target binding and production settings with the bundle. The portable bundle does not include a shared managed HTTPS network. To update managed HTTPS from source, run `forj deploy` from the Project root.

Confirm changes by typing the Compose project name shown at the prompt. In scripts, put the name before the command, as in `forj --confirm shop-production deploy`. Inspection commands such as `forj ps` and `forj about` need no confirmation.

The bundle checks for host-managed release history under the Project lock. If it finds any, use the source checkout for changes, for example `forj use production migrate`. Direct `docker compose` commands bypass these checks.

## Use a Compose override or custom binding

Put operator-owned Compose changes in `deploy/<target>/compose.override.yaml`. GoForj saves the override and any referenced local files on the host. A checkout without the override reuses that saved copy. To replace it, provide a complete override with its files. To clear it, deploy once with a zero-byte `compose.override.yaml`.

Keep credentials outside build contexts. GoForj saves `.dockerignore` and public assets under `.well-known/`. It skips other dotfiles, hidden directories and entries named `private`.

GoForj saves relative `env_file` and build inputs under the target directory. Keep build contexts in their own subdirectories. Runtime files must survive removal of the temporary build directory. Use named volumes for persistent data. For a settings file, create it on the Docker host first, then mount its absolute path read-only.

```yaml
services:
  app:
    volumes:
      - /srv/shop/settings.json:/etc/shop/settings.json:ro
```

If you replace the App image, include `/bin/sh`, `/bin/mv -fT`, `/usr/bin/head -c` and a writable `/dev/shm` or `/tmp`. GoForj uses these to confirm when an App command that can change data finishes. It checks the image before starting the command.

Managed deployments reject relative binds and service-level `configs` or `secrets` backed by files. If an earlier preview saved one, export the settings with `forj deploy:settings --target production --out "$HOME/shop-settings"` to a new directory outside Git. Replace the mount in the target override and redeploy. Keep the exported credentials private.

For `dockerfile_inline`, set `build.context` to a dedicated subdirectory. GoForj preserves executable scripts and readable assets for non-root images. Keep secrets outside build contexts. Saved overrides cannot use Compose `include`, symlinks or build inputs outside the target directory.

GoForj runs release Compose with the saved production `.env` and override snapshot. It does not inherit developer or CI shell variables for override interpolation. Put required values in the saved production settings file. If the settings or override changes while a deployment runs, GoForj stops and asks you to review the inputs and retry.

For a stack that already uses Compose files, create `deploy/<target>.yml` with a project name, one or more Compose files, optional environment file, and App-to-service bindings. Paths are relative to the directory where you run `forj`. Set `host` for SSH or omit it to use the active Docker context. Each bound service must run the App binary at the configured path.

```yaml
project: shop-qa
host: deploy@qa.example.com
files: [docker-compose.yml, compose.staging.yml]
env_file: staging.env
apps:
  app: {service: api, binary: /app}
  admin: {service: staff, binary: /admin}
```

Run `forj use qa` in the directory containing `deploy/qa.yml`, then use `forj ps` or `forj admin about`. This works without a GoForj source checkout. Run `forj use local` to clear the selection. For a single command, use `forj use qa deploy`. Custom bindings own their Compose lifecycle and do not use generated deployment history or migrations.

## Validate deployment behavior

The team acceptance script deploys two Projects to one daemon, updates one from CI and deletes the original checkouts. A fresh clone checks the live release and rolls it back. An independent webhook receiver and CI job publish and roll back another revision while the second Project stays online. It creates uniquely named disposable Docker resources and removes only resources bearing those fixture names. Review the script before running it, and provide a disposable Docker context or host through one of its documented variables.

```sh
FORJ_TEAM_CONTEXT=default bash scripts/test-deployment-team.sh
```

The [team acceptance script](../../scripts/test-deployment-team.sh) is the executable reference for this workflow. The script also accepts `FORJ_TEAM_HOST=user@host` in place of `FORJ_TEAM_CONTEXT`.

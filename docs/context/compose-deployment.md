# Compose deployment prototype

Deploy a Project with a web App, worker or scheduler from your checkout. You need the Project's build tools and the Docker CLI with the Compose plugin. To start a new Project, run these commands and choose a preset with an HTTP App in the wizard.

```sh
forj new shop
cd shop
forj deploy
```

The wizard suggests `example.com/shop` as the module path. Edit it to match your repository. On the first interactive deployment, enter an SSH destination such as `deploy@shop.example.com` or press Enter to use the active Docker context. For a default HTTP App, enter a domain for HTTPS or press Enter to keep the service private. On a supported fresh SSH host, review the Docker installation plan and confirm it to continue. Adding your login to the Docker group grants root-equivalent access.

Run `forj deploy` again to reuse the saved settings. An explicit destination or routing flag skips the questions. For scripts, `--no-interaction` uses the saved settings or the active Docker context. JSON output, revision checks, CI and redirected streams also skip the questions.

By default the build uses your working files, including uncommitted changes, and can refresh generated API or frontend files. To deploy the current Git commit from a clean checkout, use the following command. GoForj builds in a temporary worktree and checks your revision again before activation.

```sh
forj deploy --revision "$(git rev-parse HEAD)"
```

GoForj builds Linux binaries for the Docker host, creates `deploy/production/`, starts the stack and waits for readiness. Open the printed HTTP URL on the Docker host. Each web App gets a loopback port. Add a domain to enable shared HTTPS, or use your existing reverse proxy. Use unique Project names on a shared daemon because the normalized name determines the Compose project and its volumes.

To target a Docker host over SSH, run the following commands from your checkout.

```sh
forj deploy --host deploy@shop.example.com
forj --env production ps
forj --env production about
```

Run the printed `ssh -N` command in a separate terminal to open the private HTTP URLs on your workstation. Leave that terminal open while you use the Apps.

After a successful deploy, `deploy/production.yml` records the target for that checkout. Run `forj deploy` again to update it. The client keeps the Compose files and sends image build contexts to the daemon.

Back up `deploy/production/.env` privately. Before deploying the same stack from another checkout, restore the file at that path. It contains the App keys and database credentials. If the file is missing, GoForj stops when it finds a previous release, a generated bundle or existing Compose volumes for the Project. This also protects data left by `down`. For a separate stack, use a different Project name.

When you [restore a host](#restore-on-a-replacement-host), the backup tool may recreate volumes without Compose labels. Before generating credentials, `forj deploy` checks both the Project labels and the exact volume names in the generated stack. A backup named `shop-production_app-data-copy` does not match `shop-production_app-data`. Check custom volume names in your Compose override separately.

Refresh the backup whenever you add a managed database. If a password is missing or blank, GoForj checks the local bundle and release history before building. During deployment it also checks the host for the corresponding database volume. If the database already exists, restore the named key from your backup and rerun `forj deploy`. GoForj generates a password for a new database.

Use `--verbose` for Docker build and startup details. If a temporary App fails readiness, this also shows its last 20 log lines before removal. Review logs for sensitive data before sharing them.

## Preview a deployment

From the Project root, use the same flags you intend to deploy with. For example, preview a private deployment to an SSH host before building anything.

```sh
forj deploy --dry-run --host deploy@shop.example.com
```

Check the Compose project name, destination, App roles, databases, HTTP exposure and migration order. The preview reads local configuration, including any saved destination. It reports the presence of `deploy/production/compose.override.yaml`. Compose applies that file during deployment, so review it for changes to the generated plan.

The preview skips questions, builds, file creation and network access, even with `--provision`. To check Docker on the actual host, use `forj host:provision deploy@shop.example.com --dry-run`. Remove `--dry-run` from the deployment command when you are ready to deploy.

For CI, `forj deploy --dry-run --json` returns a plan with `dry_run` set to `true`. A successful `forj deploy --json` returns the target architecture, App roles and available Docker host addresses. Remote deployments with private HTTP ports also return a `tunnel` command. Both commands write a single JSON object to standard output and progress to standard error. Check the exit code before reading the report.

## Reuse an SSH connection

On a high-latency link, Docker can spend more time opening SSH connections than building the image. To reuse a connection for this host, add the following block to your workstation's `~/.ssh/config`. Replace the hostname with the one you pass to `--host`. Keep the control socket in a private directory.

```sshconfig
Host shop.example.com
    ControlMaster auto
    ControlPath ~/.ssh/forj-%C
    ControlPersist 30s
```

[Docker recommends connection reuse](https://docs.docker.com/engine/security/protect-access/#ssh-tips) for repeated CLI calls. [OpenSSH](https://man.openbsd.org/ssh_config#ControlPersist) closes this connection after 30 idle seconds. GoForj leaves your SSH configuration alone.

## Inspect production

Run `forj deploy:status` in the checkout used to deploy. The command verifies the saved Docker daemon, then reports containers, health and published ports. If an App is missing or stopped, use `forj --env production up` to start the stack. The report suggests logs only when a container still exists.

For GoForj Ingress, the report shows the upstream, TLS issuer and certificate expiry. If ingress is unavailable or still points at a temporary App, wait for any deployment in progress to finish. If the problem persists, run `forj deploy` from the checkout you want to serve. Starting the stack alone cannot restore a missing route.

For running web Apps, the report also shows the current loopback URLs and an SSH tunnel command for remote hosts. Run it again after a rollback or restart to find changed ports. Verify public DNS and connectivity separately.

```sh
forj deploy:status
forj deploy:status --json
forj deploy:status --logs
```

Release history shows the last two distinct releases recorded in this checkout. The short ID identifies the generated Compose manifest. A verified Git revision appears when deployment used `--revision`. Older records may lack a timestamp. Another checkout can deploy a new version independently, so check the live services as well.

JSON output omits logs. Read `services[].http_addresses` for current private HTTP addresses and `tunnel` for the SSH command when available. A successful status command means the inspection completed. Check service states and health to decide whether to send traffic. The separate `--logs` option prints the last 20 lines per container. Review them for secrets before sharing.

With a generated binding and release history, GoForj checks the Docker daemon ID before a repeat deployment to the same destination and before running `forj --env production` commands. If the daemon changed, check `docker context show`, `DOCKER_HOST`, `DOCKER_CONTEXT` and the saved SSH alias. Use a separate checkout for another host. Hand-written bindings and portable directories select their own destination.

The offline preview and deployment help show a named `DOCKER_CONTEXT` or identify a `DOCKER_HOST` override without printing its URL. If both variables are set, unset the one you do not intend to use and check `docker info`. An explicit SSH destination takes precedence over both.

Run `forj --env production --help` to see the stack commands and App names offline. Run `forj --env production app --help` to see commands from the running App. For an App with database migrations, `forj --env production migrate --dry-run` shows pending work.

## Deploy from GitHub Actions

Run `forj deploy:ci` once in your Project. It generates `.github/workflows/forj-deploy.yml` for review. By default, it waits for a successful push build named `CI` on `main`. It ignores pull requests, forks and unsuccessful builds. Choose one trigger when generating the file.

| Trigger | Command |
| --- | --- |
| After a successful workflow | `forj deploy:ci --workflow Tests --branch main` |
| Every push to a branch | `forj deploy:ci --on push --branch main` |
| Published GitHub release | `forj deploy:ci --on release` |

Use a trusted self-hosted runner labeled `forj-deploy` with this version of `forj`, the Project's build tools, Docker CLI, Compose and a working SSH login with a trusted host key. If Wire is missing, the CLI installs the pinned version in a temporary directory for the build. Keep the runner dedicated to trusted deployments. Prepare Docker on the target before enabling the workflow.

In the GitHub `production` environment, set `FORJ_HOST` to the SSH destination and optionally set `FORJ_DOMAIN`. Store the contents of your production `deploy/production/.env` as the `FORJ_PRODUCTION_ENV` secret. Use the existing production values when deploying to a running stack. The script removes its temporary environment file on exit.

To choose a Go HTTPS preview, set `FORJ_INGRESS` to `native` or `pooled` alongside `FORJ_DOMAIN`. Clear both variables when you withdraw the domain. For an external proxy, set `FORJ_INGRESS` to `external` and leave `FORJ_DOMAIN` unset.

For [TCP or UDP](#publish-tcp-and-udp-ports), set the `FORJ_PUBLISH` variable to the complete list, for example `9000:7000/tcp,9000:7000/udp`. Set it to `none` to withdraw those ports. A checkout with no publication settings stops if it finds an existing port proxy on the host.

For push and successful build triggers, the runner checks out the production branch and supplies the event commit as `forj deploy --revision SHA --json`. If a newer commit has reached that branch before checkout, the older event fails before Docker access. Published releases use the release commit directly. GoForj builds the selected commit in a temporary Git worktree so generated files stay out of the runner checkout. It checks the original checkout again before activation. Include all required source files in Git.

## Receive GitHub webhooks

Use a dedicated clone on a trusted machine that has the Project's build tools, Docker access and read access to `origin`. Check out the production branch and run `forj deploy --host deploy@shop.example.com --revision "$(git rev-parse HEAD)"` there once. Add `--domain shop.example.com` for managed HTTPS. The revision flag isolates generated files in a temporary worktree and keeps the listener checkout clean. The receiver fast-forwards that checkout and uses the same saved host, environment and domain for subsequent deployments. Keep development work in another clone.

Configure a dedicated random secret of at least 32 bytes as `FORJ_WEBHOOK_SECRET` in the receiver's process environment. Use the same secret for the GitHub webhook. Start the receiver in the Project root.

```sh
forj deploy:listen owner/repo
```

Forward an HTTPS endpoint to `http://127.0.0.1:9417/deploy` and configure GitHub to send JSON **Workflow runs** events. Preserve the request body and the `X-Hub-Signature-256` and `X-GitHub-Event` headers. See [GitHub webhook validation](https://docs.github.com/en/webhooks/using-webhooks/validating-webhook-deliveries). The default accepts completed, successful `CI` runs for pushes to `main` from the named repository. Set `--workflow` and `--branch` to match your build. For immediate deployment on each push, use `--on push` and subscribe to **Pushes** instead.

HTTP 202 means the revision was queued. Check the receiver's output for deployment results. Pending and completed revisions are recorded under `_data/forj/hooks/`. Duplicate and unrelated events return 204. An older revision is skipped when the remote branch has moved on. If a build fails, fix the problem and redeliver the event or push a correction. Use one trigger per deployment to avoid competing releases.

## Share HTTPS across Projects

Point your domain at the Docker host and allow incoming connections on ports 80 and 443. On a host where those ports are available, run the following from the first Project.

```sh
forj deploy --host deploy@shop.example.com --domain shop.example.com
```

On a fresh host, the CLI downloads the [GoForj Ingress release](https://github.com/goforj/ingress/releases/tag/v0.1.0) for the host architecture, verifies the pinned SHA-256 checksum and loads it through Docker. No registry login is required. The released `forj-ingress` container uses NGINX and connects to a dedicated network for this Project's default HTTP App. Protect the `forj-ingress-data` volume. It contains route configuration, certificate keys and ACME state.

To use the **native Go preview** on a fresh host, add `--ingress native` to the first deployment.

```sh
forj deploy --host deploy@shop.example.com --domain shop.example.com --ingress native
```

`native` uses Go's standard HTTP library. For pooled HTTP/1.1, use `--ingress pooled` instead. The pooled preview accepts GET, HEAD, POST, PUT, PATCH, DELETE and OPTIONS. Other HTTP/1.1 methods return 405. Check the [connection limits](https://github.com/goforj/ingress/blob/486fccaabb65c4ecd4469b97a4a3f2bd06413183/README.md#pooled-http11) before choosing it for a shared host.

The CLI verifies each [pinned Go module](https://github.com/goforj/ingress/commit/55c7aad1a7a5262a89da617bece790ca41415bf3) and builds the selected image on the Docker host. The first build needs network access to download the Go builder and dependencies. Run `forj deploy` to reuse the proxy on later deployments. Other Projects on the same host can use just `--domain`. If you request a different proxy, GoForj stops the deployment and leaves the current proxy running.

If you already have a trusted Go image on the Docker host, set `FORJ_INGRESS_IMAGE` to its name for the first deployment and omit `--ingress`. This overrides the verified build. The CLI checks the image label and starts the inspected image ID without pulling it. Leave the variable unset on later deployments. The verified `--ingress pooled` build requires this variable to be unset.

Both servers request and renew certificates using Let's Encrypt. Register only domains you control. Registration accepts the [Let's Encrypt subscriber agreement](https://letsencrypt.org/repository/).

After the App starts, `forj deploy` checks the certificate served by GoForj Ingress for up to eight seconds. When the check succeeds, `--json` includes the issuer and expiry in `certificate`. A healthy deployment can finish while the certificate is pending. Check again with `forj deploy:status`. The check runs inside the ingress container, so verify the public endpoint from a client that uses public DNS.

```sh
curl -fsS https://shop.example.com/-/ready
```

If the TLS handshake fails, check the domain’s DNS records and ports 80 and 443. On the Docker host, run `docker logs --tail 50 forj-ingress` to check certificate issuance and retries. Inspect the routes and the certificate served by the proxy with these commands.

```sh
docker exec forj-ingress ingress list
docker exec forj-ingress ingress status --domain shop.example.com
```

Existing GoForj Caddy containers named `forj-proxy` continue using their own routes and data. The CLI does not migrate existing certificate stores. Avoid running both managed proxies on the same host.

From another Project with a different name, select the same host and a different domain.

```sh
forj deploy --host deploy@shop.example.com --domain billing.example.com
```

Each checkout remembers its domain for `forj deploy`. GoForj rejects a name that another Project already uses. Additional Apps stay on their own loopback ports. Taking a stack down leaves the shared proxy and domain reservation in place. To use a proxy on the host, omit `--domain` and configure a stable loopback port in `compose.override.yaml`.

### Update an HTTP App under traffic

Run `forj deploy` from the source checkout. When GoForj Ingress already serves the domain, the CLI can start a temporary copy of the default HTTP App alongside the running one. It checks readiness, switches HTTPS to the temporary container and waits for requests on the previous upstream to finish. Compose then replaces the main service. Once that service is healthy, the CLI switches traffic back, waits for outstanding requests and removes the temporary container.

Allow enough memory for both processes. They share the App data volume. Native GoForj Ingress tracks active requests by domain. The CLI runs `ingress drain --domain` before retiring an upstream. The released image waits for NGINX workers to finish. Long requests and WebSockets can exceed the drain period. Loopback clients still connect directly to the Compose service.

The default App must run only HTTP. A single App with a generated migration service, including the API preset with SQLite, can use the same handoff. GoForj builds one image and runs its migrations while the current App serves traffic. The replacement starts only after the migration succeeds. Both versions must work with the updated schema. A failed deployment leaves any database changes in place. Automatic rollback stays disabled for releases with migrations.

Projects with multiple Apps and migrations, a default App that runs a worker or scheduler, or a `compose.override.yaml` file use the usual Compose replacement order. So do legacy Caddy hosts, external proxies and portable bundles. Expect a brief interruption when Compose replaces the App in these cases.

The temporary App uses a separate image tag. If it fails readiness, the current service keeps serving and the failed build stays off the service tag. For a compatible update, GoForj restores the previous generated Compose files.

If requests outlast the drain period, leave both containers running. Run `forj deploy:status` from the same checkout to see which App serves new requests. Once the old requests finish, retry the command that timed out.

| Interrupted operation | How to finish |
| --- | --- |
| Update | Run `forj deploy` again with the same settings. |
| Rollback | Run `forj deploy:rollback` again. It recognizes the temporary App for the saved release and can finish even if the current source fails to build. |

Rollback refuses to take over an update or a temporary App from a different release. If the route is unclear, inspect `docker exec forj-ingress ingress list` on the host before changing anything.

### Withdraw a public route

Run `forj deploy:unroute` in the source checkout that deployed the Project through GoForj Ingress. It checks the Docker daemon and Project ownership, withdraws HTTPS, disconnects the shared proxy from the Project's ingress network and clears the saved domain and Go proxy selection. The containers, certificate data, TCP and UDP ports and other Projects stay in place. Manage public DNS separately. Clear `FORJ_DOMAIN` and `FORJ_INGRESS` in CI. To close this Project's TCP and UDP ports as well, run `forj deploy --publish none`.

## Publish TCP and UDP ports

If your App speaks a protocol such as MQTT or a game protocol, use `--publish` to forward the raw traffic. The App must already listen on its container network interface. The following example sends TCP and UDP on host port 9000 to the default App on port 7000.

```sh
forj deploy --host deploy@game.example.com --publish 9000:7000/tcp --publish 9000:7000/udp
forj deploy:status
```

These ports listen on **all IPv4 interfaces** of the Docker host by default. The App handles authentication and encryption. A managed HTTPS domain protects only its HTTP traffic. Ingress checks TCP connectivity and resolves UDP destinations at startup. Verify packet delivery with your UDP client.

| Flag | Destination |
| --- | --- |
| `--publish 1883` | TCP port 1883 on the default App |
| `--publish 9000:7000/udp` | UDP port 7000 on the default App |
| `--publish 9000:game:7000/udp` | UDP port 7000 on the `game` App |
| `--publish none` | Remove this Project's TCP and UDP proxy and leave HTTPS alone |

Omit `--publish` to reuse the saved list on the next deploy from this checkout. Supplying any mappings replaces the whole list. To keep just UDP from the first example, run `forj deploy --publish 9000:7000/udp`. TCP ports 80, 443 and 18081 are reserved. Check the planned mappings offline with `forj deploy --dry-run` and the actual Docker bindings with `forj deploy:status`.

Without a Compose override, GoForj checks for other Docker containers using the requested host ports before building. If a port is taken, change the host side of the mapping. For example, `--publish 9001:7000/udp` keeps the App's port at 7000. Docker can still reject a binding at startup if a host process or a concurrent deployment takes the port.

GoForj builds a [pinned native Go ingress preview](https://github.com/goforj/ingress/commit/55c7aad1a7a5262a89da617bece790ca41415bf3) alongside the App. Keep BuildKit enabled for the port proxy image. Compose runs it as `forj-ports` on a private network with the selected Apps. It has no Docker socket, certificates or App environment file. Changes to the published set can interrupt that Project's raw connections. They leave the shared HTTPS proxy and other Projects running.

For a portable bundle, pass the full list to `forj deploy:render`. This command never copies a checkout's saved public ports into a new bundle automatically.

When a new bundle drops all TCP and UDP mappings, Compose can leave the previous `forj-ports` container running. Keep the same Project name and production `.env`, then choose one of these paths.

- **With the CLI**, run `forj deploy --publish none` in the **new** bundle. GoForj waits for the replacement to be ready before removing the old proxy and its network. If startup fails, the command leaves the proxy in place. Plain `forj up` and `forj deploy` stop and show the command if they find previous mappings.
- **With Docker Compose alone**, run `docker compose down` in the **old** bundle, then `docker compose up -d --build --wait` in the **new** one. This briefly stops the Project and keeps its named volumes. Leave out `--volumes`.

## Use an existing container proxy

Run `forj deploy --ingress external` to keep HTTP ports inside the Compose network. The command reports each App's internal port and remembers the setting for subsequent deployments. Connect the proxy to the Project's network and route to the service name and internal port, for example `app:3000`. Use a unique network alias when multiple Projects share a proxy. This mode leaves the environment, volumes and health checks unchanged. It does not start a managed proxy. For a portable bundle, use `forj deploy:render --ingress external`.

## Run with Docker Compose

To package without a Docker connection, choose the architecture of the Linux host. The default matches your build machine.

```sh
forj deploy:render --arch amd64
cd deploy/production
docker compose up -d --build --wait
```

For a separate host, transfer the entire directory privately, including `.env` and the image directories. Keep secrets out of version control. The offline `deploy:render` command cannot check the host's volumes. Restore the original `deploy/production/.env` before rendering an existing stack from a fresh checkout.

Each `image-*` directory holds a Dockerfile and a Linux executable. If either file is missing, rerun `forj deploy:render` with the same inputs. GoForj restores missing files when the build matches. If a file has changed, move that directory aside and retry.

If this checkout also manages HTTPS, the portable bundle leaves out the original host's ingress network. After a render, `forj --env production up` can restart the saved release with its network intact. The production `.env` and Compose override must still match. GoForj leaves the portable file untouched. Use `forj deploy` from the Project root to publish changes. When the two definitions differ, `forj --env production deploy` stops before rebuilding.

The generator preserves `.env` and reads `compose.override.yaml` on each render. Put custom ports, proxy configuration and other service overrides there. The generated stack uses named volumes for data and runs migrations before starting each database-backed App. It supports SQLite and Compose-managed PostgreSQL and MariaDB.

## Connect to an existing database

For PostgreSQL or MariaDB, set `DB_HOST`, `DB_PORT`, `DB_DATABASE`, `DB_USERNAME` and `DB_PASSWORD` in `deploy/production/.env` before deploying. Use an address reachable from the container. For the `admin` App, use `ADMIN_DB_HOST`, `ADMIN_DB_PORT` and the same prefix for the other three settings. A host setting selects the existing database for that App and removes its local database service from the generated definition. An incomplete connection stops deployment.

With a generated binding, `forj` uses the production file for database values referenced by the generated stack. This keeps an exported `ADMIN_DB_HOST` on your workstation from redirecting a migration. Your override file can still reference other shell variables. When running `docker compose` directly, unset conflicting variables first. [Compose gives shell values precedence during interpolation](https://docs.docker.com/compose/how-tos/environment-variables/variable-interpolation/).

Before deploying a schema change, check that the running version can use the new schema. Add columns first and remove obsolete columns in a later release. Back up the database before destructive changes.

With a generated binding, `forj deploy` builds all images and runs migration services in sequence before replacing Apps. A failed migration leaves the old App containers in place. Earlier database changes can still persist. Fix the migration and rerun the command. The final activation starts all selected runtime services together. Custom dependencies that require strict startup ordering need their own readiness checks and retries. Plain Compose and `forj up` use Compose dependency ordering and can replace containers before a migration finishes.

The App's migration service uses the same connection. Check that it points to the intended database before running `forj deploy`. Setting the connection does not transfer data from a previous database. If you use a separate Docker network, attach the migration service and App to that network through `compose.override.yaml`.

## Prepare a fresh host

For a new Debian 13 or Ubuntu 24.04 host on amd64 or arm64, first verify that you can connect through SSH with a trusted host key and noninteractive authentication. The client needs OpenSSH. The installation scripts ship in the `forj` binary.

```sh
forj host:provision deploy@shop.example.com --dry-run
```

To install Docker and deploy in one command using a root login, run the following from your Project.

```sh
forj deploy --host root@shop.example.com --provision
```

For a dedicated account with passwordless sudo, add `--grant-docker-access` to grant root-equivalent access through the Docker group. GoForj requires an explicit `--host` for provisioning. Subsequent deploys need only `forj deploy`.

The check reports the distribution, architecture and proposed installation. On Debian 13, a host with the distribution’s `docker-cli` package and no local runtime or Docker data can keep its client tools. GoForj installs the missing engine and any missing Buildx or Compose packages. If the login can already use Docker and Compose, the command reports that the host is ready. If it detects existing runtime files, missing Compose or an inaccessible daemon, resolve that installation separately.

For a dedicated deployment account with passwordless sudo, the following command installs Docker Engine, Buildx and Compose through the distribution's apt repositories. It enables Docker at boot and adds the SSH account to the Docker group. Membership gives the account root-equivalent access.

```sh
forj host:provision deploy@shop.example.com --grant-docker-access
```

For a root SSH login, use `forj host:provision root@shop.example.com`. Append a port to the destination for a nonstandard listener, for example `deploy@shop.example.com:2222`. GoForj verifies access in a fresh SSH session. Expect `Docker and Compose are ready`. Use `host:provision` on its own to prepare a server without deploying an App.

## Use existing Compose files

If you manage your own stack, create `deploy/production.yml` in the directory where you run `forj`. Give each deployment on the daemon a unique Compose project name. Paths in this file start at the working directory.

```yaml
project: shop-production
host: deploy@shop.example.com
files: [docker-compose.yml, compose.production.yml]
env_file: production.env
apps:
  app: {service: api, binary: /app}
  admin: {service: staff, binary: /admin}
```

In this example, the production Compose layer defines services named `api` and `staff`. Each service runs its App binary at the absolute path shown above. Configure a readiness health check for each service that should gate startup. Keep production credentials outside Git and the Docker build context.

Omit `host` to use the active Docker context. With `host`, Docker uses SSH to reach the remote daemon. The client reads Compose files and sends build contexts. Bind mount paths must exist on the daemon host. The CLI filters inherited `COMPOSE_*` settings and uses an empty interpolation file when `env_file` is absent. Shell variables still participate in Compose interpolation.

```sh
forj --env production deploy
forj --env production ps
forj --env production about --json
forj --env production admin route:list
```

Check the project and service names in `ps` and the environment in the JSON output. The CLI selects one running replica with a passing health check or no configured check. A missing replica fails the command. The CLI forwards arguments and the exit code and makes one execution attempt.

## Start development services

Run `forj up` in a source checkout to start the development Compose services selected by the Project. It skips other setup tasks, migrations and watchers. Use `forj dev` for the complete development session. Use `forj down` for configured development teardown.

In a production directory or with `forj --env production up`, the same command starts the deployed stack and waits for readiness.

## Run on the host

The generated directory already contains a binding. For a custom release directory, save the binding as `forj.deploy.yml` and omit `host` for local Docker. Its presence routes commands to the deployment before source discovery. Keep this file out of development checkouts.

Run `forj --help` in the bundle to see the available Apps and stack commands, even before starting Docker. Run `forj help logs` for log options. Once the default App is ready, `forj app --help` shows its commands.

```sh
forj up
forj about
forj app about
forj admin about
forj logs --tail 20
```

`up` runs Compose detached and waits for running or healthy services. `deploy` also requests a build. `start`, `stop`, `restart`, `logs`, and `ps` use Compose service names. `down` removes the stack and preserves named volumes. Use an explicit App prefix for App commands that share a lifecycle command name.

## Stop and restart an App

Use `forj --env production stop app` to send the stop signal. Generated Apps get 35 seconds to exit, which covers the default 30-second App shutdown timeout. Increase `stop_grace_period` in your override if you configure longer shutdown timeouts. Keep one replica of an App that owns a scheduler unless you provide coordination between replicas.

Run `forj --env production start app` to start the existing container. Compose can run its migration dependency again. Check `forj --env production ps` for readiness before running App commands. Use `forj --env production up` to wait for the whole stack.

## Coordinate deployments

Different Projects can deploy to the same host at the same time. If two first deployments both try to install GoForj Ingress, Docker reserves the shared name for one proxy. The other deployment checks its ownership, compatibility and health before adding a route. Choose the same proxy for both Projects when setting up a fresh host.

Source `forj deploy` and `forj deploy:rollback` commands use an empty Docker volume named `forj-deploy-lock-<project>` on the target daemon while activating a release. A concurrent deployment from another checkout exits with the lock name. Retry after the first command finishes. In a portable bundle, only `forj deploy --publish none` uses this lock. Plain Compose bypasses it.

If the client is killed or loses its connection, a lock can remain. Check running CI jobs, other operators and target containers first. Confirm the exact volume has the `dev.goforj.deploy.owner` label and no deployment is running. Only then remove that lock volume on the target daemon with `docker volume rm <lock-name>` and retry. Leave all data volumes intact.

## Restore on a replacement host

Use a fresh checkout of the deployed revision and keep the same Project name. The old checkout records the previous Docker daemon. A new deployment starts its own release history.

1. [Prepare Docker](#prepare-a-fresh-host) on the replacement host. Keep traffic and scheduled jobs on hold until you have restored the data.
2. Restore the original `deploy/production/.env` in the new checkout, along with any `compose.override.yaml`. Restore the app's files and databases from a consistent backup. For named volumes, keep their original names, ownership and permissions. A deployment can create an empty volume if the original is missing.
3. If you are replacing the entire GoForj Ingress host, restore `forj-ingress-data` before starting ingress. This volume holds routes, certificate keys and ACME state for **every** Project on that host. Keep the backup private. Do not overwrite a shared proxy when moving one app.

If you need a new certificate, point DNS at the replacement host and make ports 80 and 443 reachable before requesting it. For a host that previously used native Go Ingress, run these commands from the new checkout. Use the replacement SSH destination and the original domain.

```sh
forj deploy --host deploy@replacement.example.com --domain shop.example.com --ingress native
forj deploy:status
forj --env production about
```

Check the running release, a known record or file, and the certificate expiry. Repeat for each Project. Direct public traffic to the replacement host and check `curl -fsS https://shop.example.com/-/ready` from another machine.

## Recover a release

Run `forj deploy:status` from the checkout that deployed the App. When it lists a previous release, the rollback line shows the command or explains what prevents recovery. Without a Compose override, GoForj checks each saved Dockerfile and executable against the digest in its image directory name. If a file is missing or has changed, restore the directory named in the report from backup before retrying.

```sh
forj deploy:rollback
forj deploy:status
```

Source deployments save the two most recent distinct Compose definitions in `_data/forj/production-releases.json`. Keep the generated image directories in `deploy/production/`. Recovery rebuilds the previous binaries into containers from those directories. It uses the current production secrets. It never rewrites your source files.

For a managed HTTPS route, GoForj checks the previous App's compiled roles with `about --json`. If the saved build confirms an HTTP-only default App, rollback can use the [same temporary container flow](#update-an-http-app-under-traffic) as an update. An unknown role, an unavailable report or a Compose override keeps the usual replacement order, which can briefly interrupt traffic.

If Compose startup fails during `forj deploy`, GoForj tries to restore the last healthy definition and returns the original failure. The Docker daemon, Project, Apps, domain, production environment file and overrides must match. Both releases must be free of migration services. For database-backed releases, check schema compatibility and plan recovery separately. A container can be unavailable during replacement, and loopback ports can change. Run `forj deploy:status` to check the restored release, current ports, and SSH tunnel. Plain Compose and commands inside a portable directory do not manage release history.

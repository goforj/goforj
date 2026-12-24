# Compose deployment prototype

From a GoForj Project with a web App, worker or scheduler, run the following command against your active Docker context. You need the Project's build tools and Docker with the Compose plugin.

```sh
forj deploy
```

GoForj builds Linux binaries for the Docker host, creates `deploy/production/`, starts the stack and waits for readiness. Open the printed HTTP URL on the Docker host. Each web App gets a loopback port. Public routing and TLS require a separate proxy. Use unique Project names on a shared daemon because the normalized name determines the Compose project and its volumes.

To target a Docker host over SSH, run the following commands from your checkout.

```sh
forj deploy --host deploy@shop.example.com
forj --env production ps
forj --env production about
```

Run the printed `ssh -N` command in a separate terminal to open the private HTTP URLs on your workstation. Leave that terminal open while you use the Apps.

After a successful deploy, `deploy/production.yml` records the target for that checkout. Run `forj deploy` again to update it. Use `--verbose` to see Docker build and startup logs. The client keeps the Compose files and sends image build contexts to the daemon.

## Run with Docker Compose

To package without a Docker connection, choose the architecture of the Linux host. The default matches your build machine.

```sh
forj deploy:render --arch amd64
cd deploy/production
docker compose up -d --build --wait
```

For a separate host, transfer the entire directory privately, including `.env` and the image directories. Keep a backup of the production secrets. A new checkout creates new credentials. Restore the original `.env` before deploying to existing database volumes. Keep secrets out of version control.

The generator preserves `.env` and reads `compose.override.yaml` on each render. Put custom ports, proxy configuration and other service overrides there. The generated stack uses named volumes for data and runs migrations before starting each database-backed App. It supports SQLite and Compose-managed PostgreSQL and MariaDB. External database connections currently require a custom deployment.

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

The check reports the distribution, architecture and proposed installation on a fresh host. If the login can already use Docker and Compose, the command reports that the host is ready. If it detects existing runtime files, missing Compose or an inaccessible daemon, resolve that installation separately.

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

## Run on the host

The generated directory already contains a binding. For a custom release directory, save the binding as `forj.deploy.yml` and omit `host` for local Docker. Its presence routes commands to the deployment before source discovery. Keep this file out of development checkouts.

```sh
forj up
forj about
forj app about
forj admin about
forj logs --tail 20
```

`up` runs Compose detached and waits for running or healthy services. `deploy` also requests a build. `start`, `stop`, `restart`, `logs`, and `ps` use Compose service names. `down` removes the stack and preserves named volumes. Use an explicit App prefix for App commands that share a lifecycle command name.

Compose can replace a serving container before a new health check fails. This prototype provides no automatic rollback, cross-release migration locking or traffic switching.

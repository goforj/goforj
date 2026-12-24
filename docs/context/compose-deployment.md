# Compose deployment prototype

Use the same App commands against a Linux container from your workstation or the Docker host. This prototype requires Docker with the Compose plugin and an existing Compose definition for the App. The development catalog alone supplies infrastructure services.

## Prepare a fresh host

For a new Debian 13 or Ubuntu 24.04 host on amd64 or arm64, first verify that you can connect through SSH with a trusted host key and noninteractive authentication. The client needs OpenSSH. The installation scripts ship in the `forj` binary.

```sh
forj host:provision deploy@shop.example.com --dry-run
```

The check reports the distribution, architecture and proposed installation on a fresh host. If the login can already use Docker and Compose, the command reports that the host is ready. If it detects existing runtime files, missing Compose or an inaccessible daemon, resolve that installation separately.

For a dedicated deployment account with passwordless sudo, the following command installs Docker Engine, Buildx and Compose through the distribution's apt repositories. It enables Docker at boot and adds the SSH account to the Docker group. Membership gives the account root-equivalent access.

```sh
forj host:provision deploy@shop.example.com --grant-docker-access
```

For a root SSH login, use `forj host:provision root@shop.example.com`. Append a port to the destination for a nonstandard listener, for example `deploy@shop.example.com:2222`. GoForj verifies access in a fresh SSH session. Expect `Docker and Compose are ready`. Provisioning runs independently of the deployment binding.

## Select a deployment

Create `deploy/production.yml` in the directory where you run `forj`. Give each deployment on the daemon a unique Compose project name. Paths in this file start at the working directory.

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

In a dedicated release directory, save the binding as `forj.deploy.yml` and omit `host` for local Docker. Its presence routes commands to the deployment before source discovery. Keep this file out of development checkouts.

```sh
forj up
forj about
forj app about
forj admin about
forj logs --tail 20
```

`up` runs Compose detached and waits for running or healthy services. `deploy` also requests a build. `start`, `stop`, `restart`, `logs`, and `ps` use Compose service names. `down` removes the stack and preserves named volumes. Use an explicit App prefix for App commands that share a lifecycle command name.

Compose can replace a serving container before a new health check fails. This prototype provides no automatic rollback, migration coordination, or traffic switching.

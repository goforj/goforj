# Compose deployment prototype

Use the same App commands against a Linux container from your workstation or the Docker host. This prototype requires Docker with the Compose plugin and an existing Compose definition for the App. The development catalog alone supplies infrastructure services.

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

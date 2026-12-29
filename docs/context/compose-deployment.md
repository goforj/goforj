# Deploy with Docker Compose

Deploy a Project with a web App, worker or scheduler from your checkout. You need the Project's build tools and the Docker CLI with the Compose plugin. To start a new Project, run these commands and choose a preset with an HTTP App in the wizard.

```sh
forj new shop
cd shop
forj deploy
```

The wizard suggests `example.com/shop` as the module path. Edit it to match your repository. On the first interactive deployment, choose where to run the App and who can reach it.

| Prompt | Press Enter | Or enter |
| --- | --- | --- |
| SSH host | Use the Docker context shown in the prompt. | An SSH destination such as `deploy@shop.example.com`. |
| Public domain (default HTTP App only) | Keep HTTP private on the Docker host. | A hostname such as `shop.example.com` for managed HTTPS. |

On a supported SSH host, review the installation plan before you approve it. GoForj can [set up Docker](#prepare-a-fresh-host) or [add just the Compose plugin](#add-compose-to-a-running-docker-host). Adding your login to the Docker group grants root-equivalent access.

For private HTTP, start the printed SSH tunnel if needed, then open the link. A Web UI links to its homepage. For an API without a Web UI, look for `"status":"ready"` at `/-/ready`. For public HTTPS, run the printed `curl` command to verify access from outside the host.

Run `forj deploy` again to ship edits. To work with the running stack, open a console in your terminal.

```text
$ forj use production
[production] shop · deploy@shop.example.com > ps
[production] shop · deploy@shop.example.com > about
[production] shop · deploy@shop.example.com > logs -f
```

In the console, `ps` shows service status and ports. Use `ps -a` to include stopped containers. To follow one service, type `logs -f`, a space and the first letters of its name. Press Tab to complete the name. Press Ctrl+C to stop following logs.

Type `help` for service controls and App names. Use `app about` for the default App or `admin about` for an App named `admin`. Type `exit` or press Ctrl+D to return to your shell. Other terminals keep their own context.

App commands run inside the selected container. The default image omits SQL clients and `redis-cli`. Use `db --method local --print` to preview the client command without installing it. The cache shell requires a Redis-backed store.

The console asks before changing services. Pressing Enter cancels. For `down` or an unfamiliar App command, type the full Compose project name shown at confirmation, such as `shop-production`. Commands such as `ps`, `route:list` and `migrate --dry-run` run directly.

For a single command or a script, include the command after the target. This form runs without the console's confirmation prompts.

| From the Project root | What happens |
| --- | --- |
| `forj deploy --dry-run` | Preview services, migrations and routing offline. |
| `forj deploy` | Build the source and deploy it to the selected host. |
| `forj use` | List deployment targets, Compose projects and hosts without connecting. |
| `forj deploy:status` | Compare the live services with this checkout's release history. |
| `forj use production about` | Run `about` in the default App. |
| `forj use production admin about` | Run the same command in an App named `admin`. |
| `forj use production logs -f admin` | Follow that service's logs. |

An explicit target or routing flag skips the questions. In scripts, `--no-interaction` uses the saved settings or the active Docker context. CI, `--json`, `--revision` and redirected input or standard error also skip questions. With `forj deploy | tee deploy.log`, the prompts still appear on an interactive terminal.

By default the build uses your working files, including uncommitted changes, and can refresh generated API or frontend files. To deploy the current Git commit from a clean checkout, use the following command. GoForj builds in a temporary worktree and checks your revision again before activation.

```sh
forj deploy --revision "$(git rev-parse HEAD)"
```

GoForj builds Linux binaries for the Docker host, generates production Compose in `deploy/production/` and starts the stack. Each web App gets a loopback port. Open the printed HTTP URL on the Docker host. Add a domain for shared HTTPS or use your existing reverse proxy. Use unique Project names on a shared daemon because the normalized name determines the Compose project and its volumes.

A generated HTTP App reports `ready` after its health check passes. A worker or scheduler without a health check reports `running`. With a Compose override, GoForj leaves the checks to Compose and also reports `running`. Check the service logs to confirm it can process work.

To target a Docker host over SSH, run the following commands from your checkout.

```sh
forj deploy --host deploy@shop.example.com
forj use production ps
forj use production about
```

Run the printed `ssh -N` command in a separate terminal to open the private HTTP URLs on your workstation. Leave that terminal open while you use the Apps.

If the local port is busy, SSH exits. Change only the first port after `-L`. For example, `-L 127.0.0.1:8080:127.0.0.1:41000` lets you open `http://127.0.0.1:8080/-/ready` while the App stays on port 41000 on the Docker host.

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

Check the destination, services, databases, HTTP exposure and migration order. The preview identifies saved settings, shows local defaults such as an in-memory cache and lists CLI-only Apps it will skip. A Project needs at least one HTTP, worker or scheduler role.

The last line shows the command to run when the plan looks right. In this example, it reads `forj deploy --host deploy@shop.example.com`. Once GoForj saves the destination, you can deploy changes with `forj deploy`.

GoForj uses the Project configuration to generate production Compose. To carry a custom development service into production, add it to `deploy/production/compose.override.yaml` or [use existing Compose files](#use-existing-compose-files). The preview flags the override for review. Compose applies it during deployment.

If you rename an App, remove it or leave it with only a CLI, its old container can still run jobs. GoForj stops the deployment when it finds such an active App. Check the listed containers on the Docker host. If the change is intentional, run the printed `docker stop` command there and retry. This preserves the containers and their data. For an older deployment without build labels, use the original checkout to identify the Apps before switching to CI.

When switching SSH hosts, choose the new host's routing explicitly. Use `--domain shop.example.com` for HTTPS or `--ingress loopback` for private HTTP. Supply any port mappings again or use `--publish none`. On the same host, `--ingress loopback` keeps a saved public route. Use [`forj deploy:unroute`](#withdraw-a-public-route) to withdraw it.

The preview skips questions, builds, file creation and network access, even with `--provision`. To check Docker on the actual host, use `forj host:provision deploy@shop.example.com --dry-run`. Remove `--dry-run` from the deployment command when you are ready to deploy.

For CI, `forj deploy --dry-run --json` returns a plan with `dry_run` set to `true`. A successful `forj deploy --json` reports the release ID, target architecture, App roles, readiness and available HTTP addresses. With managed HTTPS, check `proxy` for the engine and `route_state` for the Docker network check. Use `tunnel` to reach private HTTP ports over SSH. Both commands reserve standard output for a single JSON object and write progress to standard error. Check the exit code before reading the report.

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

Run `forj deploy:status` in the checkout used to deploy. It verifies the Docker daemon and reports services, health and ports. To start a stopped service, use `forj use production up admin` for a service named `admin`, or omit the name to start the stack. For restarting services, check the restart count and follow the suggested logs command.

For GoForj Ingress, read the route and TLS lines separately. A valid certificate can outlive a broken connection to the App. If ingress is disconnected, wait for any deployment in progress to finish. Run `forj deploy` in the intended checkout to reconnect it. If an interrupted rollback still has a verified temporary App, follow the rollback hint.

For running HTTP Apps, use the readiness links in `forj deploy:status`. The App's `about` command shows its address inside the container. For private HTTP over SSH, start the printed tunnel first. Check the report again after a restart because private ports can change. Verify public DNS and connectivity separately.

```sh
forj deploy:status
forj deploy:status --json
forj deploy:status --logs
```

The live ID comes from build labels on the App containers and any managed port proxy. The two release records belong to this checkout. A Git revision appears when the deployment used `--revision`. A new runner can deploy the same commit with its own release ID. Compare IDs before deciding which checkout can recover a release.

| JSON field | What to check |
| --- | --- |
| `live_release`, `current.id` | The observed build and the last release recorded here. |
| `live_state` | `current` or `different` when all expected services agree. `missing`, `incomplete`, `mixed` or `unverified` when Docker cannot identify one release. |
| `route_state` | `connected` means the proxy and a running App share the ingress network. `inactive` means the App is down. Check `disconnected`, `unavailable` and `unverified` before sending traffic. `handoff` means ingress points away from the main service. |
| `rollback_available`, `rollback_reason` | Whether this checkout can restore the previous release and what prevents it. |
| `services[]` | Inspect `state`, `health` and, when available, `restart_count` for each service. |

JSON output omits logs. Read `services[].http_addresses` for current private HTTP addresses and `tunnel` for the SSH command when available. A successful status command means the inspection completed. Check service states and health to decide whether to send traffic. The separate `--logs` option prints the last 20 lines per container. Review them for secrets before sharing.

With a generated binding and release history, GoForj checks the Docker daemon ID before a repeat deployment to the same destination and before running `forj use production` commands. If the daemon changed, check `docker context show`, `DOCKER_HOST`, `DOCKER_CONTEXT` and the saved SSH alias. Use a separate checkout for another host. Hand-written bindings and portable directories select their own destination.

The console keeps the Docker context it opened with. Running `docker context use` in another terminal leaves the console on its original target. To change targets, type `exit` and open a new console.

Use the checkout that shipped the current release to change services or run App commands that can change data. If another checkout deployed a new release, you can still inspect it with `ps`, `logs`, `about` or `route:list`. If `down` stopped partway through, you can retry it when the remaining services match your saved release.

You can still run `forj use production ps`, `logs` and App commands such as `about` while editing `deploy/production/.env` or `compose.override.yaml`. If either file differs from the saved release, GoForj finds containers by Project name. In that case, a misspelled service name can return an empty result. Run `ps` without a filter to see the service names.

The offline preview and deployment help show a named `DOCKER_CONTEXT` or identify a `DOCKER_HOST` override without printing its URL. If both variables are set, unset the one you do not intend to use and check `docker info`. An explicit SSH destination takes precedence over both.

Run `forj use production --help` to see the stack commands and App names offline. Run `forj use production app --help` to see commands from the running App. For help with a specific command in an App named `admin`, run `forj use production help admin about`. For an App with database migrations, `forj use production migrate --dry-run` shows pending work.

## Deploy from GitHub Actions

Run `forj deploy:ci` once in your Project. It looks for a push workflow named `CI` in `.github/workflows` and writes `.github/workflows/forj-deploy.yml` for review. By default the deploy job waits for a successful push build on `main`. Pull requests, forks and unsuccessful builds cannot trigger that job.

For a Project in a Git subdirectory, run the command there. GoForj creates the workflow at the repository root and runs the deployment step in the Project directory. Review the path before committing.

If your build has another name, use its exact `name` with `--workflow`. Check that branch patterns and path filters allow your production pushes. If no matching workflow exists, GoForj stops before writing the file. Choose `--on push` only if each push should deploy without waiting for a build.

GoForj preserves an existing deployment workflow. To update a workflow from an earlier preview, move the file outside `.github/workflows` and rerun the generator with the same options. Review the job queue, deployment step and your customizations before committing.

| Trigger | Command |
| --- | --- |
| After a successful workflow | `forj deploy:ci --workflow Tests --branch main` |
| Every push to a branch | `forj deploy:ci --on push --branch main` |
| Published GitHub release | `forj deploy:ci --on release` |

Use a trusted self-hosted runner labeled `forj-deploy` with this version of `forj`, the Project's build tools, Docker CLI, Compose and a working SSH login with a trusted host key. If Wire is missing, the CLI installs the pinned version in a temporary directory for the build. Keep the runner dedicated to trusted deployments. Prepare Docker on the target before enabling the workflow.

In the GitHub `production` environment, set `FORJ_HOST` to the SSH destination. For managed HTTPS, also set `FORJ_DOMAIN`. If the host already serves this Project under another domain, or the variable is missing, deployment stops before replacing the App. To change the hostname, withdraw the previous route explicitly.

Store the full contents of `deploy/production/.env` as the `FORJ_PRODUCTION_ENV` secret. For a new stack, run `forj deploy` once to create it. For an existing stack, use the original file from your backup. The generated Bash step removes its temporary file on success and failure. If you add a managed database, put its password in the secret before the next run. The CLI names any missing keys and stops before contacting the host. Restore the original password for an existing database.

To require a specific Go HTTPS engine, set `FORJ_INGRESS` to `native` or `pooled` alongside `FORJ_DOMAIN`. Clear both variables when you withdraw the domain. For an external proxy, set `FORJ_INGRESS` to `external` and leave `FORJ_DOMAIN` unset.

For [TCP or UDP](#publish-tcp-and-udp-ports), set the `FORJ_PUBLISH` variable to the complete list, for example `9000:7000/tcp,9000:7000/udp`. Set it to `none` to withdraw those ports. A checkout with no publication settings stops if it finds an existing port proxy on the host.

The generated workflow queues production deployments one at a time. For push and successful build triggers, the runner checks out the production branch and supplies the event commit as `forj deploy --revision SHA --json`. If a newer commit has reached that branch before checkout, the older event fails before Docker access. Published releases use the release commit directly. GoForj builds the selected commit in a temporary Git worktree so generated files stay out of the runner checkout. It checks the original checkout again before activation. Include all required source files in Git.

The workflow restores the production environment from GitHub. Release history and previous builds stay in the checkout that deployed them. A fresh checkout can restart unchanged Apps and has no earlier build to restore automatically if startup fails. To recover, redeploy a compatible commit with the original production settings. To keep release history between builds, use a dedicated checkout with the [webhook listener](#receive-github-webhooks).

## Receive GitHub webhooks

Use a dedicated clone on a trusted machine that has the Project's build tools, Docker access and read access to `origin`. Check out the production branch and run `forj deploy --host deploy@shop.example.com --revision "$(git rev-parse HEAD)"` there once. Add `--domain shop.example.com` for managed HTTPS. The revision flag isolates generated files in a temporary worktree and keeps the listener checkout clean. The receiver fast-forwards that checkout and uses the same saved host, environment and domain for subsequent deployments. Keep development work in another clone.

Configure a dedicated random secret of at least 32 bytes as `FORJ_WEBHOOK_SECRET` in the receiver's process environment. Use the same secret for the GitHub webhook. Start the receiver in the Project root.

```sh
forj deploy:listen owner/repo
```

Check the workflow and branch in the startup message. If your build is named `Tests`, restart with `forj deploy:listen owner/repo --workflow Tests`. A warning about a missing local workflow leaves the listener running with the original filters.

Forward an HTTPS endpoint to `http://127.0.0.1:9417/deploy` and configure GitHub to send JSON **Workflow runs** events. Preserve the request body and the `X-Hub-Signature-256` and `X-GitHub-Event` headers. See [GitHub webhook validation](https://docs.github.com/en/webhooks/using-webhooks/validating-webhook-deliveries). The default accepts completed, successful `CI` runs for pushes to `main` from the named repository. Set `--workflow` and `--branch` to match your build. For immediate deployment on each push, use `--on push` and subscribe to **Pushes** instead.

HTTP 202 means the revision was queued. Check the receiver's output for deployment results. Duplicate and unrelated events return 204. An older revision is skipped when the remote branch has moved on. If a build fails, fix the problem and redeliver the event or push a correction. Use one trigger per deployment to avoid competing releases.

The listener records deliveries under `_data/forj/hooks/`. On restart, it resumes pending work for the same repository, branch, trigger and workflow. If you switch from `--on push` to `--on success`, a queued push needs a matching successful workflow event before it can deploy.

## Share HTTPS across Projects

Point your domain at the Docker host and allow incoming connections on ports 80 and 443. On a host where those ports are available, run the following from the first Project.

```sh
forj deploy --host deploy@shop.example.com --domain shop.example.com
```

On a fresh host, `--domain` starts **native GoForj Ingress** on ports 80 and 443. The CLI verifies the [pinned source](https://github.com/goforj/ingress/commit/5e4b50079f418e4969d5f5e1b693a10bdd039f21) and builds the image on the Docker host. The first build needs network access for the Go builder and dependencies. Later deployments reuse the proxy. Protect the `forj-ingress-data` volume. It holds route configuration, certificate keys and ACME state for every Project on the host.

Only the default HTTP App joins this Project's dedicated ingress network. Other Projects can share HTTPS by supplying their own `--domain`. Go switches routes without restarting the listener. Active requests can finish on the original upstream.

| First deployment | What happens |
| --- | --- |
| `forj deploy --domain shop.example.com` | Use standard Go on a new host or reuse the installed managed proxy. |
| `forj deploy --domain shop.example.com --ingress native` | Require standard Go. Stop if the host uses another engine. |
| `forj deploy --domain shop.example.com --ingress pooled` | Require the pooled HTTP/1.1 preview. Stop if the host uses another engine. |

The pooled preview accepts GET, HEAD, POST, PUT, PATCH, DELETE and OPTIONS. Other HTTP/1.1 methods return 405. Check the [connection limits](https://github.com/goforj/ingress/blob/5e4b50079f418e4969d5f5e1b693a10bdd039f21/README.md#pooled-http11) before choosing it for a shared host.

**Existing hosts keep their proxy.** An NGINX v0.1.0 reload can interrupt requests to any App, including POSTs. [Move the shared proxy to native Go](https://github.com/goforj/ingress/blob/5e4b50079f418e4969d5f5e1b693a10bdd039f21/docs/migrate-nginx.md) during maintenance. Check the App's records before retrying an unanswered write.

If you already have a trusted Go image on the Docker host, set `FORJ_INGRESS_IMAGE` to its name for the first deployment and omit `--ingress`. This overrides the verified build. The CLI checks the image label and starts the inspected image ID without pulling it. Leave the variable unset on later deployments. The verified `--ingress pooled` build requires this variable to be unset.

Both Go images use CertMagic to request and renew Let's Encrypt certificates by default. Register only domains you control. Automatic issuance accepts the [Let's Encrypt subscriber agreement](https://letsencrypt.org/repository/).

**Most hosts need no TLS configuration.** For Cloudflare DNS validation, a specific challenge type or a certificate you already have, set [the host's HTTPS policy](https://github.com/goforj/ingress/blob/5e4b50079f418e4969d5f5e1b693a10bdd039f21/docs/https.md) before registering the domain. New managed Go proxies mount `/etc/forj` read-only from the Docker host. Only the proxy needs the keys. Keep them out of the Project and its production environment.

The host operator can edit `/etc/forj/ingress.yml` and run `docker kill --signal HUP forj-ingress` on that host. Check `docker logs --tail 20 forj-ingress` for the result. A rejected reload keeps the last working settings. Earlier Go previews require a [planned upgrade](https://github.com/goforj/ingress/blob/5e4b50079f418e4969d5f5e1b693a10bdd039f21/docs/migrate-nginx.md#update-an-existing-go-image) and new orders for managed certificates.

After the App starts, `forj deploy` checks the certificate served by GoForj Ingress for up to eight seconds. When the check succeeds, `--json` includes the issuer and expiry in `certificate`. A healthy deployment can finish while the certificate is pending. Check again with `forj deploy:status`. The check runs inside the ingress container, so verify the public endpoint from a client that uses public DNS.

```sh
curl -fsS https://shop.example.com/-/ready
```

If the TLS handshake fails, check the domain's DNS records and the ports required by your validation method. On the Docker host, run `docker logs --tail 50 forj-ingress` to check for configuration errors and retries. Inspect the routes and the certificate served by the proxy with these commands.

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

Allow enough memory for both processes. They share the App data volume. Native GoForj Ingress tracks active requests by domain. The CLI runs `ingress drain --domain` before retiring an upstream. On legacy NGINX hosts, the CLI waits for retiring workers to exit. Long requests and WebSockets can exceed the drain period. Loopback clients still connect directly to the Compose service.

The default App must run only HTTP. A single App with a generated migration service, including the API preset with SQLite, can use the same handoff. GoForj builds one image and runs its migrations while the current App serves traffic. The replacement starts only after the migration succeeds. Both versions must work with the updated schema. A failed deployment leaves any database changes in place. Automatic rollback stays disabled for releases with migrations.

Projects with multiple Apps and migrations, a default App that runs a worker or scheduler, or a `compose.override.yaml` file use the usual Compose replacement order. So do legacy Caddy hosts, external proxies and portable bundles. Expect a brief interruption when Compose replaces the App in these cases.

During a handoff, GoForj builds the replacement images together under temporary tags. If a build or the HTTP readiness check fails, the running release keeps its image tags and continues serving. After the traffic switch, GoForj gives Compose the same images it just built. If that step fails during a compatible update, GoForj tries to restore the exact images used by the previous containers. If it cannot verify or restore those images, it rebuilds from the saved release files. Run `forj deploy:status` before you retry.

If both recovery paths fail, keep the temporary App and any image references listed in the error. Resolve the reported problem and retry from the same checkout. A healthy HTTP endpoint alone cannot confirm that the other services recovered.

If requests outlast the drain period, leave both containers running. Run `forj deploy:status` from the same checkout to see which App serves new requests. Once the old requests finish, retry the command that timed out.

| Interrupted operation | How to finish |
| --- | --- |
| Update | Run `forj deploy` again with the same settings. |
| Rollback | Run `forj deploy:rollback` again. After the traffic switch, GoForj checks the restored services and starts any stopped ones before retiring the temporary App. |

If the previous release is running but GoForj could not save its history, fix the write error in `_data/forj/`. Run `forj deploy:status` from the same checkout. When it offers to finish the interrupted rollback, run `forj deploy:rollback` again. GoForj verifies the restored release before recording it.

If the CLI says rollback is complete and recorded but cleanup failed, run the displayed `docker rm` command on the saved host. Running `forj deploy:rollback` again would switch releases a second time.

Rollback refuses to take over an update or a temporary App from a different release. If the route is unclear, inspect `docker exec forj-ingress ingress list` on the host before changing anything.

### Withdraw a public route

Run `forj deploy:unroute` in the source checkout that deployed the Project through GoForj Ingress. GoForj verifies the live release and route, stops accepting new requests for the domain and clears the saved domain and proxy selection. It then waits for active requests to finish before disconnecting the proxy.

If the wait times out, leave the network connected and retry `forj deploy:unroute` before deploying privately. The retry only finishes cleanup. It refuses to remove a route registered in the meantime. Run `forj deploy:status` to check whether the proxy still needs to disconnect.

The containers, certificate data and other Projects stay in place. Manage public DNS separately. Clear `FORJ_DOMAIN` and `FORJ_INGRESS` in CI to prevent a later deployment from restoring HTTPS. Published TCP and UDP ports stay open. To close them all, run `forj deploy --publish none`.

## Publish TCP and UDP ports

If your App speaks a protocol such as MQTT or a game protocol, use `--publish` to forward the raw traffic. The App must already listen on its container network interface. The following example sends TCP and UDP on host port 9000 to the default App on port 7000.

```sh
forj deploy --host deploy@game.example.com --publish 9000:7000/tcp --publish 9000:7000/udp
forj deploy:status
```

These ports listen on **all IPv4 interfaces** of the Docker host by default. The App handles authentication and encryption. If the App listens for HTTP on port 3000, `--publish 9000:3000` exposes that HTTP endpoint without TLS on port 9000, even with a managed HTTPS domain. Use `--domain` alone for public HTTPS.

Ingress checks TCP connectivity and resolves UDP destinations at startup. Verify packet delivery with your UDP client.

| Flag | Destination |
| --- | --- |
| `--publish 1883` | TCP port 1883 on the default App |
| `--publish 9000:7000/udp` | UDP port 7000 on the default App |
| `--publish 9000:game:7000/udp` | UDP port 7000 on the `game` App |
| `--publish none` | Remove this Project's TCP and UDP proxy and leave HTTPS alone |

Omit `--publish` to reuse the saved list on the next deploy from this checkout. Supplying any mappings replaces the whole list. To keep just UDP from the first example, run `forj deploy --publish 9000:7000/udp`. TCP ports 80, 443 and 18081 are reserved. Check the planned mappings offline with `forj deploy --dry-run` and the actual Docker bindings with `forj deploy:status`.

Without a Compose override, GoForj checks for other Docker containers using the requested host ports before building. If a port is taken, change the host side of the mapping. For example, `--publish 9001:7000/udp` keeps the App's port at 7000. Docker can still reject a binding at startup if a host process or a concurrent deployment takes the port.

GoForj builds a [pinned native Go ingress preview](https://github.com/goforj/ingress/commit/5e4b50079f418e4969d5f5e1b693a10bdd039f21) alongside the App. Keep BuildKit enabled for the port proxy image. Compose runs it as `forj-ports` on a private network with the selected Apps. It has no Docker socket, certificates or App environment file. Changes to the published set can interrupt that Project's raw connections. They leave the shared HTTPS proxy and other Projects running.

For a portable bundle, pass the full list to `forj deploy:render`. This command never copies a checkout's saved public ports into a new bundle automatically.

When a new bundle drops all TCP and UDP mappings, Compose can leave the previous `forj-ports` container running. Keep the same Project name and production `.env`, then choose one of these paths.

- **With the CLI**, run `forj deploy --publish none` in the **new** bundle. GoForj waits for the replacement to be ready before removing the old proxy and its network. If startup fails, the command leaves the proxy in place. Plain `forj up` and `forj deploy` stop and show the command if they find previous mappings.
- **With Docker Compose alone**, run `docker compose down` in the **old** bundle, then `docker compose up -d --build --wait` in the **new** one. This briefly stops the Project and keeps its named volumes. Leave out `--volumes`.

## Use an existing container proxy

Run `forj deploy --ingress external` to keep HTTP ports inside the Compose network. The command reports each App's internal port and remembers the setting for subsequent deployments. Connect the proxy to the Project's network and route to the service name and internal port, for example `app:3000`. Use a unique network alias when multiple Projects share a proxy. This mode leaves the environment, volumes and health checks unchanged. It does not start a managed proxy. For a portable bundle, use `forj deploy:render --ingress external`.

## Run with Docker Compose

To package without a Docker connection, choose the architecture of the Linux host. The default matches your build machine. For an existing stack, restore the original `deploy/production/.env` before rendering.

```sh
forj deploy:render --arch amd64
```

Transfer the paths listed by `deploy:render` privately, including `.env`, `compose.yaml`, `forj.deploy.yml` and the listed `image-*` directories. Include the override and any files it references. Without an override, the command also lists builds outside this bundle and the two saved releases. It keeps those directories in place. Check other exports before removing anything.

On the host, run these commands inside the copied directory.

```sh
forj deploy
forj ps
```

When an offline render creates credentials, it adds a random volume identifier to a comment in the private file and to the corresponding Compose volume labels. Keep both files together. `forj deploy` and `forj up` check existing volumes before startup. If the identifiers differ, recover the original credentials and matching volume metadata.

If the host has only Docker Compose, you can run `docker compose up -d --build --wait` directly. This bypasses GoForj's host lock and volume checks. Verify the destination, files and volumes first.

Each `image-*` directory holds a Dockerfile and a Linux executable. If either file is missing, rerun `forj deploy:render` with the same inputs. GoForj restores missing files when the build matches. If a file has changed, move that directory aside and retry.

A portable render targets an independent host and leaves out the shared HTTPS network. In the original checkout, `forj use production up` can start the recorded release when its build, production settings and live state still match. The portable files stay intact. To ship source edits, run `forj deploy` from the Project root.

The generator preserves `.env` and reads `compose.override.yaml` on each render. Put custom ports, proxy configuration and other service overrides there. The generated stack uses named volumes for data and runs migrations before starting each database-backed App. It supports SQLite and Compose-managed PostgreSQL and MariaDB.

Before starting a managed PostgreSQL or MariaDB service on an existing volume, GoForj checks the data directory with a read-only mount and the database image from its catalog. If the data belongs to another engine or GoForj cannot identify it, deployment stops. To switch engines, migrate to a new database and verify the data first.

## Connect to an existing database

For PostgreSQL or MariaDB, set `DB_HOST`, `DB_PORT`, `DB_DATABASE`, `DB_USERNAME` and `DB_PASSWORD` in `deploy/production/.env` before deploying. Use an address reachable from the container. For the `admin` App, use `ADMIN_DB_HOST`, `ADMIN_DB_PORT` and the same prefix for the other three settings. A host setting selects the existing database for that App and removes its local database service from the generated definition. An incomplete connection stops deployment.

GoForj reads the production file for each App and its migration. This includes `DB_DSN`, named connections, and App settings such as `ADMIN_DB_DSN`. If `ADMIN_DB_HOST=${DB_SERVER}`, define `DB_SERVER` earlier in that file. An exported `DB_SERVER` on your workstation cannot redirect the migration. Your override file can still reference other shell variables.

Finish editing `.env` and `compose.override.yaml` before you deploy. If GoForj detects a change between steps, review the files and rerun `forj deploy`. When running `docker compose` directly, unset conflicting variables first. [Compose gives shell values precedence during interpolation](https://docs.docker.com/compose/how-tos/environment-variables/variable-interpolation/).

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

The check reports the distribution, architecture and proposed installation. On Debian 13, a host with the distribution's `docker-cli` package and no local runtime or Docker data can keep its client tools. GoForj installs the missing engine and any missing Buildx or Compose packages. If your login can already use Docker and Compose, the command reports that the host is ready. If the daemon is inaccessible or GoForj finds an incomplete runtime, fix that installation first.

For a dedicated deployment account with passwordless sudo, the following command installs Docker Engine, Buildx and Compose through the distribution's apt repositories. It enables Docker at boot and adds the SSH account to the Docker group. Membership gives the account root-equivalent access.

```sh
forj host:provision deploy@shop.example.com --grant-docker-access
```

For a root SSH login, use `forj host:provision root@shop.example.com`. Append a port to the destination for a nonstandard listener, for example `deploy@shop.example.com:2222`. GoForj verifies access in a fresh SSH session. Expect `Docker and Compose are ready`. Use `host:provision` on its own to prepare a server without deploying an App.

## Add Compose to a running Docker host

If your SSH login can use Docker but the Compose plugin is missing, the first interactive `forj deploy` offers to install just the plugin. Press Enter to cancel or type `y` to install it and continue deploying. GoForj leaves the running engine and Docker group membership alone.

To check the plan separately, run `forj host:provision deploy@shop.example.com --dry-run`. On Debian 13 and Ubuntu 24.04, GoForj selects the plugin that matches the apt package that owns the Docker CLI. To install it, use root or an account with passwordless sudo and omit `--dry-run`.

```sh
forj host:provision deploy@shop.example.com
```

GoForj verifies Docker and Compose in a new SSH session. If a plugin already exists but fails, the CLI comes from an unknown source, or apt requires other package changes, GoForj stops. Check `docker compose version` as the deployment user on the host and repair the installation before retrying.

## Use existing Compose files

To manage an existing stack, add `deploy/<target>.yml` in the directory where you run `forj`. The filename selects a target independently of `APP_ENV`. For example, `deploy/qa-eu.yml` and `deploy/qa-us.yml` can both run with `APP_ENV=staging`. Give each stack on a daemon its own Compose project name.

Save this example as `deploy/qa-eu.yml`. Paths start at the working directory. The source deployment command manages `deploy/production.yml` separately.

```yaml
project: shop-qa-eu
host: deploy@eu.example.com
files: [docker-compose.yml, compose.staging.yml]
env_file: staging.env
apps:
  app: {service: api, binary: /app}
  admin: {service: staff, binary: /admin}
```

In this example, the staging Compose layer defines services named `api` and `staff`. Each service runs its App binary at the absolute path shown above. Configure a readiness health check for each service that should gate startup. Keep production credentials outside Git and the Docker build context.

Omit `host` to use the active Docker context. With `host`, Docker uses SSH to reach the remote daemon. The client reads Compose files and sends build contexts. Bind mount paths must exist on the daemon host. The CLI filters inherited `COMPOSE_*` settings and uses an empty interpolation file when `env_file` is absent. Shell variables still participate in Compose interpolation.

```sh
forj use qa-eu deploy
forj use qa-eu ps
forj use qa-eu about --json
forj use qa-eu admin route:list
```

Check the project and service names in `ps` and the environment in the JSON output. The CLI selects one running replica with a passing health check or no configured check. A missing replica fails the command. The CLI forwards arguments and the exit code and makes one execution attempt.

## Start development services

Run `forj up` in a source checkout to start the development Compose services selected by the Project. It skips other setup tasks, migrations and watchers. Use `forj dev` for the complete development session. Use `forj down` for configured development teardown.

In a production directory or with `forj use production up`, the same command starts the deployed stack and waits for readiness.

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

`up` runs Compose detached and waits for running or healthy services. In a generated bundle, `up` and `up --build` stop if the host has a different release. To replace it, check the files in the new bundle and run `forj deploy` there. This builds the images and runs configured migrations before replacing Apps.

`start`, `stop`, `restart`, `logs`, and `ps` use Compose service names. `down` removes the stack and preserves named volumes. Use an explicit App prefix for App commands that share a lifecycle command name.

When the **App name** matches a command, put `--` before it. For an App named `logs`, run `forj -- logs about` in the bundle or `forj use production -- logs about` in the source checkout. Plain `forj logs` in the bundle still reads service logs. In a source checkout, `forj -- deploy --help` shows help for an App named `deploy`.

## Stop and restart an App

Use `forj use production stop app` to send the stop signal. Generated Apps get 35 seconds to exit, which covers the default 30-second App shutdown timeout. Increase `stop_grace_period` in your override if you configure longer shutdown timeouts. Keep one replica of an App that owns a scheduler unless you provide coordination between replicas.

Run `forj use production start app` to start the existing container. Compose can run its migration dependency again. Check `forj use production ps` for readiness before running App commands. Use `forj use production up` to wait for the whole stack.

## Coordinate deployments

Different Projects can deploy to the same host at the same time. If two first deployments both try to install GoForj Ingress, Docker reserves the shared name for one proxy. The other deployment checks its ownership, compatibility and health before adding a route. Choose the same proxy for both Projects when setting up a fresh host.

During activation, GoForj locks the Project on the target Docker daemon with an empty volume named `forj-deploy-lock-<project>`. This covers source deploys, rollbacks and route removal, plus `up`, `start`, `stop`, `restart` and `down` on generated bindings and copied bundles. A portable bundle also takes the lock for `forj deploy`. A concurrent deployment from another checkout exits with the lock name. Retry after the first command finishes. Plain Compose bypasses this lock.

If the client is killed or loses its connection, a lock can remain. Check running CI jobs, other operators and target containers first. Confirm the exact volume has the `dev.goforj.deploy.owner` label and no deployment is running. Only then remove that lock volume on the target daemon with `docker volume rm <lock-name>` and retry. Leave all data volumes intact.

## Restore on a replacement host

Use a fresh checkout of the deployed revision and keep the same Project name. The old checkout records the previous Docker daemon. A new deployment starts its own release history.

1. [Prepare Docker](#prepare-a-fresh-host) on the replacement host. Keep traffic and scheduled jobs on hold until you have restored the data.
2. Restore the original `deploy/production/.env` in the new checkout, along with any `compose.override.yaml`. Restore the App's files and databases from a consistent backup. Keep the names, ownership, permissions and labels of named volumes. If an offline render created your credentials, preserve the `dev.goforj.volume` label from the same backup as the data. GoForj checks it against the private file. A deployment can create an empty volume if the original is missing.
3. If you are replacing the entire GoForj Ingress host, restore `forj-ingress-data` and any host TLS settings, keys and token files under `/etc/forj` before starting ingress. This volume holds routes, certificate keys and ACME state for **every** Project on that host. Keep the backup private. Do not overwrite a shared proxy when moving one app.

If you need a new certificate, point DNS at the replacement host and make ports 80 and 443 reachable before requesting it. For a host that previously used native Go Ingress, run these commands from the new checkout. Use the replacement SSH destination and the original domain.

```sh
forj deploy --host deploy@replacement.example.com --domain shop.example.com --ingress native
forj deploy:status
forj use production about
```

Check the running release, a known record or file, and the certificate expiry. Repeat for each Project. Direct public traffic to the replacement host and check `curl -fsS https://shop.example.com/-/ready` from another machine.

## Recover a release

Run `forj deploy:status` from the checkout that deployed the App. When it lists a previous release, the rollback line shows the command or explains what prevents recovery. Without a Compose override, GoForj checks each saved Dockerfile and executable against the digest in its image directory name. If a file is missing or has changed, restore the directory named in the report from backup before retrying.

```sh
forj deploy:rollback
```

Check the restored release ID and open the printed readiness link. For private HTTP over SSH, use the new tunnel command if the port changed. If the address lookup fails, run `forj deploy:status`. A second rollback can switch you back to the release you just replaced.

Source deployments save the two most recent distinct Compose definitions in `_data/forj/production-releases.json`. Keep the generated image directories in `deploy/production/`. Recovery uses those binaries and the current production secrets. It leaves the source untouched. Fix or revert the source before deploying it again.

If another checkout deployed a newer release, GoForj refuses to roll it back from stale history. Older containers without build labels also lack enough evidence for a verified rollback. Use the checkout that deployed the live release. If the CI runner is gone, deploy a known compatible revision with the original production settings. This starts a new local history. A fresh runner cannot reconstruct missing rollback artifacts from the host.

For a managed HTTPS route, GoForj checks the previous App's compiled roles with `about --json`. If the saved build confirms an HTTP-only default App, rollback can use the [same temporary container flow](#update-an-http-app-under-traffic) as an update. An unknown role, an unavailable report or a Compose override keeps the usual replacement order, which can briefly interrupt traffic.

If Compose startup fails during `forj deploy`, GoForj tries to restore the last healthy definition and returns the original failure. The Docker daemon, Project, Apps, domain, production environment file and overrides must match. Both releases must be free of migration services. For database-backed releases, check schema compatibility and plan recovery separately. A container can be unavailable during replacement, and loopback ports can change. Run `forj deploy:status` to check the restored release, current ports, and SSH tunnel. Plain Compose and commands inside a portable directory do not manage release history.

# GoForj deployment goal

A developer with a working GoForj Project and SSH access to a supported Linux host runs `forj deploy` and gets a verified release. For a web app, print the working URL. For a private worker or scheduler, show the running role and how to check its work. The same release runs on a host the developer manages with ordinary Docker Compose.

The CLI registers the deployment commands in [the command list](../../internal/forj/root_cmd.go). [The deploy package](../../internal/deploy) owns planning, release history, routing and command dispatch for running Apps. Development and production use the same [Compose templates](../../internal/compose/development.go) and [App and service descriptions](../../internal/descriptor/descriptor.go).

## Independent deployments and recovery

Developer A deploys a Project. CI updates it from an independent clone. Delete both checkouts and their local configuration. Developer B clones the repository, selects production, inspects the running App and restores the first release. The other Project on the host must stay online. Only Git, the CLI and authorized access to the host pass between operators.

The original Compose prototype at `21f8aa99` cannot pass this test. It saves release history in the checkout and requires a copy of the original production environment. The prototype results below establish a baseline for the existing features.

- [ ] Keep the deployment state, production settings and rollback artifacts on the Docker host. Check daemon identity, concurrent activation and interrupted writes.
- [ ] Share named targets through a minimal `deploy.yaml`. Keep the active selection private to each user and Project.
- [ ] Run source commands locally and route runtime commands to the selected target. Remove the custom console. Confirm destructive operations and refuse missing or changed destinations.
- [ ] Verify the independent checkout test on the lab host. Run the CI and webhook paths without copying release files between operators.
- [ ] Verify multiple Projects behind one ingress, portable Compose, migrations, private services and TCP and UDP publishing.
- [ ] Record independent reviews of correctness, safety, performance and the developer workflow. Resolve findings and repeat the affected checks.
- [ ] Update CLI help, Atlas, guides, examples and PR #453. Keep the PR open for the maintainer.

## Measure the developer experience

- Start with a clean checkout. Count commands, prompts, manual edits, external prerequisites and recovery steps. Record the transcript with secrets removed. Repeat after every change to the default workflow.
- After `forj new`, require one deployment command and zero hand-written infrastructure files. Ask once for missing information such as destination, routing and credentials. Infer Apps, roles and resources from the Project. Offer provisioning for a fresh host and show privileged changes before applying them. Reuse an existing Docker installation.
- Show the selected Project, environment, host and planned changes. Keep advanced choices available on demand. Explain failures with the precise corrective command. Resume after interruption without duplicating work.
- Repeat with one command and zero prompts. A no-change deploy keeps healthy services running. CI uses the same plan and returns actionable errors for missing inputs. Keep JSON output and exit codes usable by tools.
- Preserve the development workflow. On a bound host, use `forj up`, `forj ps`, `forj logs`, `forj about` and `forj admin about`. Explicit remote selection must reach the same deployed revision. An unavailable deployment must fail closed.

## Original Compose delivery checklist

The [prototype guide](../context/compose-deployment.md) describes current behavior. Keep this checklist current with commit references and reproducible evidence. Complete each item through its normal user entry point.

- [x] Establish local and SSH Compose execution, multi-App routing and isolated project names. Prototype commit `018cff76` used a hand-written production layer. Two deployments, scaled API, stopped service, failed build and persistent volume checks passed.
- [x] Provision fresh Docker hosts through embedded scripts. Commit `4ce6e4fb` passed disposable Debian 13 and Ubuntu 24.04 amd64 tests. Debian also ran two deployed Apps. Arm64 has build coverage only.
- [x] Generate portable production artifacts from Project selections. Start with `forj deploy:render`. Reuse shared Compose definitions, omit development ports and profiles by default, preserve owner overrides, and verify repeat rendering. Include image builds, embedded frontend assets, runtime roles, persistent storage, migration ownership, health checks and secret references. Run the output with plain Compose.
- [x] Integrate generation into first-run and repeat `forj deploy` and local `forj up`. Support existing resources and standalone, shared, external and private ingress. Verify domain conflicts, lab TLS issuance and renewal, and routing for two independent projects on one host. Keep private services isolated.
- [x] Prove release behavior under failure. Test concurrent deploys, stale revisions, interrupted transfers, bad builds, failed migrations, failed readiness, worker draining, scheduler ownership, reboot and rollback. Preserve data and the last healthy release. Explain incompatible schema changes before applying them.
- [x] Provide CI setup for push, successful build and release triggers. Deploy the tested revision or digest. Verify signed webhook handling, duplicate delivery, out-of-order events and failed CI. Keep the receiver optional.
- [x] Check that Ship can consume a GoForj-defined Compose release without changing the framework for Ship. The existing Ship executor ran both Apps. Ship product integration and Kubernetes implementation belong to later work.
- [x] Verify the documented path with fresh Projects, a full-featured multi-App Project and two unrelated Projects sharing a host. Record results, update framework guidance, Atlas and public documentation, and resolve release-blocking test failures.

### External checks

- [x] Verify public ACME issuance and trusted HTTPS through the released proxy and [native Go Ingress](#restore-a-native-https-host).
- [x] Verify [Let's Encrypt renewal under traffic](#public-certificate-renewal-under-traffic) with an accelerated timer. Confirm that the standard image reuses the renewed certificate.
- [ ] Observe the normal renewal schedule on a long-lived deployment. The accelerated test covered the renewal operation but skipped the wait of about 60 days.
- [x] Verify GitHub Actions deployment and direct signed push delivery to a dedicated webhook listener.

## Completion evidence

Command examples use the current CLI syntax. Results describe the revisions tested.

Keep the tested revision, operating system, command transcript, prompt count, observed endpoint or job result, recovery evidence and cleanup outcome for each scenario. Use disposable guests for host changes. Preserve CI runner accounts, caches, other workloads and user data. Record any unavailable external prerequisite as an open check. Close the goal only after the full user journeys pass.

### Production bundle, 1e556e94

- On macOS arm64 with a Linux Docker daemon, `forj deploy` took zero prompts for four generated Projects. Two HTTP Apps returned 200 from `/-/ready`. A SQLite Project with storage, jobs and scheduling started after migrations. A PostgreSQL Project reached readiness after fixing the internal database port. A Vue starter served its homepage and ran seven authentication migrations. `forj use production migrate --dry-run` reported zero pending. Removed the four stacks, test volumes and local service images.
- Built the two-App Project with `forj deploy:render --arch amd64`. In a disposable Debian 13 guest with Compose 2.26.1, `docker compose up -d --build --wait` started both services healthy. `forj about --json` and `forj admin about --json` reported production. `forj deploy` left both container IDs unchanged. Removed the stack, guest and staging directory.
- The integration tests for repeat Linux rendering and the full Vue multi-App build passed. Full production deployments are recorded below. Worker execution, scheduler ownership and failure recovery still need runtime checks.

### One-command provisioning

A second disposable Debian 13 amd64 guest started without Docker. From a macOS arm64 checkout, `forj deploy --host deployer@HOST:PORT --provision --grant-docker-access` installed Docker, verified a fresh non-root SSH session and started two healthy Apps with zero prompts. The lab SSH relay kept the guest private. Both `forj use production app about --json` and `forj use production admin about --json` reported production. Both forwarded readiness URLs returned HTTP 200. Plain `forj deploy` reused the destination without prompting and retained both container IDs. A deliberately broken App build exited with the source location, preserved both IDs and left `about` working. The guest, disks, ephemeral SSH key and staging directory were removed.

### Adding Compose to a running Docker host

On December 29, 2026, three disposable amd64 guests started with Docker and a running container. Debian 13 added `docker-compose`, Ubuntu 24.04 added `docker-compose-v2`, and Debian 13 with Docker CE added `docker-compose-plugin`. In each case the package list gained only the matching plugin. The Docker daemon PID, the container ID and start time, and the SSH user's groups stayed the same. Repeating `forj host:provision` reported that Docker and Compose were ready.

On Debian, pressing Enter at the first `forj deploy` confirmation canceled installation. Answering `yes` on the next run installed Compose and deployed the sample API. On Ubuntu, a broken plugin and a test package requiring an extra dependency both stopped provisioning. After removing the test package source, `forj deploy --host deploy@HOST --provision` installed the distribution plugin without a group grant. Both Apps returned `Hello, World!` from `/api/v1/hello`.

### Shared HTTPS

A disposable Debian 13 amd64 guest hosted two independent Projects. The first used `forj deploy --host USER@HOST --provision --grant-docker-access --domain proof.localhost`. The second used `forj deploy --host USER@HOST --domain ledger.localhost`. Both returned HTTP 200 at `/-/ready` with the guest's Caddy root as the trust anchor. Each ingress network contained only its default App and the proxy. The sibling admin App and SQLite migration service stayed off both networks. Stopping Ledger returned 502 there while Proof kept returning 200. Trying to deploy Ledger with Proof's domain failed and identified the owner. Restarting Caddy restored both HTTPS endpoints. Removed the guest, disks and SSH key. That test did not exercise public issuance or renewal.

### Release recovery

After the shared ingress change in `fbd579f9`, a two-App deployment on the local Linux arm64 daemon exercised two recovery paths. A deliberately failing health command caused `forj deploy` to exit nonzero, restore the prior generated definitions and return both services to healthy status. The admin container stayed up. The default App changed loopback ports during replacement. A subsequent healthy binary emitted a revision marker through `forj use production about --json`. After `forj deploy:rollback`, that marker disappeared and the environment remained production. Recovery currently excludes migrations, changed inputs and topology changes. It rebuilds from saved contexts and allows downtime.

### Automation output

Following release recovery commit `464f74ad`, a generated SQLite Project produced identical parseable reports with `forj deploy --json` and `forj deploy --json --verbose`. The reported loopback endpoint returned 200 and the HTTP, worker and scheduler roles matched startup logs. `forj use production queue:hello-test` produced ten greetings using the command's local queue processing. This leaves cross-process delivery and scheduler ownership to verify. Removed the test stack and volume.

### GitHub Actions and commit selection

After JSON support in `934aa4cb`, generated the default workflow with `forj deploy:ci` in a fresh two-App Git fixture. Ran the generated Bash step locally against a disposable Debian 13 amd64 guest, with a synthetic production environment. Both HTTP readiness probes returned 200. The report matched the checked-out commit. Replaying the first commit after advancing the branch failed before Docker access. Deploying the new commit and repeating it succeeded. The temporary environment file was removed. The guest, ephemeral SSH key and disks were removed. Tests check the push, successful push workflow and published release definitions, including rejection of pull-request build events. GitHub-hosted event delivery remains unverified.

### Optional webhook receiver

Following GitHub workflow commit `8c245436`, launched `forj deploy:listen lab/proof` twice in a dedicated two-App clone with a local Git origin, using synthetic signed GitHub workflow JSON. An invalid signature returned 401, a failed build returned 204, an older commit was ignored and the current successful commit fast-forwarded the clone. Both Apps reached readiness. Duplicate deliveries during the deployment and after restarting the listener returned 204. Repeated with a newer commit and removed the local stack and volumes. Public webhook delivery is still unverified.

### External ingress and consumer compatibility

GoForj owns the deployment contract. Ship is a downstream consumer. Keep framework behavior useful independently of Ship. A two-App fixture deployed with `forj deploy --ingress external` and then `forj deploy --json` kept both ports internal, reported 3000 and 3001, and routed `forj use production admin about` to production. Both Apps kept their original environment file contract.

A temporary compatibility test against Ship `76d1352` ran the unchanged GoForj Compose definition and both image contexts through the existing Compose executor with a synthetic environment file. Both Apps reported production. Ship's full-profile focused Docker test passed using its normal Go module cache after the temporary module cache failed to resolve existing dependencies. Removed the test worktree. This verifies the executor only. End-user Ship integration belongs downstream.

### Existing PostgreSQL

After external ingress commit `954bd50d`, deployed a PostgreSQL Project on Linux arm64 with a separately managed PostgreSQL 16 service. Only the migration and App services were in the generated stack. The external database contained the migrations table, the App returned 200 at `/-/ready` and `forj use production migrate --dry-run` found no pending migrations. After removing the stack, the external service still accepted connections. Removed the isolated database and test network.

### Development lifecycle

After the database work in `97bb89c2`, `forj up` from a generated PostgreSQL Project started the selected development service in an isolated Compose project. `forj down` removed the service and network. Verified redirected startup logs contain no terminal escapes and cleaned up the test volume. The development startup command skips unrelated setup tasks.

### Full Projects and migration failure

After development changes `e2893157` and `8d995e48`, created separate Vue and demo Projects with MariaDB, jobs, scheduler, mail, authentication, storage and observability. Added a second HTTP App with `forj make:app billing --components web-api` in each. On Linux arm64, one `forj deploy --json` per Project required zero prompts and zero manual infrastructure files. Four readiness endpoints and the Vue homepage returned HTTP 200. Both migration dry runs reported zero pending. The operations guide preview in the docs checkout at `f52da47` passed the site build.

Changing the Vue binary and forcing the migration entrypoint to exit 23 reproduced premature App replacement. After separating migrations from activation, the same failure preserved the App container ID and both readiness endpoints returned 200. A normal retry succeeded. Removing the containers and network with Compose and rerunning `forj deploy --json` retained the database volume and left zero pending migrations.

### Concurrent activation, shutdown and reboot

Following `301e9165`, two independent source checkouts targeted the same Linux arm64 Docker daemon. A 25-second migration held the first deployment open. The second refused to activate and the first finished and removed its lock. The same checks cover lock ownership changes and cancellation in the Docker fixture.

In the Vue Project, a test job took nine seconds and the scheduler emitted a timestamp and container hostname every second. The log showed five consecutive ticks from one owner, one active job at `forj use production stop app`, job completion and a clean exit. Retaining the completed migration container fixed a missing dependency during `start app`. The exit-23 test still preserved the old App. After restart, `about` failed while health was starting and succeeded once healthy. Removed the stack and its volumes.

A fresh Debian 13 amd64 guest ran a SQLite Project with HTTP, worker and scheduler roles using one `forj deploy --host deployer@HOST:PORT --provision --grant-docker-access --json` command and no prompts. After reboot the kernel boot ID changed, the original container returned to healthy and a test file survived on its data volume. Source `forj use production about --json` succeeded and `forj use production migrate --dry-run` reported zero pending changes.

### Interrupted upload and certificate renewal

On the rebooted guest, interrupted a changed binary transfer after 512 KiB by closing the lab SSH relay during Compose build. BuildKit reported an unexpected EOF while loading the build context. The running App stayed healthy, the data marker remained and the lock was gone. One `forj deploy --json` retry installed the changed binary. The revision marker appeared in `forj use production about --json` and the data marker survived. `forj deploy:rollback` refused the migration-backed history. In a separate clean two-App Git checkout, two deployments with the same `--revision` produced identical JSON reports. Removed the local stack and volumes.

Deployed with `--domain ledger.localhost` and verified HTTPS against Caddy's local root. Added a guest-only alias for the same route with a 45-second local certificate and a five-second renewal interval. Applying the interval by live reload let the test certificate expire. Starting the proxy with that interval renewed the certificate with 20 seconds remaining. The served serial changed and both trusted HTTPS probes returned 200. The short interval and alias were confined to the lab. Removed the guest, disks, ephemeral key and staging directory.

### Public HTTPS pilot

On December 24, 2026, deployed a two-App Project to a disposable Debian 13 guest. After private readiness passed, ran `forj deploy --domain deploy-test.goforj.dev --json`. Only the default App and Caddy joined the ingress network. The admin App stayed on loopback. Repeating `forj deploy --json` preserved both App container IDs and produced identical JSON.

Let’s Encrypt validated the domain. Two certificate downloads returned 404. After restarting the guest proxy, Caddy obtained a trusted certificate. HTTP redirected with 308. HTTPS returned 200 at `/-/ready` and `Hello, World!` at `/api/v1/hello`. The lab host resolved the name normally. The workstation resolver returned intermittent failures, so external curl checks also used the authoritative A record with `--resolve` and normal certificate validation. A second proxy restart preserved the certificate serial and both responses.

Removed the temporary DNS record, firewall exception, port forwarding, guest, disks, SSH key and guest workspace. Verified the public listeners closed.

### Shared ingress at scale

The [ingress comparison](compose-ingress.md) records 90 trials across 50 GoForj containers, certificate and restart checks, and Docker address pool capacity. Commit `43ecb455` raises the idle upstream pool on generated Caddy routes. Existing Projects apply it on their next managed deployment.

### GoForj Ingress v0.1.0

The [release workflow](https://github.com/goforj/ingress/actions/runs/51632214253) published Linux amd64 and arm64 images. Anonymous pulls from GHCR failed. The CLI at that revision downloaded the [public release archive](https://github.com/goforj/ingress/releases/tag/v0.1.0) and verified its pinned SHA-256 checksum. At the time, fresh hosts used NGINX and managed Caddy hosts kept their existing routes and certificate store. See [the new default](#native-go-on-fresh-https-hosts).

On December 24, 2026, provisioned a fresh Debian 13 amd64 guest from macOS arm64 and deployed a Project with two Apps. Added a public route with `forj deploy --domain deploy-test.goforj.dev`. Let’s Encrypt issued a trusted certificate. HTTP redirected with 308. HTTPS returned 200 at `/-/ready` and served `Hello, World!` at `/api/v1/hello`. Only the default App joined the proxy network.

A repeat deployment preserved both App containers, the proxy and the certificate. Restarting NGINX preserved the certificate serial. Running `forj deploy:unroute` removed the route and disconnected the proxy from the Project network. Private requests still succeeded. The next `forj deploy` stayed private. Removed the temporary DNS record, port forwarding, firewall rules, guest and staging directory. Verified the public listeners closed.

Isolated Docker tests on amd64 and arm64 covered two domains, conflicting ownership, proxy recreation and route withdrawal. An additional arm64 test sent client-supplied forwarding headers and verified the upstream received the actual peer address, public host, HTTPS scheme and port 443. A WebSocket client completed the upgrade and received a data frame through NGINX.

The private ACME authority did not issue a two-minute certificate during the test window. With a six-minute lifetime, the served expiry advanced from 17:28:13 UTC to 17:30:45 UTC without a restart or route update. The client verified HTTPS again with the lab root. This test used only the private issuer.

In a disposable container, hiding the NGINX PID file forced a reload failure when adding a second domain. The original route list and HTTPS response survived. Restoring the PID file and retrying brought both domains online.

A separate test gave two HTTP containers the same Docker alias and removed the first after checking the replacement. One of 100 HTTPS probes failed. The final 62 requests all reached the replacement. This test exercised Docker DNS in the released proxy. The MVP does not guarantee uninterrupted backend replacement.

### Guided first deploy and revision builds

On December 24, 2026, created a Project with `forj new myapp --no-global` in a terminal. Accepted the suggested module, chose the API preset and skipped agent setup. From the new directory, `forj deploy` asked for an SSH host and an optional domain. The SQLite migration exited successfully and the private App returned a ready response and `Hello, World!`.

A separate fresh HTTP Project exercised the installation prompt on Debian 13. Confirming the displayed package and Docker group changes installed Docker. The next bare `forj deploy` asked no questions and kept the same container and loopback address. A local arm64 deployment also passed readiness.

The generated workflow script initially failed on a clean Git commit because the build populated an OpenAPI placeholder and wrote index files. Revision builds now run in a temporary detached Git worktree. The original checkout still has to pass the revision check before activation. Running the generated script against the guest from two successive commits returned both expected revision IDs, removed the temporary production environment file and served the changed response.

A local sender delivered signed workflow completion events to the running `forj deploy:listen` process. A failed build returned 204, a successful build returned 202 and a duplicate returned 204. The receiver fetched a third commit from a local Git origin, fast-forwarded the dedicated clone and deployed it to the guest. The App served `Hello, webhook release!` and the other two Projects returned ready responses. This exercise used fixture events. The live push test below exercises delivery from GitHub.

### Hosted CI and HTTP replacement

A [GitHub push build](https://github.com/goforj/compose-deploy-smoke/actions/runs/51642468557) triggered a [successful deployment](https://github.com/goforj/compose-deploy-smoke/actions/runs/51642621350) on a standard Ubuntu runner. The fixture used the generated script, synthetic settings and loopback SSH. It deployed the exact build revision, checked readiness and the API response, and removed the stack. The signed listener ran separately from this workflow.

On a local arm64 Docker host, an isolated network joined GoForj Ingress v0.1.0, a private ACME authority and an HTTPS client. A generated HTTP App ran on its own Project network. Before the handoff, a normal replacement returned two 502s in 406 requests. With the temporary container, six clients opened separate TLS connections for each request. All 11,145 requests succeeded during one update. During a second update, a 16-second request finished on the outgoing release while 18,248 short requests succeeded across the switch.

A candidate that exited before readiness left the original container online for all 1,155 probes. Forcing the final route registration to fail kept the temporary App serving. All 8,525 requests during that test and 5,038 during the retry returned 200. The retry removed the temporary container. A repeat deployment preserved the main container ID. These results cover the managed HTTP path under the tested load.

### Live signed push and final deployment checks

On December 24, 2026, provisioned a disposable Debian 13 guest and deployed two independent Projects. One served public HTTPS through GoForj Ingress. The second ran privately and received updates from a dedicated checkout. A temporary forwarding rule on the HTTPS endpoint sent only `POST /deploy` to the loopback listener. An unsigned request returned 401.

GitHub delivered a signed [push to the test branch](https://github.com/goforj/compose-deploy-smoke/commit/06a3b8599ba2bb5eb34ce9db6931e2883a78a9fa). The listener returned 202, fast-forwarded the checkout and deployed that exact revision. The private API returned the new response. GitHub redelivery returned 204. The public App stayed ready. Removed the webhook and archived the public test repository.

The public App returned 308 over HTTP and 200 over HTTPS with a trusted Let's Encrypt certificate. A second release changed its API response. A deliberately failing candidate exited before readiness and the second release kept serving. Running `forj deploy:rollback` restored the original response and preserved the certificate serial. The status report showed the restored manifest as current, the second release as previous, the live upstream, service health and certificate expiry. Removing the route left both private Apps ready. Removed the temporary DNS record, firewall rules, forwarding, guest, disks, key and staging directory.

### Native GoForj Ingress on a shared Docker host

On December 24, 2026, generated two API Projects under a temporary directory. The Linux test node already had Docker. The first private deployment took one command after project creation, with no prompts or infrastructure edits. The printed address served `/-/ready`. The production `ps`, `logs`, `about`, and `app hello:world` commands reached the deployed App.

Built the pooled image from [GoForj Ingress 8e0f933](https://github.com/goforj/ingress/commit/8e0f933) on the node. A test layer supplied the private ACME directory and its root certificate. The first managed deployment used `FORJ_INGRESS_IMAGE`. The CLI started the proxy and published ports 80 and 443. A dedicated Docker network let the private authority resolve the two test hostnames. HTTP returned 308 and a client that trusted the lab root retrieved the App response over HTTPS.

Changed the response at `/api/v1/hello` and ran `forj deploy` without the image variable. A client opened a fresh verified TLS connection for each request. It received 400 responses from the first release and 304 from the second. All 704 returned HTTP 200. A repeat deployment preserved the App container ID and both release IDs. A candidate that exited before readiness left the second release healthy. The second Project reused the proxy and could not claim the first hostname.

Ran `forj deploy:rollback` and checked the restored release ID and original response over HTTPS. The SSH tunnel printed by `forj deploy:status` reached the correct App before and after its port changed. Stopping the second App left the first ready. Running `forj use production up` restored the second. Restarting the proxy preserved both routes and the first certificate's serial number. Withdrawing one route left its App accessible over SSH and the other Project reachable over HTTPS.

This run exercised the native proxy with a private authority. The public Let's Encrypt checks above used the released GoForj Ingress image.

### Preview, deployment and recovery from a broken checkout

On December 25, 2026, tested the deployment changes in `8769f9b8` from macOS arm64 against a Debian amd64 host with Docker 26.1.5 and Compose 2.26.1. The host already had Docker. The following commands use a sample SSH destination.

```sh
forj deploy --host deploy@server.example.com --provision --dry-run
forj host:provision deploy@server.example.com --dry-run
forj deploy --host deploy@server.example.com --provision --json
forj use production ps
forj use production about
forj use production app hello:world
forj use production route:list
```

The first command needed no Docker or SSH connection. The second inspected the host. The third took 39 seconds with no prompts or manual changes. The API returned `Hello, World!`. Three unchanged deployments kept the container and port. Their median time was 17.37 seconds. With OpenSSH connection sharing enabled for the test, the median of three more was 9.19 seconds. The CLI left the user's SSH settings alone.

Copied the bundle and Linux CLI to the host without source. The bundle's `forj --help`, `forj ps`, `forj about --json`, `forj app route:list --json`, logs, stop, up and down commands worked. A checkout bound to a different Docker daemon rejected both `forj use production ps` and a repeat `forj deploy`. An explicit SSH destination worked with conflicting development environment variables.

With a native GoForj Ingress test image and a private CA, clients made 5,120 verified HTTPS requests during a local update on the Debian host, a failed startup, `forj use production up`, and an update from macOS over SSH. All returned 200 with the expected release bodies. The rejected update preserved the serving container, image and descriptors. A separate local test exposed eight 502 responses during rollback. After the fix, three rollbacks served 3,500 successful requests, including two runs with broken source. The released v0.1.0 proxy also passed an update and rollback with 2,532 successful requests.

To repeat the HTTPS test on an isolated Docker daemon, load a trusted GoForj Ingress image and run the following from the framework checkout. The test creates a Project under `/tmp`, issues a private certificate, checks the response during replacement and rollback, withdraws the route, then removes its test resources. It publishes no host ports. It refuses to run alongside an existing managed proxy.

```sh
scripts/test-compose-deployment.sh ghcr.io/goforj/ingress:v0.1.0
```

To run the same test from your workstation, load the image on an isolated Linux Docker host and supply its SSH destination. The workstation needs the Project build tools, Docker CLI and Compose. The remote host needs Docker and SSH access.

```sh
scripts/test-compose-deployment.sh ghcr.io/goforj/ingress:v0.1.0 deploy@lab.example.com
```

The script times a second deployment of the same Git revision. It checks that the App container and production credentials stay unchanged, then disconnects the Project network and stops the test proxy to exercise recovery. The SSH run also checks that a saved destination wins over conflicting workstation settings.

### Clean CI checkout, database selection and missing build files

On December 25, 2026, repeated the following checks from macOS arm64 against local Linux containers.

- With `a5c455ce`, deployed a PostgreSQL Project that also ran a worker and scheduler. A conflicting shell setting did not override the generated database password. The migration exited successfully. Stopping and starting the App left the background roles running.
- A separate named `admin` App connected to an existing PostgreSQL 16 container on a private network. The shell supplied conflicting host, port, username, database and password values. Both the migration and the App used the production file. The override still resolved the network name from the shell. The two HTTP Apps were healthy. Both `forj use production admin migrate --dry-run` and the bundle's `forj admin migrate --dry-run` completed.
- A fresh deployment clone exposed a regression in the second revision check. The build created an image directory before its ignore rules were present. Commit `3c8e53de` creates the existing rules before staging the first image. The HTTPS test now clones a disposable Git repository, deploys the exact revision and checks for a clean worktree. With the fix, 452 verified requests succeeded on the native image built from [GoForj Ingress e263b5e](https://github.com/goforj/ingress/commit/e263b5e). Another 465 succeeded with the released v0.1.0 image.
- From a dedicated clone, ran `forj deploy --revision "$(git rev-parse HEAD)" --json` and `forj deploy:listen example/ci-probe`. A local Git origin and signed GitHub workflow fixtures exercised the default successful-build trigger. A failed build returned 204. A superseded success returned 202 and left the live release unchanged. The current success returned 202 and deployed the exact commit. Redelivery during the build and after restarting the listener returned 204. Rollback and redeployment restored the expected response and revision each time.
- In a separate private deployment without HTTPS, a startup failure returned exit status 1 and no JSON on stdout. The last healthy response returned after automatic recovery, with both release records unchanged. The complete failed attempt took 13.7 seconds.
- With `1c34d614`, the guided first deployment named the active Docker context. A repeat deployment asked no questions and preserved the container, port and release ID. Moving the previous image directory out of the bundle made both status and rollback identify the missing file. Rollback failed locally with Docker unavailable and left both descriptors intact. After the directory was restored, rollback served the previous release.

On the Debian 13 amd64 lab host, the same HTTPS test ran from `1c34d614` with Docker 26.1.5, Compose 2.26.1 and native GoForj Ingress `e263b5e`. It deployed the requested commit from a clean clone. All 374 HTTPS requests returned the expected body during the update, rejected replacement, `up` and rollback. Removing the route left the App running. After `down`, status suggested `up`. After restart it suggested logs.

Removed the test containers, volumes, networks and Project images. The signed events in this run used a local fixture. The earlier public GitHub delivery checks are recorded above.

### Nested Projects and production credentials

On December 25, 2026, tested `607326d8` on macOS arm64 and Debian 13 amd64. The Debian node ran Docker 26.1.5 and Compose 2.26.1.

- Put an older Project without the generated bundle ignore rules under `production apps/shop` in Git. The old revision check treated the generated bundle’s `.gitignore` as a local edit. With `b50111b8`, two local `forj deploy --revision "$(git rev-parse HEAD)" --json` runs returned identical reports. An uncommitted Compose override still blocked deployment. A dry run left the Git index byte-for-byte unchanged even after touching a tracked file.
- Deployed that Project from a Mac to the Debian host with `--host` and `--revision`. From a second clone with no production credentials, the deployment stopped before activation. After restoring `deploy/production/.env`, the retry preserved the release ID, healthy container ID and published port. Both `forj use production about --json` and the explicit `app about` form reported production. The SSH tunnel from status reached `/-/ready`.
- Before the change, a fresh controller could generate different credentials for existing data. After the change, removing the file from a known deployment blocked preview, render and deployment. A fresh clone with no history also stopped when only the Docker volume remained after `down`. Restoring the file was sufficient to deploy again.
- The HTTPS test now checks this second checkout after `down`. The Debian run verified 370 HTTPS responses using native ingress `e263b5e`. Local Linux containers on macOS verified 456 responses with that image and 519 with v0.1.0. All three runs rejected the second checkout and restarted the original stack.

Verified removal of the disposable Projects' resources and deployment locks. The CLI also built for Linux, macOS and Windows on amd64 and arm64.

### Managed restart after a portable render

On December 25, 2026, a managed deployment reproduced a loss of HTTPS after `forj deploy:render` followed by `forj use production up`. The App container was healthy, but the portable Compose definition had dropped the original host's ingress network.

With `87d41d7c`, the repeatable test rendered a bundle for an external proxy. The source checkout's `up` kept the healthy container and the original HTTPS response. After `down` and `up`, the recreated App served the same response. The portable Compose file remained byte-for-byte identical. An attempt to rebuild the different bundle stopped and directed the operator to `forj deploy` at the Project root.

The rest of the test verified 365 HTTPS responses on Debian 13 with Compose 2.26.1 and native ingress `e263b5e`. On macOS with Linux containers, the same sequence verified 436 responses with the native build and 448 with v0.1.0. All three runs removed their disposable stacks.

### Repeat HTTPS deployments over SSH

On December 25, 2026, a macOS arm64 workstation deployed one HTTP App to Debian 13 amd64 with Docker 26.1.5, Compose 2.26.1 and native ingress `e263b5e`. Each run timed `forj deploy --revision "$revision" --json` against the same healthy release. The test alternated which CLI ran first in each pair and checked the Git revision, container ID and HTTPS response after every deploy.

| SSH connections | CLI at `87d41d7c`, seconds | CLI at `6f3dbd81`, seconds | Median before and after |
| --- | --- | --- | --- |
| New connections | 29.315, 29.093, 29.011, 30.237 | 27.250, 27.550, 27.084, 27.523 | 29.20 s to 27.39 s |
| Connection reuse | 11.801, 11.614, 11.587, 11.491 | 12.203, 11.267, 11.284, 11.190 | 11.60 s to 11.28 s |

Every repeat deploy used 16 Docker CLI calls, down from 18. GoForj skipped `docker start` for an already running proxy and checked network ownership and membership together. One pair with reuse was slower. The workstation enabled reuse for the test without changing the user's SSH configuration.

### Restoring a disconnected route

Stopping the proxy after disconnecting its Project network exposed a delay in v0.1.0. NGINX served a valid certificate before it could resolve the App again. Three runs returned 502 immediately after deployment. With `d3f771a3`, all three returned 200 on the first request. During recovery the CLI checks `/-/ready` through the local HTTPS listener with the domain's certificate. Healthy repeat deploys skip that check.

On Debian, `103d8949` verified 366 HTTPS responses during updates and rollback with v0.1.0 and 360 with native ingress. Both runs also checked that a stopped App suggested `forj use production up` in the checkout and `forj up` in the bundle.

### Restoring a partial database backup

The original render generated a new password after a test removed only the managed database password from `deploy/production/.env`. PostgreSQL still required the original. With `103d8949`, preview, render and deployment reported the missing key and preserved the file.

Adding an `admin` App to the running Project created one new PostgreSQL password and left the first database running. After `down`, a fresh checkout with the older backup stopped before startup and named `FORJ_APP_ADMIN_DB_PASSWORD`. Restoring the current backup brought both Apps and both databases back healthy. Both migration commands worked, and all four volumes retained their original creation times.

### Workstation to Docker host

With the test at `4a67103b`, a macOS arm64 workstation deployed to Debian amd64 over SSH with native ingress `e263b5e`. A repeat deployment with SSH connection reuse took 11.22 seconds. It kept the healthy App container and left `deploy/production/.env` byte-for-byte unchanged. Building the pinned revision left no development `.env` in the checkout.

The test verified 1,029 HTTPS responses during replacement and recovery. An earlier SSH run with v0.1.0 verified 1,025. Both remote runs reached the saved deployment despite conflicting local Docker settings and restored HTTPS after disconnecting the Project network and stopping the proxy. A local Docker run with v0.1.0 verified 453 responses.

### Native HTTPS and published ports

With `9ba0ff47`, a fresh Project needed one command and no manual image build to select the native preview.

```sh
forj deploy --host deploy@shop.example.com --domain shop.example.com
```

The CLI verified [ingress 55c7aad](https://github.com/goforj/ingress/commit/55c7aad1a7a5262a89da617bece790ca41415bf3), built its native target and selected the resulting image by ID on Linux arm64 and Debian amd64 over SSH. A test adapter checked the bootstrap arguments and used an isolated network, private ACME directory and disposable storage in place of the public sockets and shared volume. Both deployments verified TLS and reused the proxy on the next `forj deploy`. These checks used a private issuer.

The HTTPS test at `8a37ecaf` verified 465 responses locally and 1,018 over SSH during replacement, failed startup and rollback. It then served the same App through HTTPS and a private TCP test listener. After `forj deploy:unroute`, the TCP listener still reached the App through `forj use production up`. The next `forj deploy --publish none` removed the listener and left the App running. A separate run with the released v0.1.0 proxy verified 482 HTTPS responses on arm64.

The [transport test](../../scripts/test-compose-ports.sh) starts a private Project, then publishes TCP and UDP on the same host port. It uses Compose's `!override` tag to bind only to loopback and Python 3 on the Docker host for the test client. The Debian run used Compose 2.26.1.

```sh
scripts/test-compose-ports.sh
scripts/test-compose-ports.sh deploy@lab.example.com
scripts/test-compose-ports.sh --soak-minutes 240 deploy@lab.example.com
```

Use `--soak-minutes` to keep testing after the planned proxy restart. Each second, the client opens a new TCP connection and checks a UDP reply. A second UDP sender reuses one source port every ten seconds, longer than the proxy's five-second idle timeout. The test checks each sender's sequence number and fails if either container restarts or changes during the soak.

Each host verified 50 TCP responses and 50 UDP replies across repeat deployment, restart and two rejected attempts to deploy without publication settings. One checkout had no history and the other had an earlier private release. The repeat kept the App, proxy and credentials unchanged. Removing the mappings left no transport container or network. The App still reported production through `forj use production app about`.

On both hosts, a second Project with a compile error tried to claim the same TCP and UDP ports. Each attempt reported the occupied port and Docker container before compilation. It left no deployment bundle, credentials or saved destination. The original Project kept both listeners. This check covers existing Docker bindings when the new Project has no Compose override. Docker resolves races and bindings held by other processes at startup.

### Simultaneous first deployments

Two independent Projects, Shop and Ledger, ran `forj deploy --domain <hostname> --ingress native --json` on a host without a managed proxy. The private ACME test adapter held both clients at `docker run` until each had verified its native image. Docker then arbitrated the name `forj-ingress`. At `cb082810` one command failed with a name conflict. A single immediate lookup could still miss the reserved container.

With bounded discovery retries, both commands succeeded on Linux arm64 and Debian amd64 over SSH. Each Project had a separate network, hostname and response body. The client verified ten HTTPS responses from each App against the private issuer. Running `forj deploy:unroute` for Shop left Ledger serving its own response. The tests in `internal/deploy/proxy_test.go` also exercise delayed visibility, cancellation, a conflicting owner and an incompatible proxy.

The same test passed with the released v0.1.0 image on Debian and with `--ingress pooled` on both architectures. The pooled test verified both Go modules at [55c7aad](https://github.com/goforj/ingress/commit/55c7aad1a7a5262a89da617bece790ca41415bf3). A repeat deployment kept the same proxy container. An attempt to switch to `native` failed while both Apps continued serving traffic.

### Historical pooled HTTP/1.1 and recovery

Before the single-image workflow, the HTTPS test accepted a pooled image and checked its HTTP/1.1 method limit before testing recovery. The current [HTTPS test](../../scripts/test-compose-deployment.sh) accepts one trusted GoForj Ingress image and uses a private issuer.

```sh
scripts/test-compose-deployment.sh forj-ingress:local
scripts/test-compose-deployment.sh forj-ingress:local deploy@lab.example.com
```

The client verified 435 HTTPS responses on Linux arm64 and 1,021 on Debian amd64 over SSH during replacement, failed startup and rollback. A repeat deployment kept the healthy App container. The test also restored a disconnected network and withdrew HTTPS while TCP stayed available. Passing the standard Go image to `--pooled` failed the method check as expected.

### Ports on a named App

A separate fixture deployed a web App alongside a scheduler App named `game`. The game listened on port 7000 for both TCP and UDP. Each host verified 60 binary TCP exchanges of 131,079 bytes with a client half-close and 60 UDP echoes. Only `game` and `forj-ports` joined the transport network.

The game kept answering when the web App stopped. `forj game about` selected the named App from the deployment directory and `forj use production game about` did the same from the source checkout. After `forj deploy --publish none`, the game still ran privately.

### Two Projects during replacement and rollback

At `53ed1947`, the [HTTPS test](../../scripts/test-compose-deployment.sh) checked Shop and Ledger at the same time. Each cell counts verified responses **per Project**. Across six runs, the clients verified 12,042 responses against the hostname, HTTP status and expected body. The client runs until recovery finishes, so higher counts can reflect longer deploys.

| Ingress image | Linux arm64 | Debian amd64 over SSH |
| --- | ---: | ---: |
| GoForj Ingress v0.1.0 | 983 | 1,115 |
| Standard Go preview | 815 | 1,172 |
| Pooled Go preview | 726 | 1,210 |

Each run used a private certificate authority. The test replaced Shop, rejected a candidate that failed readiness, rolled back and removed Shop's route. Ledger kept its original container and response. The first Debian attempt with v0.1.0 lost its SSH connection during the build. The table counts the completed run on a fresh connection.

### Image size and recovery

At `18573f5a`, the generated Dockerfile began setting permissions in a build stage. With the same executable on Debian amd64, the final image went from 57.3 MB to 32.8 MB, excluding build cache. The App ran as UID and GID 65532 with a read-only executable and writable data. The Dockerfile change can recreate the App once on the first update from an earlier preview.

On Linux arm64, the CLI from `53ed1947` updated a Project deployed with `9cff8ec8`. A repeat deploy kept the same container. Changing a saved build made `forj deploy:status` identify the directory to restore and blocked `forj deploy:rollback` before replacement. After restoring the directory, the new CLI rolled back to the earlier image and the older CLI returned to the new image. Both kept the executable digest, credentials and data marker.

### Switching standalone bundles

On macOS arm64, `forj deploy:render --arch amd64` built a portable directory without contacting Docker. Repeating the render with the same inputs restored a missing App Dockerfile and port proxy executable. On Debian 13 with Compose 2.26.1, `docker compose up -d --build --wait` started the transferred files without Go, the CLI or the source tree. A repeat kept the same containers. With the preview CLI available, `forj about --json` and `forj app about --json` matched the App's own report.

Starting a bundle without port mappings left the previous Compose proxy listening. In the new bundle, `forj up` and `forj deploy` now stop with a recovery command. A failed build left both listeners answering. After a successful `forj deploy --publish none`, neither protocol answered, the proxy network was gone and the data marker survived. A second run kept the healthy App. An unrelated service with the same Project label stayed running.

The Docker-only path also worked. Running `docker compose down` in the old directory removed both networks. Starting the new directory with `docker compose up -d --build --wait` restored the App with the original named volume.

On each architecture, the [TCP and UDP test](../../scripts/test-compose-ports.sh) verified 60 replies per protocol across publication, restart, two bundle changes and removal from the source checkout. A copied binding and a stale checkout both stopped before replacing a Project with active listeners. Cleanup removed the test containers, networks, volumes and Project images.

### Update the API preset under load

The API preset runs HTTP with SQLite. At `7cd30aa9`, its generated migration service made Compose stop the running App before the replacement was ready. An unchanged deploy kept the container. Changing only the greeting twice produced the following results through the standard Go ingress image. Each run sent 200 HTTPS requests per second, with one quarter over HTTP/2.

| Docker host | Requests per run | HTTP 502 before | HTTP 502 with handoff |
| --- | ---: | ---: | ---: |
| Linux arm64 | 20,000 | 249 | 0 |
| Debian amd64 over SSH | 36,000 | 398 | 0 |

These requests exercised the greeting route. A separate Debian run inserted 1,800 receipts while the App added a nullable column and changed releases twice. All 18,000 requests succeeded. The client verified each stored ID and payload before and after recreating the Compose stack. A PostgreSQL 16 run on arm64 also retained all 1,500 receipts. Some SQLite write requests exceeded the three-second client deadline on the arm64 development VM. Two writes also timed out in a direct test without ingress or deployments. The database calls took 3.06 and 3.61 seconds. Both rows survived a stack restart. Check a write by its request ID before retrying.

Use a disposable Docker host and a trusted GoForj Ingress image for the [HTTPS test](../../scripts/test-compose-deployment.sh).

```sh
scripts/test-compose-deployment.sh --sqlite forj-ingress:local
scripts/test-compose-deployment.sh --sqlite forj-ingress:local deploy@lab.example.com
```

The test rejects a migration and an App that exits before readiness. It runs `forj use production up` after each failure and checks that the original container still serves its response. Restoring the generated files leaves the database schema in place. Releases with migrations still require an explicit recovery plan.

### Restore a native HTTPS host

On December 26, 2026, two disposable Debian 13 amd64 guests started without Docker. The first command below deployed a generated HTTP Project at `a0964e09` from macOS arm64. The account had passwordless sudo. The public domain pointed to the lab host, which forwarded TCP ports 80 and 443 to the guest. The commands use example destinations.

```sh
forj deploy --host deploy@first.example.com --provision --grant-docker-access --domain shop.example.com --json
forj deploy:status
forj use production about
```

The first deployment took 68 seconds with no prompts or infrastructure edits. It installed Docker 26.1.5 and Compose 2.26.1, built native Ingress from the pinned Go module and obtained a trusted Let's Encrypt certificate. HTTP redirected with 308. An external client verified the certificate and readiness, then fetched the greeting over HTTP/1.1 and HTTP/2.

An unchanged deployment kept the app and proxy containers. During that deployment, an update and a rollback, a client opened a fresh TLS connection for each of 315 requests. All returned the expected greeting. The first release answered 192 requests and the second answered 123. Restarting the proxy preserved the leaf certificate.

The [replacement procedure](../context/compose-deployment.md#restore-on-a-replacement-host) used fresh checkouts on the client and a separate Docker daemon. After stopping both apps and ingress, the test saved the source revisions and encrypted backups of the production files and volumes off the guest. It then shut down the guest. The replacement host started with no images, containers or volumes. Its first ingress build lost the SSH connection. Repeating the deployment completed the restore. The release ID and leaf certificate matched the originals. Both apps and ingress became healthy again after reboot.

The test also restored a private SQLite volume by name without Compose labels. At `a0964e09`, the CLI generated new keys and started the app against the restored database when the checkout lacked `deploy/production/.env`. The corrected CLI stopped before writing the production file or changing containers. It also rejected a PostgreSQL 16 restore with a missing database password. Restoring the original credentials preserved 2,500 verified rows in each database. The PostgreSQL test used a separate volume on the replacement guest. The SQLite check included the host reboot.

The `--sqlite` variant of the [Compose test](../../scripts/test-compose-deployment.sh) checks both a volume created without Compose labels and a labeled volume left by `down`. It uses a private issuer and needs no public DNS.

### Switching between a checkout and CI

On December 26, 2026, the [Compose test](../../scripts/test-compose-deployment.sh) ran two Projects behind native GoForj Ingress at `55c7aad`. An SSH deployment to Linux amd64 verified 1,111 HTTPS responses per Project during updates and recovery. A local Linux arm64 run with SQLite verified 1,431 per Project. A private ACME issuer supplied the certificates. These runs exercised the Bash step from the generated Actions workflow in a fresh checkout, outside GitHub Actions.

Omitting `FORJ_DOMAIN` left the original App container and HTTPS responses intact. Disconnecting ingress from the Project network made status report the failed connection while the certificate remained valid. The SSH test interrupted the drain after each rollback switch in turn. Retrying finished both rollbacks without recreating the restored App.

After a second checkout deployed a third release, the original checkout detected the live release and refused rollback, startup and a scoped rebuild. A separate private deployment with two HTTP Apps verified the same refusals against unchanged container IDs and a distinct HTTP response. An intentional source deployment started fresh history in that checkout.

With SQLite, both the source and the copied bundle refused credentials from a new offline render against existing volumes, including a volume without Compose labels. Restoring the original production environment let the new checkout adopt the stack. A separate restore kept the original `dev.goforj.volume` identifier without Compose labels. Both the bundle and the source checkout started successfully.

On a local Linux arm64 daemon, an old checkout without release history replaced a newer private HTTP App when given `forj use production up --build`. The old HTTP response returned. After the fix, the [Compose test](../../scripts/test-compose-deployment.sh) checks that both the copied binding and the old bundle refuse that replacement. Replaying the commands preserved the newer container ID and response. An explicit `forj deploy` in the intended bundle still replaced the release.

A two-App deployment packaged an App named `deploy` and answered `forj use production -- deploy about --json`. After stopping and removing that App, deploying the remaining App prevented the old checkout from restarting the retired container. A separate fresh checkout with the original environment replaced an unchanged binary and had no earlier release for rollback. Repeating the same revision in that checkout preserved the container ID.

### Interrupted rollbacks and database recovery

On December 28, the [Compose test](../../scripts/test-compose-deployment.sh) exercised two Apps behind GoForj Ingress on the Linux amd64 SSH host. Rejecting a completed build left both original image tags and the running HTTP container unchanged. A second test rejected the HTTP image after GoForj had updated the `admin` image tag. GoForj restored the previous release. After the test removed the `admin` container, `forj use production up admin` recreated it with the original image ID.

In a separate rollback, the test stopped `admin` and the temporary HTTP App after the traffic switch. Retrying `forj deploy:rollback` restarted `admin` without replacing the healthy default App. Both restored containers kept their IDs. With `--sqlite`, the test also checked the database path inside the App and its migration while the workstation exported a conflicting path.

The [port test](../../scripts/test-compose-ports.sh) verified 60 TCP responses and 60 UDP replies on the same host port. It checked conflicts, restart, stale checkouts and removal from both a bundle and a source checkout. The private App remained accessible through `forj use production app about` after both listeners closed.

The December 26 SSH run on Linux amd64 checked 1,086 HTTPS responses per Project while Shop updated and rolled back alongside Ledger. The [Compose test](../../scripts/test-compose-deployment.sh) interrupted both traffic switches and stopped the temporary App before the client could save the restored release. A retry kept the restored container ID. A stale checkout could neither change the runner's services nor withdraw its route. After an interrupted route removal, the retry left Ledger and Shop's TCP port available.

On a local Linux arm64 daemon, a standalone rollback restored the first of two HTTP releases before a write error prevented the checkout from saving history. After restoring write access, the retry recorded the correct release and predecessor without replacing the container. A second checkout whose previous release matched the live App but whose generated files differed could still inspect the App. Its rollback failed without changing history, the running container or the HTTP response.

Run the [managed database test](../../internal/deploy/database_docker_test.go) with a local Docker daemon and Compose. It uses disposable Projects, a local initialization script and the catalog images.

```sh
go test -count=1 -tags 'integration docker' ./internal/deploy -run '^TestManagedDatabaseVolumes$'
```

The test delays PostgreSQL initialization so the socket opens before TCP is ready. It writes a row to each database, checks for an engine mismatch with and without containers, then restarts the original engine and reads the row. Both PostgreSQL and MariaDB passed on Linux arm64.

### Native Go on fresh HTTPS hosts

On December 26, 2026, the [managed HTTPS tests](https://github.com/goforj/ingress/blob/bbd36aa4d806740b4c77dd9607258bf5f55f6cdf/bench/observations/forj-deploy-856b4f73/report.md) reproduced four lost POST responses on NGINX v0.1.0. At `856b4f73`, a new `forj deploy --domain` built standard Go Ingress from verified source. The image ID matched the default Docker build. A lab adapter isolated the network, volume and certificate issuer. During a live upgrade, a rejected candidate and a rollback, all 1,055,000 requests returned the expected responses, including 206,800 POSTs. The client recorded no retries.

On the same host, the optional pooled build missed 27,883 of 681,000 requests under slow-upstream pressure. Matching the per-route connection limit to the listener's 2,048 connections eliminated misses in the follow-up trial. Both runs used the same two-CPU, 256 MiB limits.

The CLI preserves existing proxies and warns about NGINX route changes. A [maintenance cutover](https://github.com/goforj/ingress/blob/960870e5b029ff52b99b2363ebdc46239f46c971/docs/migrate-nginx.md) on Linux arm64 with a private issuer served both domains after migration and after rollback. Go obtained new certificates. NGINX retained its original certificate cache.

### Deployment console on macOS and Linux

On December 28, 2026, a macOS arm64 client built from the console changes on top of `efa687f1` deployed a generated HTTP App to the Debian amd64 lab node over SSH. The test used external routing and published no host ports.

```sh
forj deploy --host docker@HOST --ingress external --no-interaction --json
forj use
forj use production ps
forj use production about --json
forj use production
```

Inside the console, `ps` showed the healthy App. Both `about --json` and `app about --json` reported `production` despite a different local `APP_ENV`. The console also ran `forj route:list`. Ctrl+C stopped `logs -f app` and returned to the same prompt. Enter canceled a restart. Typing the target name instead of the Compose project name canceled `down`. After an approved restart the App became healthy again. After `exit`, plain `forj about --json` reported `local`.

Two independent local Compose projects, `qa-eu` and `qa-us`, both used `APP_ENV=staging`. The `about` command returned the expected region in each console. Both stacks were removed. On the SSH host, an approved `down` kept the App's named volume. After checking its ownership, the test removed the fixture volume and image and verified no fixture resources remained.

The PTY tests also ran three times on the Linux host. They cover changing a target during confirmation, rejecting queued answers, and leaving the console with Ctrl+D.

### Public certificate renewal under traffic

On December 29, 2026, the CLI at `bfaf4091` deployed an HTTP App to Debian 13 amd64 over SSH. The command `forj deploy --host USER@HOST --domain HOSTNAME --json` ran without prompts. A temporary DNS-only A record pointed directly to the host. Native GoForj Ingress at `9076d9128191` obtained a trusted Let's Encrypt certificate. HTTP returned 308 and preserved the path and query.

A test build reused the certificate volume. It shortened the wait for the first renewal to 45 seconds in the `autocert` scheduler. The host clock, public issuer and TLS checks stayed unchanged. All 520 requests returned the expected body. Of the 260 fresh TLS connections, 220 saw the original certificate and 40 saw its replacement. One connection carried the other 260 requests across renewal. Neither container restarted during the measurement.

The certificate serial number changed. In `forj deploy:status`, the expiry advanced from 23:51:26 to 23:55:28 UTC on March 28, 2027. Ingress scheduled the next renewal for about 60 days later.

The standard image loaded the renewed certificate on restart. A repeat `forj deploy` kept both containers and the renewed certificate. After `forj deploy:unroute`, Ingress refused TLS for that name and the App stayed healthy. The test removed the DNS record, containers, networks, volumes and temporary image.

### Host TLS policy and image recovery

The [CertMagic preview](https://github.com/goforj/ingress/commit/5e4b50079f418e4969d5f5e1b693a10bdd039f21) replaces the certificate manager used in the public renewal test above. Both Go images passed automatic HTTPS, forced HTTP-01 and TLS-ALPN-01, and certificate rotation against an isolated private CA. An invalid key left the last good certificate serving traffic. The standard build renewed a five-minute certificate after a restart. A separate TLS 1.3 test resumed a session and verified that the same client could no longer reconnect after withdrawal.

With Cloudflare and Let's Encrypt staging, a temporary hostname passed DNS-01. The client verified the hostname and chain against the staging roots. A restart reused the same certificate, and no challenge records remained. The [four-proxy comparison](https://github.com/goforj/ingress/blob/b252d2c041df15453c7a3414388fda7ba58c2dff/bench/records/certmagic-pooled/comparison.md) used supplied PEM files so certificate issuance was outside the timed workload.

The CLI built the native and pooled images from independently verified Go modules at the same revision. The offline port bundles contained Linux binaries for the requested AMD64 and ARM64 architectures.

The local Compose test served 1,706 HTTPS responses per Project while two Projects shared the proxy. After a forced image promotion failure, recreating the second App used its original image ID. The test also recovered an interrupted rollback with a stopped sibling, blocked changes from a stale checkout and withdrew HTTPS and TCP independently. The public demo kept its existing proxy throughout these checks.

### One Ingress image for new hosts

GoForj verifies [Ingress v0.3.0](https://github.com/goforj/ingress/releases/tag/v0.3.0) for managed HTTPS and the port proxy. A domain is enough to start or reuse the shared proxy. The [upgrade notes](../../UPGRADING.md#managed-https-deployment) cover older CLI flags, saved domains and existing hosts.

In the [two-Project deployment test](https://github.com/goforj/ingress/blob/v0.3.0/bench/deploy/records/unified/report.md), the development CLI built the candidate from pinned source on an isolated Linux amd64 daemon. A second Project reused it. Clients verified 1,055,000 responses without a miss or retry through an upgrade, a rejected release and a rollback. The test used a private issuer.

A separate [15-minute traffic test](https://github.com/goforj/ingress/blob/v0.3.0/bench/soaks/unified-15m/report.md) reached 60,842 verified exchanges, three backend switches and one certificate renewal through a private issuer. The client reported zero traffic errors and completed 99.905% of its schedule.

The [Compose test](../../scripts/test-compose-deployment.sh) on Linux arm64 verified 991 HTTPS responses per Project during deployment and recovery with the same candidate. It detected a disconnected proxy despite a valid certificate, reconnected the network on repeat deploy, restored the previous image after failed promotion and withdrew Shop's HTTPS and TCP routes independently while Ledger stayed online.

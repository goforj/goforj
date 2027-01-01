# Deployment acceptance record

[PR #453](https://github.com/goforj/goforj/pull/453) gives a team a way to deploy and recover a Project using Git, a GoForj CLI and access to one Docker host. Start with the [deployment guide](../context/compose-deployment.md). This record describes the implementation and the checks another maintainer can repeat.

## Acceptance case

1. A developer deploys Shop and an independent Ledger Project to the same host. Only the first developer has Shop's private Compose override and its referenced settings file.
2. Check that the first deploy leaves Git clean. CI clones Shop into an empty directory, changes its API response, commits the change and deploys that exact revision. Try to deploy the old bundle with matching settings. Confirm the same CI container still serves the new response.
3. Delete the developer and CI checkouts and their personal settings directories. A second developer clones the new revision with no local deployment files.
4. Select production and verify that `up` reuses the healthy Shop container without downloading its binary. Point Shop's image tag at Ledger's executable and recreate Shop with its original Compose build label. Check that status reports `unverified`, restart refuses to proceed and `up` restores the CI version. Roll back and verify the original release ID, API response, private setting and Ledger container ID.
5. Start the signed receiver from a separate checkout. Reject an unsigned event, ignore the wrong branch, accept a signed update, and ignore a replay. Delete those checkouts and restore the first release from one more independent CI clone.
6. Deploy a separate generated SQLite bundle. Hold its project lock, check that `forj migrate` refuses to run and `forj about` still works, then remove the fixture lock and verify a successful migration releases its own lock.

On December 31, 2026 UTC, the expanded script passed on both Linux arm64 through OrbStack and Linux amd64 over SSH. Shop returned from `3f4219df4919` to `01c04f895071` on arm64 and from `b0e6777d3f0f` to `52a541abf155` on amd64. Both runs refused a relative bind, file-backed config and file-backed secret before replacing the running container. The original container restarted with its saved `env_file`. The signed webhook, independent CI rollback and portable lock checks passed on both hosts.

The [team acceptance script](../../scripts/test-deployment-team.sh) ran on an isolated Debian 13 amd64 guest on the SSH lab node on December 30, 2026 UTC. The developer, CI and the recovering operator used three Linux accounts with separate SSH keys. Each account could reach the same Docker daemon. Shop moved from `02c9dcf1fc66` to `764ee2c1d2b5` and back to `02c9dcf1fc66`. The API returned the expected body after each operation, the App kept its private setting and Ledger kept its original container ID. A second run with one SSH login and independent settings restored `749a4b20d210` after CI shipped `c827a2cc44be`. The signed event and final CI rollback also passed.

On the Linux amd64 SSH node, a later run confirmed that `--host` can start a new Project but cannot replace it without confirmation if `deploy.yaml` disappears. Shop went from `8838f20b0053` to `406e9bd18712` and back to `8838f20b0053`. Independent CI rolled back the subsequent signed update. Ledger kept the same container throughout. We removed both test Projects after the run.

## Implementation and evidence

| Requirement | Commits | Reproducible check |
| --- | --- | --- |
| Release activation | `c4df7e9b`, `7171c166`, `d6f04102` | [Activation tests](../../internal/deploy/activation_test.go) check the selected host and settings, repeated migrations, unchanged images and bounded error output. |
| Interrupted changes | `c0405341`, `5ef2a329`, `8bda3517` | [Lock tests](../../internal/deploy/lock_test.go) block a second writer. [Handoff tests](../../internal/deploy/handoff_test.go) keep the replacement serving. [Route tests](../../internal/deploy/route_test.go) verify the saved listener. |
| Rollback readiness | `e438c3ce`, `9011a97c` | [Status tests](../../internal/deploy/status_artifacts_test.go) check retained images and require saved binaries only for missing builds. |
| Large settings over SSH | `3de49292` | [Transfer tests](../../internal/deploy/hoststate/store_test.go) verify bounded responses, checksums, short streams and compression. |
| Shared repositories | `36515362`, `5b63121d`, `5fc0b14f` | [Workflow tests](../../internal/deploy/ci_projects_test.go) isolate nested Projects. [Registration tests](../../internal/deploy/targets/locking_test.go) simulate a crash. [Database tests](../../internal/deploy/database_guidance_test.go) check first-deploy hints. |
| Everyday commands | `978e789f`, `8720d77d`, `73db9a2e`, `5d8e6c71` | [Scope tests](../../internal/deploy/scope_test.go) check command ownership. [Inspection tests](../../internal/deploy/inspection_cost_test.go) count four Docker calls for `ps` and `logs`, including daemon and volume checks. |
| Verified rollback and HTTPS | `1520f7fd`, `8e1081aa`, `5ff75dd7` | [Image tests](../../internal/deploy/rollback_images_test.go) distinguish reuse, repair and rebuild. The [traffic jobs](../../.github/workflows/test.yml) run HTTPS, SQLite and TCP/UDP fixtures on separate runners. |
| Delivery recovery and lock ownership | `a1f5c13e`, `ac56dc97` | [Queue tests](../../internal/deploy/queue_test.go) exercise concurrent delivery, sync failures and recovery. [Lock tests](../../internal/deploy/lock_test.go) check safe GitHub run IDs and preserve locks owned by other operations. |
| Bundle ownership and recovery | `24570c0a` | [Bundle tests](../../internal/deploy/portable_app_test.go) reject all independent writers on a managed Project. [Status tests](../../internal/deploy/status_test.go) check the recommended command against surviving services. [App execution tests](../../internal/deploy/app_exec_test.go) distinguish unsupported custom images from unconfirmed writes. |
| Build isolation and public URLs | `1cf3a616`, `63ed2006` | [Build tests](../../internal/build/deploy_build_test.go) read the compiled OpenAPI document without changing the source. [Origin tests](../../internal/deploy/origin_test.go) cover domain changes, explicit origins and retries. |
| CI identity and webhook recovery | `cb5c8a9d` | [CI tests](../../internal/deploy/ci_targets_test.go) recognize a renamed job after shell edits. [Queue tests](../../internal/deploy/queue_test.go) cover temporary failures, concurrent deliveries and unconfirmed results. |
| Local and deployed commands | `f63c8210`, `24570c0a` | [CLI tests](../../cli/everyday_ux_test.go) exercise a fresh checkout and generated help. [Dispatch tests](../../internal/deploy/dispatch_test.go) cover log limits and [target tests](../../internal/deploy/use_test.go) check the approval syntax. |
| Runtime mounts and portable App writes | `d882c442`, `0a1421ce` | [Mount recovery](../../internal/deploy/override_mounts_test.go) covers export, shutdown and repair. [Portable command tests](../../internal/deploy/portable_app_test.go) check ownership, active migrations, exit receipts and interruption. The team script exercises both cases with Docker. |
| App command ownership and SSH access | `d882c442` | [Local dispatch](../../cli/command_ownership_test.go) and [selected targets](../../internal/deploy/scope_test.go) preserve App-prefixed commands. [Tunnel tests](../../internal/deploy/addresses_test.go) cover custom SSH ports. On the lab host the tunnel printed by deploy and status returned HTTP 200 and the expected API body. |
| Independent CI workflows | `0a1421ce` | [Workflow tests](../../internal/deploy/ci_targets_test.go) generate production and staging in both orders and preserve customized workflows. The aggregate integration job requires the team test. |
| Image identity and recovery | `aa31bfc4`, `af09beea`, `50a04f41` | [Container names](../../internal/deploy/plan_test.go), [image checks](../../internal/deploy/image_test.go) and [recovery tests](../../internal/deploy/promotion_recovery_test.go) cover collisions, moved tags and recovery when downloads fail. The team script repeats the wrong-image case with Docker. |
| Interrupted uploads | `5b355e5b` | [Store tests](../../internal/deploy/hoststate/store_test.go) kill a writer mid-upload and check that the next locked write reclaims the partial files without deleting saved data. |
| Script exit codes and migration privacy | `ddb7ba5b`, `2e161446`, `b4fd8e40` | [CLI tests](../../cli/local_runtime_test.go) check Compose exit codes. [Migration diagnostics](../../internal/deploy/migration_diagnostics_test.go) check that CI prints the failed service, exit code and command for viewing its logs on the correct target. |
| Host-owned settings, releases and build artifacts | `47a6cd00`, `df59e1cc`, `c6341563`, `614e42d7`, `834b69fc` | [Store tests](../../internal/deploy/hoststate/store_test.go) cover concurrent writes, integrity checks, interrupted transfers and cleanup. [Download tests](../../internal/deploy/hoststate/download_test.go) verify checksums, cancellation and shared binaries. |
| Shared `deploy.yaml` and private checkout selections | `47a6cd00`, `d74adaae`, `c6341563`, `4c1ae9b2`, `0c590ff3` | [Target tests](../../internal/deploy/targets/targets_test.go) cover separate checkouts and configuration errors. [Selection tests](../../internal/deploy/use_test.go) cover switching, stale selections and one-off commands. CI cannot set or clear a personal selection. |
| Command scopes and removal of the custom console | `c6341563`, `3fda1c8d`, `0c590ff3`, `34d229b9`, `81e49d75` | [Command tests](../../cli/command_ownership_test.go) check every registered framework command and alias against [scope rules](../../internal/deploy/scope_test.go), including App-scoped backups and help for Apps named `build` or `logs`. [Runtime tests](../../internal/deploy/live_test.go) verify the release on the host. |
| Destination checks and consent | `c6341563`, `b0be5ae3`, `4bde1c4c`, `4c1ae9b2`, `ffe827e7`, `746fba8f` | Reject an unexpected daemon, changed project, missing target, redirected confirmation, or implicit unattended bootstrap before mutation. An SSH destination alone cannot approve replacing an existing release, even without `deploy.yaml`. Check that [follow-up commands](../../internal/deploy/addresses_test.go) use the deployed target. |
| Onboarding and independent CI | `f2b4930e`, `dde06a3f`, `6b691df5`, `056d9630`, `0c590ff3`, `fd1edaa7` | The [public PR workflow](../../.github/workflows/test.yml) runs the team script against a disposable Docker daemon. On Linux arm64, CI shipped `efc5086014d0`, the CLI refused `CI=true forj use local` and a fresh clone restored `a7aec8eb00b8`. [Workflow tests](../../internal/deploy/ci_test.go) exercise the generated job. [Branch tests](../../internal/deploy/ci_branch_test.go) check wildcard paths, exclusions and re-inclusion. |
| Signed deployments | `f2b4930e`, `8c6a324b`, `33665160` | [Queue tests](../../internal/deploy/queue_test.go) verify cancellation while waiting for another listener. [Receiver tests](../../internal/deploy/hook_test.go) check the pinned target after source changes. The [live test](../../internal/deploy/team_acceptance_test.go) sends HTTP requests to a real loopback listener. |
| Rollback and interrupted activation | `5e596560`, `e1f2a74c`, `6203f7fa`, `ac89f972`, `5088b03b` | [Rollback scenarios](../../internal/deploy/rollback_recovery_test.go) cover private, main-route and handoff recovery. [Pending release tests](../../internal/deploy/pending_recovery_test.go) cover route identity and port withdrawal. [Cancellation tests](../../internal/deploy/promotion_recovery_test.go) restore the saved build from the host. [Signal tests](../../internal/deploy/lock_test.go) check cancellation. [Writer tests](../../internal/deploy/live_test.go) keep the lock when Docker cannot confirm the outcome. |
| Multiple Projects, shared ingress, migrations and raw ports | `6a9e9ca9`, `cf2c2199`, `f32a47eb`, `48835ef0`, `ec3e2d3a`, `c99b9deb`, `584f95b4` | [HTTPS acceptance](../../scripts/test-compose-deployment.sh) and [TCP and UDP acceptance](../../scripts/test-compose-ports.sh) check live traffic and recovery. |
| Migration and image recovery | `7f75a232`, `1df04a8a`, `7a31af78` | [Service controls](../../internal/deploy/active_migration_test.go) protect running migrations and skip completed migrations on restart. [Image tests](../../internal/deploy/image_test.go) check renamed tags and partial rebuilds. [Retry tests](../../internal/deploy/pending_recovery_test.go) check inspection, credentials and rollback eligibility. |
| Production data and build inputs | `a02b446e`, `1d4ffd41` | [Database tests](../../internal/deploy/database_selection_test.go) verify separate App connections and migration settings. [Revision tests](../../internal/deploy/revision_test.go) exclude ignored local settings. [Packaging tests](../../internal/deploy/integration_test.go) run templ on the host and inspect the Linux executable's architecture. |
| Guides, examples and review | `d74adaae`, `af64b98d`, [docs PR #209](https://github.com/goforj/docs/pull/209) | Compare [CLI usage](../context/compose-deployment.md), [upgrade notes](../../UPGRADING.md#deployments-with-docker-compose), generated Project guidance and the PR walkthrough. |
| Interrupted releases and recovery advice | `556f6be8`, `fcdd9ddb`, `02bd0a7d` | [Status tests](../../internal/deploy/status_pending_test.go) distinguish pending work from the live release and prioritize draining a withdrawn route. The [transition table](compose-deployment-transitions.md) links retry instructions to regression tests. |
| Settings and replacement hosts | `0be81053`, `901fdf83`, `56b8c485`, `8a6860b1` | [Settings tests](../../internal/deploy/settings_test.go) cover private copies, conflicting destinations and mismatches. The [recovery fixture](../../scripts/test-deployment-recovery.sh) verifies private Compose inputs and SQLite data on a second daemon. |
| Operational feedback | `4e01a3a8`, `773dcfd0`, `a91a0509` | [Backup tests](../../internal/backupcli/commands_test.go) check the checkout cue and script output. [Generated instructions](../../internal/forj/new_project_summary_test.go) cover build prerequisites. [Lock tests](../../internal/deploy/lock_test.go) check operation and creation metadata. |
| Recovery after disconnects | `c0405341`, `5ef2a329` | [Activation tests](../../internal/deploy/activation_test.go) distinguish a confirmed exit from an unknown result. [Rollback tests](../../internal/deploy/release_test.go) cover interrupted promotion and a second attempt. |
| Repeat deployments | `7171c166`, `2f4c1bf5` | [Image tests](../../internal/deploy/image_test.go) check which overrides can reuse a verified build. The [ports test](../../scripts/test-compose-ports.sh) checks whether a repeat deploy keeps the same container. |
| App identity and shutdown | `f5d11c1b`, `6256cd43`, `df870a97` | [Handoff tests](../../internal/deploy/handoff_test.go) use the service identity and runtime roles. [Shutdown tests](../../internal/deploy/shutdown_test.go) check generated and overridden deadlines for rollback and restoration. |
| Help, completion and feedback | `7821ac37`, `0f8992bb`, `d6f04102` | [Completion tests](../../internal/deploy/help_test.go) cover offline service names. [CLI tests](../../cli/command_ownership_test.go) check which commands follow the selected target. |
| Controller structure and transport | `c4df7e9b`, `73920e9a`, `f9d2baf4`, `3de49292` | [Activation](../../internal/deploy/activation.go) runs inside the verified operation. [Status inspection](../../internal/deploy/status_inspect.go) and [image promotion](../../internal/deploy/handoff_images.go) have separate tests. [Transfer tests](../../internal/deploy/hoststate/store_test.go) measure host reads. |
| Destination and command scope | `1495a309`, `88bdbd5a`, `f0ef68b4`, `d66dfd12`, `e5bf203b`, `7968fcca` | [Checkout tests](../../internal/deploy/targets/selection_test.go) replace a clone at the same path. [Command tests](../../internal/deploy/help_test.go) check App names that overlap with stack commands, completion and executable migration instructions. |
| One set of database settings | `fa8d40d4`, `2269b002`, `8f02fb10` | [Connection tests](../../internal/deploy/database_effective_test.go) cover default, named and App-specific DSNs. [Descriptor tests](../../internal/descriptor/descriptor_test.go) check that interpolation and the compiled driver list agree with generation. |
| Interrupted writes | `3fa0057b`, `63736efe`, `311c49ce`, `fb16be99` | [Transport tests](../../internal/deploy/interrupted_results_test.go) simulate a lost response. [Outcome tests](../../internal/deploy/outcome_test.go) and [delivery tests](../../internal/deploy/queue_test.go) check when to retain the lock and webhook claim. |
| Build inputs | `8a7c5b70`, `debca8b7`, `cc2c2df6`, `11bc86be` | [Permission tests](../../internal/deploy/override_files_permissions_test.go) preserve access for non-root images. [Revision tests](../../internal/deploy/revision_test.go) compile a nested Project offline against a sibling module. [Listener tests](../../internal/deploy/hook_test.go) cover updates to pinned dependencies. |
| Recovery from a failed first deployment | `c14952d0`, `9b6e04b1` | [Run the SQLite exercise](../../scripts/test-compose-deployment.sh) with `--sqlite`. Delete the failed checkout, export the pending settings in a fresh clone and retry with the same generated secrets. An active release with a pending change blocks export. |
| Database defaults | `6b092ff8`, `c56cd308` | [Driver tests](../../internal/deploy/database_selection_test.go) compare the preview to generated Go source with no dotenv files, a root driver, separate App components and an explicit driver list. |
| Recovery before a build | `5dcdc802` | [Recovery tests](../../internal/deploy/pending_reconcile_test.go) finish saving a verified release with unbuildable local source, refuse competing writers and check the host again after a build. |
| Status and runtime preparation | `8ea61887` | [Release tests](../../internal/deploy/release_record_test.go) check that reusing parsed Compose data leaves the stored record and other commands unchanged. [Inspection tests](../../internal/deploy/inspection_cost_test.go) bound Docker calls and measure local work. |
| App command exit codes | `270a3de0` | [App command tests](../../internal/deploy/app_exec_test.go) and [portable bundle tests](../../internal/deploy/portable_app_test.go) distinguish a confirmed App failure from a lost Docker response. |
| Slow uploads | `d8886051`, `e20c7590` | [Host transfer tests](../../internal/deploy/hoststate/store_test.go) simulate a slow helper startup and a slow stream separately. Only the latter prints progress. [CLI tests](../../internal/deploy/target_test.go) check the Project and byte counts. |
| Release state boundaries | `52e7edec` | [Record tests](../../internal/deploy/release_record_test.go) corrupt a pending binding, check the current and previous releases retain their verified data and compare the saved JSON before and after a valid read. |
| Editing exported settings | `04880a82` | [Export tests](../../internal/deploy/settings_test.go) verify a target-specific offline preview, including paths with spaces and recovery of a failed first deployment. |
| Approval and host verification | `da474190`, `3a53707a` | [Approval tests](../../internal/deploy/cmd_test.go) check that a refusal names the missing flags without dropping options or printing private paths. [Pending release tests](../../internal/deploy/pending_reconcile_test.go) reopen the saved release through the verified transport. |
| Starter guidance | `b67e6191`, `897684bb`, [docs `bee9dc0`](https://github.com/goforj/docs/commit/bee9dc0) | [Generated README tests](../../internal/forj/project_renderer_test.go) distinguish the runtime selection from the default deployment target. |

## Lab observations

- **Interactive quickstart (`cd68c845`).** The installed CLI deployed a private App on Linux arm64, exported settings to a path containing spaces and previewed the edited copy offline. Redirected input could not approve `down`. The API returned `Hello, World!` on release `9caca2185884`, `Hello, team!` on `34c3dd362359`, then the original response and release after rollback. The operator removed the stack and switched to local.
- **SQLite recovery and HTTPS (`f2ed0e05`).** On Linux arm64, a fresh checkout exported a failed first deployment's pending settings, fixed the migration input and kept the generated credentials. The App and its migration used the same image and persistent file. Both Projects returned 870 verified HTTPS responses each with the private test issuer. Removing the first Project's route left the other container running.
- **Public HTTPS, December 31, 2026 UTC (`d66dfd12`).** A CLI installed with `go install` deployed a generated App through the shared ingress on Linux amd64 over SSH. A temporary DNS record pointed directly to the host. At each step, HTTP returned 308 with the original path and query, and HTTPS returned the expected body with the same trusted Let's Encrypt certificate. CI updated `b2edb6212663` to `96bb3f406d9d`. After deleting both checkouts and their user settings, a fresh clone restored `b2edb6212663`. All 324 HTTP/1.1 and 347 HTTP/2 requests passed during the update and rollback. All 139 neighboring requests also passed. We removed the test route, confirmed private access, removed the DNS record and test resources, then verified that neither the proxy nor the neighboring App restarted.
- **Team handoff on the SSH host (`d66dfd12`).** The [team script](../../scripts/test-deployment-team.sh) deployed `bde57f3e347d`, updated to `92361b255744` and restored `bde57f3e347d` from an independent checkout. The signed listener, subsequent CI rollback, portable bundle lock and neighboring Project checks also passed.
- **Repeat deployments and recovery, December 31, 2026 UTC.** On an isolated Linux arm64 Docker engine, the same deployment from another checkout kept the healthy container. Two Projects each served 1,134 verified HTTPS responses during updates and interrupted rollback retries with a private test issuer. The SQLite run verified 774 responses per Project. With Compose v5.1.3, the TCP and UDP test kept the original containers under a runtime-only override and checked collisions and port withdrawal.
- **Graceful shutdown (`df870a97`).** On a disposable HTTP App, a 22-second request and an 18-second `BeforeShutdown` hook completed during `forj use production --no-interaction stop app`. Docker reported exit code 0 after 41 seconds. To exercise the longer rollback path, deploy an unchanged App first with `APP_SHUTDOWN_TIMEOUT=180s` in a referenced `env_file` and `stop_grace_period: ${TEAM_GRACE:-365s}` in the override. Deploy a second release whose hello handler takes 98 seconds and whose server shutdown hook takes 97 seconds. Move the local deployment inputs aside, set `TEAM_GRACE=1s` in the new operator's shell and roll back during the request. The request and hook completed, Docker honored the saved 365 seconds and rollback restored `a7c1e6df9e74` after 201 seconds. We verified the original HTTP response and absence of the Project lock.
- **First external database.** The [PostgreSQL example](../context/compose-deployment.md#connect-an-existing-database) used the hidden password prompt and an isolated PostgreSQL 16 container. The first deployment created the schema. A second deployment reused the settings, and `deploy:settings` exported the original bytes.
- **Large settings.** Run `TestDockerStateTransfer` with Docker enabled as shown below. The synthetic active and pending records held 22,370,121 bytes. An SSH read transferred 963,286 bytes with compression and 22,370,203 bytes without it. Both responses restored identical data.

- **Host replacement, December 31, 2026 UTC.** On Linux amd64 over SSH, a generated SQLite App rejected rollback after a code-only update. Deploying an earlier compatible revision preserved a known row. We changed one setting and copied the stopped App's data to a separate Linux arm64 daemon. The old selection failed closed. We verified a private first deployment, byte-identical settings, a Compose override and its referenced file, the known row and an App data file. A later migration failure left the prior release serving with `pending.operation` set to `deploy`. Each Project returned 749 verified HTTPS responses during the traffic check with GoForj Ingress v0.3.0 and a private ACME issuer. The second Project kept its container when the first withdrew HTTPS.
- **Fresh checkout, December 31, 2026 UTC (`3bd91e31`).** On the Linux amd64 SSH host, CI updated Shop from `87dd6b059531` to `582f4586a5d9`. After both checkouts were deleted, the operator detected and repaired the wrong image, then restored `87dd6b059531`. Ledger kept its original container. The signed webhook and a separate CI rollback also passed.
- **First-deploy status (`3bd91e31`).** We installed the preview with `go install` and forced a SQLite migration to fail on a new Project. Status exited unsuccessfully with valid JSON, `live_state: "unfinished"`, an empty current ID and no service observations. `ps -a` worked and this earlier build refused settings export. The first-deploy recovery case above supersedes that restriction. After correcting the migration, a CI retry cleared `pending`. The selected target exported settings to a private directory.
- **Overlapping names.** On Linux arm64, target `qa` with App `east-app` and target `qa-east` with App `app` produced the same default Compose container name. The second deployment stopped before the build. A distinct `container_name` in the override let both targets run. With a moved tag, repairing one App downloaded 22,842,128 bytes of build inputs. A healthy `up` downloaded none.
- **Migration output.** A SQLite migration exited with code 39. Default CI output omitted a marker printed by the migration. Running the suggested `forj use stage logs --tail 30 migrate_app` retrieved it.
- **Shared HTTPS after image isolation.** With GoForj Ingress v0.3.0 and a private test issuer, each Project served 1,789 verified HTTPS responses in the multi-App run and 832 in the SQLite run. These counts cover the test windows, including recovery.
- **Interrupted App commands (`d5a8c7fa`).** On a disposable Docker target, we terminated the CLI during a 12-second App command, then repeated the test with Docker's terminal detach keys. Both runs refused a second writer until the command finished. Ctrl+C returned 130 and released the lock. A separate command returned 42 to CI even with an unrelated session open. Withholding completion for 30 seconds kept the named lock and blocked the next writer. The [App command tests](../../internal/deploy/app_exec_test.go) cover these decisions. The Linux tests also run the shell program with literal arguments and an App that handles interrupts.
- **Failed first release.** We started an SSH deployment without `deploy.yaml` and made the first PostgreSQL migration fail. The CLI saved the target. A new selection could list services and read the migration logs, but the CLI refused `down`. After correcting the migration, we retried without `--host` or a settings file. Release `47788ae895ba` started with the original database credentials.
- **Failed update.** After an update introduced a failing PostgreSQL migration, `up app` restored the saved executable byte for byte. The same check passed with an overridden image name and an untouched default tag. A second `up app` kept the container. A clean CI checkout deployed the corrected revision as `e81428ff11b3`. The database retained its test row. During a later 35-second migration, `down` refused to interrupt it even with no pending release.

- **Interrupted migrations (`8bf93d84`).** On a SQLite target, we paused `migrate_app` before it ran the migration and sent SIGTERM to the CLI. A second deploy and `down` both refused the change. The original App kept serving and both container IDs stayed the same. After the migration finished, deployment succeeded. In a separate run, the same App stayed healthy after a migration exited with status 19. Once we corrected the failure, the first retry ran a new migration container to completion with status 0.
- **Interrupted activation.** A Docker CLI wrapper paused after `up --wait` started a healthy private HTTP replacement, before Forj received the result. We sent SIGINT to the process group and repeated the test with SIGTERM to the parent. Both runs kept the lock. Status showed the pending release, `ps` worked and a second writer stopped. After confirming Docker had finished and checking the owner, we removed only the matching lock. The next deploy reconciled the pending release. Rollback restored `Hello, World!`.
- **First deployment.** A fresh Debian guest started without Docker. Explicit provisioning installed Docker Engine, Buildx and Compose, then started the App. A separate terminal test on the prepared host used one `forj deploy` command and two answers, an SSH host and an empty domain. It saved `deploy.yaml` and printed the private SSH tunnel. A wrong project name at the `down` prompt canceled the operation and the App stayed healthy.
- **Shared ingress (`46c85c40`).** GoForj Ingress v0.3.0 served two Projects during replacement, failure and recovery. The multi-App run with a Compose project name longer than 63 characters verified 1,367 HTTPS responses per Project. The route and temporary handoff each used a shorter DNS label. After the traffic check, the fixture routed Shop to a temporary listener on port 3100. Status reported `wrong-port`. Rolling back with a private Compose override restored service on port 3000 and the expected HTTPS response. Withdrawing one route left the other Project running in its original container. When the fixture interrupted the drain, an explicit `--domain` could not bypass it. The fixture uses an isolated ACME issuer and validates TLS with its root certificate.
- **SQLite.** The long-name run verified 782 HTTPS responses per Project. `start app` and `restart` preserved the migration container and its start time. An unchanged release reran its migration using the same platform image as the App and kept the healthy App container. The test compares platform manifest digests when available because BuildKit can attach different provenance to an identical image. A failing migration left the original release serving. Rollback of a release with migrations was refused. The operator deployed a compatible revision instead.
- **Data and ports.** PostgreSQL and MariaDB volume recovery passed. The ports test exercised TCP and UDP on the same port, conflicts, restarts, an independent CI checkout, explicit withdrawal and a portable bundle. Removing the local override alone kept the host copy. The CLI refused withdrawal while that copy still mentioned the proxy, and both protocols continued to respond.
- **Withdrawing public access.** Two deployments from separate checkouts left the HTTPS route and TCP port closed even though the shared file still listed both. A separate CI checkout kept TCP and UDP closed on the same port. After restoring both protocols, a TCP-only deploy removed UDP. CI still listed both protocols in `deploy.yaml`. Status and traffic probes confirmed TCP stayed reachable and UDP stayed closed.
- **Production drivers.** A Project using SQLite in development ran on two Linux arm64 targets with `DB_DRIVER=postgres` and `DB_DRIVER=mariadb`. Both App containers became healthy and each database contained a migrations table. CI redeployed both without an environment file. Supplying an incomplete replacement file failed before changing the running PostgreSQL App.
- **Custom Compose target.** After selecting a named Docker context, the operator set `DOCKER_CONTEXT` to a nonexistent development context. Help, `ps`, `about` and a one-off `up` used the verified host. A redirected `down` stopped at confirmation and left the container running. A one-off `down` with `--no-interaction` removed it. [Custom binding tests](../../internal/deploy/dispatch_test.go) check that status and preview errors suggest inspection or help.
- **Scope.** The lab ran the generated deployment step with a clean CI environment and sent signed events directly to the receiver. It did not require a live GitHub webhook subscription. The public workflow tests the team handoff on a separate runner. These checks do not measure every workload or promise continuous service for workers, schedulers, raw ports or arbitrary Compose overrides.

## Repeat the checks

Run from the framework root. The live tests need a disposable Docker daemon. Set `LAB_HOST` to an authorized SSH destination. The HTTPS scripts require free ports 80 and 443, Python 3 for test assertions, and the [verified Ingress release image](https://github.com/goforj/ingress/releases/tag/v0.3.0) loaded on that daemon. The ports script runs its loopback probes on the Docker host with Python 3. GoForj deployment itself uses Go, SSH and Docker.

```sh
go test -race -count=1 ./cli ./internal/compose ./internal/deploy/... ./internal/provision/...
go test -race -count=1 ./internal/deploy -run '^Test(DeploymentInterrupt|DeploymentHostLock|CanceledHostRecovery|InterruptedMigration|PendingMigrationRetry)$'
go test -count=1 ./internal/deploy -run '^Test(AppExec.*|AppExitTimeout|AppWrite.*|AppReceipt.*|ProvisionSelectedDaemon|VolumeRecoveryTarget|RestoreDrainsPreviousDomain|UseStandaloneBinding|UseBundlePrecedence)$'
go test -race -count=1 ./internal/deploy -run '^Test(DeploymentOnlySelector|DeploymentQueueLockCancellation|HostLockChecksActiveAndPendingMigrations|MigrationServiceControls|StagedDestination|RecoverImageTags|Pending.*)$'
go test -count=1 ./internal/deploy -run '^Test(DeploymentShutdownBudgets|SavedStopGrace|StopPolicyFailure|TemporaryAppShutdown|AppDisplayName|DeploymentRollbackApp|RepeatActivation|ManagedAppCompletions|SavedBuildOverrides)$'
go test -v ./internal/deploy/hoststate -run '^Test(Get|Put)AllCalls$' -count=1
go test -race ./internal/deploy/hoststate -run '^TestInterruptedUploadCleanup$' -count=100 -cpu=1,4
go test -race -count=1 ./cli ./internal/deploy ./internal/deploy/hoststate -run '^Test(ComposeContainerCollision|ReleaseArtifactIdentity|ManagedUpDownloads|HostRetainedRecovery|PromotedRollbackWithoutBuildDownload|InterruptedUploadCleanup|MigrationDiagnosticsPrivacy|LocalRuntimeCLIExitStatus)$'
go test -tags=integration ./internal/deploy -run '^TestDeploymentRender(FromSource|TemplCrossCompilation)$' -count=1
go test ./internal/deploy ./internal/generate -run '^Test(ProductionDatabase|RevisionDatabaseDrivers|ProjectDatabaseDrivers)' -count=1
go test -tags=integration ./internal/forj -run '^TestSearchResourceFullComposition$' -count=1 -timeout=15m

# The following two checks use the current Docker daemon.
GOFORJ_HOSTSTATE_DOCKER=1 go test -race ./internal/deploy/hoststate -count=1 -timeout=5m
GOFORJ_HOSTSTATE_DOCKER=1 go test ./internal/deploy/hoststate -run '^TestDockerStateTransfer$' -v -count=1
go test -race -tags 'integration docker' ./internal/deploy -run '^TestManagedDatabaseVolumes$' -count=1 -timeout=6m

# These scripts use the disposable SSH host.
FORJ_TEAM_HOST="$LAB_HOST" bash scripts/test-deployment-team.sh
bash scripts/test-compose-ports.sh "$LAB_HOST"
bash scripts/test-compose-deployment.sh ghcr.io/goforj/ingress:v0.3.0 "$LAB_HOST"
bash scripts/test-compose-deployment.sh --sqlite ghcr.io/goforj/ingress:v0.3.0 "$LAB_HOST"
```

For a local team test, run `FORJ_TEAM_CONTEXT=default bash scripts/test-deployment-team.sh` instead of setting `FORJ_TEAM_HOST`. Failed acceptance runs retain private transcripts in the reported temporary directory. Keep them private and delete them after diagnosis.

To repeat the host replacement, set `LAB_HOST` to `user@host` for the source. Set `RECOVERY_CONTEXT` to a separate disposable Docker context on a local Unix socket. The destination needs free ports 80 and 443 and the verified Ingress image. Install `sqlite3` on the test client. The script creates a new fixture on the source and cleans up its resources on both daemons.

```sh
DOCKER_CONTEXT="$RECOVERY_CONTEXT" FORJ_RECOVERY_SOURCE_HOST="$LAB_HOST" \
  bash scripts/test-compose-deployment.sh --sqlite ghcr.io/goforj/ingress:v0.3.0
```

<details>
<summary>Repeat with three SSH accounts</summary>

Use the same hostname in `LAB_HOST` for all three accounts. Omit the username. Set `LAB_PROFILES` to an absolute directory with three SSH configuration files named `developer`, `ci` and `operator`. Give each file its own `User` and `IdentityFile` for this host. Check that each account can run `docker info` against the same disposable daemon.

This test adapter gives each checkout its own SSH client settings. It leaves the user's SSH configuration and the Project's `deploy.yaml` alone. Run it from the framework root with Bash and OpenSSH at `/usr/bin/ssh`.

```bash
(
set -eu
LAB_BIN=$(mktemp -d)
export LAB_BIN
printf 'Test adapter directory %s\n' "$LAB_BIN"
go build -o "$LAB_BIN/forj" ./cmd/forj
for role in developer ci operator; do
  mkdir "$LAB_BIN/$role"
  ln -s "$LAB_PROFILES/$role" "$LAB_BIN/$role/config"
  cat >"$LAB_BIN/$role/ssh" <<'SH'
#!/bin/sh
exec /usr/bin/ssh -F "${0%/*}/config" "$@"
SH
  chmod +x "$LAB_BIN/$role/ssh"
done
cat >"$LAB_BIN/as-user" <<'SH'
#!/bin/sh
set -eu
case "${FORJ_CONFIG_DIR##*/}" in
  settings-a) role=developer ;;
  settings-b) role=operator ;;
  settings-ci|settings-hook|settings-ci-rollback) role=ci ;;
  *) exit 2 ;;
esac
export PATH="$LAB_BIN/$role:$PATH"
exec "$LAB_BIN/forj" "$@"
SH
chmod +x "$LAB_BIN/as-user"
PATH="$LAB_BIN/developer:$PATH" FORJ_TEAM_CLI="$LAB_BIN/as-user" \
  FORJ_TEAM_HOST="$LAB_HOST" bash scripts/test-deployment-team.sh
)
```

The temporary directory holds the CLI, wrappers and symlinks to the SSH profiles. Remove that directory after the run.

</details>

The [inspection benchmark](../../internal/deploy/inspection_cost_test.go) measures command preparation on the client. It excludes Docker and SSH. Run the accompanying call-count test to detect additional remote work.

```sh
go test ./internal/deploy -run '^TestSelectedInspectionBudget$' \
  -bench '^Benchmark(ReleaseInspection|InspectionCommand)$' -benchmem -cpu=1 -count=6 -benchtime=400ms
```

`BenchmarkReleaseInspection` uses the same saved release for each operation. The table shows medians of six runs on an Apple M4 Max with Go 1.27.0 on macOS arm64. We ran the benchmark from `8ea61887` against both revisions, alternating which revision ran first. Each command parses its own copy of the saved Compose file once.

| Client work | Time before (`5dcdc802`) | Time after (`8ea61887`) | Allocations before | Allocations after |
| --- | ---: | ---: | ---: | ---: |
| Prepare status | 49.2 µs | 36.8 µs | 550 | 413 |
| Prepare a runtime command | 49.2 µs | 36.7 µs | 543 | 417 |

## Review findings resolved

- **Interrupted upload fixture (`38a8cadc`).** The shell could read EOF or an unexpected header before the test killed it. Its cleanup trap removed the scratch files the test needed to inspect. The fixture now leaves standard input open until termination and sends the header only to the state writer. On Linux, 66 of 100 paired trials failed before the fix and all 500 passed afterward. Another 200 paired trials passed with the race detector on macOS.
- **Target selection.** [Provisioning tests](../../internal/deploy/target_test.go) (`b3e9980c`) simulate a changed SSH destination and check that the installer cannot run before the selected daemon matches. Recovery for existing staging volumes names the staging target and its original settings. [Standalone binding tests](../../internal/deploy/use_test.go) (`975e8d0e`) cover selecting a custom Compose stack without source, clearing a removed binding and identifying a portable bundle that owns commands in its directory.
- **Correctness.** An interrupted private rollback could leave a mixed release that neither command would accept. Recovery now requires the matching staged rollback and checks each surviving service. A stale HTTPS port also blocks premature promotion. Recovery checks that the route still belongs to the same Project and domain before it updates the port.
- **Safety.** An unconfigured noninteractive checkout could deploy through the current Docker context. Unattended first deployments now require a destination. Naming a selected target explicitly checks the saved daemon identity, including for custom Compose bindings. A running signed listener checks its target, Project, Go module and daemon after checkout updates.
- **Performance.** Artifact verification checks the batch in one host operation. `TestPutAllCalls` measures two Docker calls for four existing artifacts and fourteen for four missing artifacts, down from eight and twenty. `TestGetAllCalls` measures two Docker calls to restore one, two or four distinct executables to twice as many destinations. A migration and its App share one build and one image.
- **Developer experience.** A fresh clone keeps the host override and its dependencies. A local override cannot hide an interrupted handoff on the host. A complete local override replaces the saved files. Deploying a zero-byte override clears them. Follow-up commands keep the target of a one-off deployment, even with a different personal selection. The deployment guide explains how to withdraw ports and how to recover after an interrupted change.
- **Offline commands.** When a branch lacks an App that still exists on the host, the CLI refuses to send a local command such as `admin backup:plan` to it implicitly. [Selected target help](../../cli/target_help_test.go) uses the local command catalog without running the App. [Help tests](../../internal/deploy/help_test.go) check that invalid service options fail before connecting to Docker. [Completion tests](../../cli/completion_test.go) check the shared targets after `--target` and preserve an App's own flag choices. `TestExitAppCommand` checks that a usage hint goes to stderr and the original exit code reaches the caller.
- **Docker test cleanup.** Rejecting a corrupted stream canceled the Docker client before the daemon released the read-only helper's volume. The test now retries only a busy volume within its cleanup deadline. Five consecutive `TestDockerGetAll` runs passed on a local Docker daemon, followed by the entire host state suite under the race detector.

## Earlier pilot

The [original pilot record](https://github.com/goforj/goforj/blob/21f8aa99c0e76ef4d077e439172056ef2d340659/docs/designs/compose-deployment-goal.md) preserves provisioning, public certificate, GitHub delivery and Ship experiments on earlier builds. Its checkout-local release history and interactive console are obsolete. For historical traffic measurements, see the [two-Project Ingress report](https://github.com/goforj/ingress/blob/v0.3.0/bench/deploy/records/unified/report.md) and the [private-issuer soak](https://github.com/goforj/ingress/blob/v0.3.0/bench/soaks/unified-15m/report.md).

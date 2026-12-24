# GoForj deployment goal

A developer with a working GoForj Project and SSH access to a supported Linux host runs `forj deploy` and gets a verified release. For a web app, print the working URL. For a private worker or scheduler, show the running role and how to check its work. The same release runs on a host the developer manages with ordinary Docker Compose.

## Measure the developer experience

- Start with a clean checkout. Count commands, prompts, manual edits, external prerequisites and recovery steps. Record the transcript with secrets removed. Repeat after every change to the default workflow.
- After `forj new`, require one deployment command and zero hand-written infrastructure files. Ask once for missing information such as destination, routing and credentials. Infer Apps, roles and resources from the Project. Offer provisioning for a fresh host and show privileged changes before applying them. Reuse an existing Docker installation.
- Show the selected Project, environment, host and planned changes. Keep advanced choices available on demand. Explain failures with the precise corrective command. Resume after interruption without duplicating work.
- Repeat with one command and zero prompts. A no-change deploy keeps healthy services running. CI uses the same plan and returns actionable errors for missing inputs. Keep JSON output and exit codes usable by tools.
- Preserve the development workflow. On a bound host, use `forj up`, `forj ps`, `forj logs`, `forj about` and `forj admin about`. Explicit remote selection must reach the same deployed revision. An unavailable deployment must fail closed.

## Delivery checklist

The [prototype guide](../context/compose-deployment.md) describes current behavior. Keep this checklist current with commit references and reproducible evidence. Complete each item through its normal user entry point.

- [x] Establish local and SSH Compose execution, multi-App routing and isolated project names. Prototype commit `018cff76` used a hand-written production layer. Two deployments, scaled API, stopped service, failed build and persistent volume checks passed.
- [x] Provision fresh Docker hosts through embedded scripts. Commit `4ce6e4fb` passed disposable Debian 13 and Ubuntu 24.04 amd64 tests. Debian also ran two deployed Apps. Arm64 has build coverage only.
- [ ] Generate portable production artifacts from Project selections. Start with `forj deploy:render`. Reuse shared Compose definitions, omit development ports and profiles by default, preserve owner overrides, and verify repeat rendering. Include image builds, embedded frontend assets, runtime roles, persistent storage, migration ownership, health checks and secret references. Run the output with plain Compose.
- [ ] Integrate generation into first-run and repeat `forj deploy` and local `forj up`. Support existing resources and standalone, shared, external and private ingress. Verify domain conflicts, TLS issuance and renewal, and routing for two independent projects on one host. Keep private services isolated.
- [ ] Prove release behavior under failure. Test concurrent deploys, stale revisions, interrupted transfers, bad builds, failed migrations, failed readiness, worker draining, scheduler ownership, reboot and rollback. Preserve data and the last healthy release. Explain incompatible schema changes before applying them.
- [ ] Provide CI setup for push, successful build and release triggers. Deploy the tested revision or digest. Verify signed webhook handling, duplicate delivery, out-of-order events and failed CI. Keep the receiver optional.
- [ ] Have Ship consume the same deployment definition and validate parity with standalone deployments. Keep the contract usable by future orchestrators. Kubernetes implementation is outside this milestone.
- [ ] Verify the documented path with fresh Projects, a full-featured multi-App Project and two unrelated Projects sharing a host. Record results, update framework guidance, Atlas and public documentation, and resolve release-blocking test failures.

## Completion evidence

Keep the tested revision, operating system, command transcript, prompt count, observed endpoint or job result, recovery evidence and cleanup outcome for each scenario. Use disposable guests for host changes. Preserve CI runner accounts, caches, other workloads and user data. Record any unavailable external prerequisite as an open check. Close the goal only after the full user journeys pass.

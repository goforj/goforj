package guidelines

import (
	"fmt"
	"strings"

	"goforj.dev/internal/atlas/project"
	"goforj.dev/internal/atlas/skills"
)

// Compose builds the short generated guideline block for local agents.
func Compose(p project.Project) string {
	p = p.WithDiscoveredDefaults()

	var out strings.Builder
	out.WriteString("# GoForj Atlas\n\n")
	out.WriteString("Use local Project evidence and GoForj's supported workflows before inventing framework conventions.\n\n")
	out.WriteString("## Project Shape\n\n")
	fmt.Fprintf(&out, "- project: `%s`\n", p.Name)
	fmt.Fprintf(&out, "- GoForj CLI at guidance generation: `%s`. Check `forj --version` on this machine.\n", fallback(p.CLIVersion, "unknown"))
	fmt.Fprintf(&out, "- GoForj module: `%s`. Check `go.mod` and replacements for the APIs this Project uses. `render.goforj_version` records scaffold compatibility.\n", fallback(p.GoForjVersion, "unconfirmed"))
	out.WriteString("- Run commands at the Project root. The `forj` binary you invoke runs the command. The App uses the dependencies in `go.mod`. When using goforj-router, pass the absolute Project root to project-tools and project-call. Check the CLI's command help and tool schemas if guidance differs.\n")
	out.WriteString("- default app composition lives in `app/`\n")
	out.WriteString("- default app binary entrypoint lives in `cmd/app/main.go`\n")
	out.WriteString("- named apps use `app/<name>/` and `cmd/<name>/main.go`\n")
	out.WriteString("- shared implementation and domain code live in `internal/`\n\n")

	if name, guidance := skills.StarterKitGuidance(p.FrontendKit); name != "" {
		out.WriteString("## Frontend\n\n")
		fmt.Fprintf(&out, "Before editing the UI, read `%s` when available. Find the owning App's frontend assets in `cmd/<app>/frontend/`. %s\n\n", name, guidance)
	}

	out.WriteString("## Writing Go\n\n")
	out.WriteString("Follow the Project's conventions and the [Google Go Style Guide](.goforj/go-style/guide.md). Read the relevant sections before writing or reviewing Go. Use the Project's conventions when they differ.\n\n")
	out.WriteString("- Run gofmt. Choose clear names, handle errors explicitly and keep the main path easy to follow. Avoid wrapping a condition where it looks like part of the body. See [indentation confusion](.goforj/go-style/decisions.md#indentation-confusion).\n")
	out.WriteString("- " + skills.MigrationPlan + " " + skills.MigrationLayout + " In `wire.NewSet`, put each provider on its own line with a trailing comma. `gofmt` preserves long single-line calls.\n")
	out.WriteString("- " + skills.QueryLayout + "\n")
	out.WriteString("- " + skills.GoReadabilityReview + "\n")
	out.WriteString("- " + skills.GoDocComments + " See [Commentary](.goforj/go-style/decisions.md#commentary) and [Documentation](.goforj/go-style/best-practices.md#documentation).\n")
	out.WriteString("- Consult [Style Decisions](.goforj/go-style/decisions.md) for naming, interfaces, errors and formatting. Use [Best Practices](.goforj/go-style/best-practices.md) for examples, including testing and error handling.\n\n")

	out.WriteString("## Framework Workflow\n\n")
	out.WriteString("- `forj use` lists targets offline. Review any destination marked `!` before selecting it again. `forj use production` verifies and selects production for this user and checkout across terminals. `forj use local` returns to local development. With one target in `deploy.yaml`, `forj deploy` still defaults to it.\n")
	out.WriteString("- Runtime commands such as `forj ps`, `forj about`, `forj logs -f` and `forj down` use the selected target. Run `forj use production ps` or `forj use production deploy:status` once without changing the selection. Check the target before changing services. Source commands such as `forj build`, `forj dev` and `forj make:controller` stay local. Framework backup commands use the checkout's configuration. Check `forj backup:plan` first.\n")
	out.WriteString("- In local development, `forj up` starts the selected Compose services. `forj dev` runs the full development session. Use `forj use production --help` for offline runtime help.\n")
	out.WriteString("- From the Project root, use `forj deploy --dry-run` to preview the target, App roles, databases, migrations and routing offline. Add `--json` for automation. Overrides can change the generated plan.\n")
	out.WriteString("- On the first interactive `forj deploy`, choose SSH or the active Docker context and optionally a domain for the default HTTP App. Review host changes before approving installation. Share the saved target in `deploy.yaml` after reviewing its host and domain. An existing deployment still needs confirmation if this file is missing.\n")
	out.WriteString("- Ship source edits with `forj deploy` from the Project root. It generates production Compose and skips CLI-only Apps. Generated migrations run before App replacement. Keep the schema compatible with both releases.\n")
	out.WriteString("- On a selected target, `forj start app` and `forj restart app` reuse the existing container. `forj up` reconciles the saved release and can rerun migration dependencies.\n")
	out.WriteString("- Production credentials, active and previous releases, Compose inputs and recovery builds stay on the Docker host. Another checkout with the same `deploy.yaml` can inspect and operate that deployment. Keep host state, App data and databases in private backups.\n")
	out.WriteString("- GoForj generates production services from `.goforj.yml`. Development-only Compose edits stay local. Put production services in the target override. Use named volumes or absolute paths on the Docker host for runtime mounts. Relative binds and file-backed service configs and secrets cannot survive a managed release.\n")
	out.WriteString("- Keep `deploy/<target>/.env` and other private files out of Git. Track `deploy.yaml` and `deploy/<target>/compose.override.yaml` for shared configuration. `forj deploy --env-file PATH` replaces the entire settings file. To preserve generated passwords, save a private copy with `forj deploy:settings --out DIR` before editing. Use a new directory outside the checkout and never print its contents.\n")
	out.WriteString("- Only publish explicitly requested TCP or UDP ports. Preview with `forj deploy --dry-run --publish 9000:game:7000/udp` for an App named game. Ports bind to all host IPv4 interfaces by default. Repeat `--publish` for the full set, omit it to reuse saved mappings or use `--publish none` to withdraw them. The App handles encryption. Forwarding TCP to an HTTP port bypasses managed HTTPS and remains public after `forj deploy:unroute`.\n")
	out.WriteString("- Set `DB_DRIVER` in the production settings to select a driver compiled into the Project. Commit `DB_SUPPORTED_DRIVERS` in `.env.example` for CI. Prefix each named App's connection settings, including its driver, as in `ADMIN_DB_DRIVER`. The App and its migration share the connection. Switching drivers does not move data.\n")
	out.WriteString("- If a removed or renamed App is still running, verify the listed containers before stopping them. Preserve volumes and unrelated Compose services. When an App shares a CLI command name, put `--` before it, as in `forj use production -- logs about` or `forj -- build --help`.\n")
	out.WriteString("- For a portable Linux bundle, run `forj deploy:render` and transfer the listed paths from `deploy/production/` privately, including `.env`. In a standalone bundle, `forj up` starts a matching release. Run `forj deploy` to replace it. Confirm the Compose project name at the prompt. Scripts use `forj --confirm PROJECT deploy`. If the host holds managed release history, make changes from the source checkout.\n")
	out.WriteString("- When replacing a standalone bundle that published TCP or UDP ports, include the full mapping list in the render. To close them all, render without mappings and run `forj deploy --publish none` in the new bundle on the host.\n")
	out.WriteString("- A replacement Docker daemon starts new release history. Restore App data, databases, settings and override files before deploying. Leave the old deployment state volume on its original daemon. Record live routing separately. Restore `forj-ingress-data` only for the whole GoForj Ingress host. It contains routes and private keys for all Projects. Verify the new selection, a known record and every route before opening traffic. Then check public HTTPS.\n")
	out.WriteString("- Use `forj deploy --ingress external` for an existing container proxy. Apps keep their environment and expose HTTP on the Compose network. Check saved TCP mappings separately.\n")
	out.WriteString("- `forj deploy --domain NAME` starts GoForj Ingress on ports 80 and 443 on a fresh host or reuses the host's managed proxy. Existing managed proxies stay installed. Replace a shared proxy only through a separate host-wide maintenance procedure. Use `forj deploy:unroute` to withdraw HTTPS. If requests are still draining, leave the network connected and retry the same command. Check DNS, port availability and the selected host and domain before deploying.\n")
	out.WriteString("- Withdrawn routes stay closed across deployments even if `deploy.yaml` still lists them. Only restore access with an explicit `--domain` or `--publish`. Clear the corresponding `FORJ_DOMAIN` or `FORJ_PUBLISH` variable in CI before withdrawal.\n")
	out.WriteString("- Automatic HTTPS needs no Project settings beyond the domain. On a new managed Go proxy, optional TLS policy lives in `/etc/forj/ingress.yml` on the Docker host. Keep DNS tokens and certificate keys out of the Project and its production environment.\n")
	out.WriteString("- During an HTTP-only update, GoForj Ingress can serve a temporary handoff container. If draining times out, leave both containers running and check `forj deploy:status`. When requests finish, retry the interrupted command, either `forj deploy` or `forj deploy:rollback`. A single HTTP App can switch after its generated migration succeeds. Projects with migrations across multiple Apps or a Compose override use ordinary replacement.\n")
	out.WriteString("- Use `forj deploy:status` for live containers, private HTTP URLs, the SSH tunnel, HTTPS and certificate expiry. Check `live_state`, `route_state`, `pending.recovery`, `rollback_available` and `rollback_reason` in `--json`. An unfinished first deploy reports pending state and exits unsuccessfully. Verify public DNS and HTTPS externally. Logs can contain private data.\n")
	out.WriteString("- If a migration fails, inspect its service and logs, even on a first deploy. For the default App on production, use `forj use production ps -a` and `forj use production logs --tail 30 migrate_app`. Wait for running migrations to finish. Correct the failure and retry `forj deploy` on the same target.\n")
	out.WriteString("- `forj deploy:rollback` restores a compatible previous release from host history. Check status first. A second rollback can undo recovery. Migration services block automatic rollback and `forj deploy:rollback` even for code-only changes. Check out a revision compatible with the current schema, verify its destination and deploy it with `--revision`.\n")
	out.WriteString("- `forj deploy:ci --target production` expects an existing CI workflow on pushes to main. Replace production with the intended target. Choose another build with `--workflow`. Use `--on push` only when deployment without a successful build is intended. Use a trusted self-hosted runner labeled `forj-deploy` with Docker, build tools and SSH access. Commit the generated workflow and `deploy.yaml`. Production uses `forj-deploy.yml` and other targets use `forj-deploy-<target>.yml`. The workflow names the target and reuses host secrets and release history.\n")
	out.WriteString("- CI ignores personal target selections and cannot set or clear them. For unattended writes, name the target and confirm explicitly with `--target production --no-interaction`. Optional signed webhooks use `forj deploy:listen owner/repo` in a dedicated clean clone. Verify the listener's target and repository before enabling deliveries. Supervise this foreground process and preserve the checkout across restarts.\n")
	out.WriteString("- Use `forj host:provision USER@HOST --dry-run` for a live host check. Installing just the Compose plugin leaves Docker access unchanged. For a new Engine install, use root or passwordless sudo with `--provision --grant-docker-access`. Request explicit approval before giving a user root-equivalent Docker group access.\n")
	out.WriteString("- Inspect `.goforj.yml`, the owning App, nearby packages, and `forj` command help before changing framework structure.\n")
	out.WriteString("- Before hand-writing a controller, command, job, schedule, event, subscriber, model, migration, or named queue, use the matching `forj make:*` generator when the artifact should participate in App registration.\n")
	out.WriteString("- The default App uses `forj make:<artifact> <name>`. An additional App uses `forj <app> make:<artifact> <name>`, for example `forj admin make:controller reports`.\n")
	out.WriteString("- Preview maker changes with `--dry-run` before creating or removing files. For creation, `--diff` shows proposed source edits or queue assignments. Omit both flags to apply.\n")
	out.WriteString("- When an existing cohesive package owns the behavior, use a grouped generator name so the artifact lands with its owner, for example `forj make:job invoices:receipt`; do not create category packages such as `internal/jobs` around it.\n")
	out.WriteString("- After generation, inspect the generated file and every registration or Wire file changed by the command before adding behavior. Never edit `wire_gen.go`; regenerate Wire through GoForj.\n")
	out.WriteString("- If an artifact intentionally should not be registered, inspect generator help and local conventions first, then use a manual implementation only when that ownership choice is clear.\n\n")

	out.WriteString("## Build a feature\n\n")
	out.WriteString("Follow the relevant steps for the components enabled in this App, even when Atlas MCP is unavailable. Read the installed skills for each part of the feature, including `goforj-migrations`, `goforj-add-data-resource`, `goforj-app-registration` and `goforj-add-app-command` when relevant.\n\n")
	out.WriteString(skills.DatabaseSelection + "\n\n")
	out.WriteString("1. For a new table, run `forj make:migration create_posts`. In the generated Go migration, use the schema DSL in both directions. Use `s.CreateTable` in Up and `s.DropTable(\"posts\")` in Down.\n\n")
	out.WriteString("   ```go\n   s.CreateTable(\"posts\",\n       schema.ID(\"id\"),\n       schema.Text(\"title\"),\n   )\n   ```\n\n")
	out.WriteString("   For an existing table, pair `s.AddColumn(\"posts\", schema.Text(\"visibility\").Default(\"private\"))` with `s.DropColumn(\"posts\", \"visibility\")`. Pair `s.Index` or `s.UniqueIndex` with `s.DropIndex`. Use `schema.ForeignID` with `References` for child tables. See `goforj-migrations` for composite indexes, named constraints and engine limits. Do not write raw SQL for these operations. Reserve `s.SQL` for operations the DSL cannot express. Check `go doc goforj.dev/schema.Editor` first and explain the unsupported operation above each SQL call. Keep supported steps in the DSL even during backfills.\n")
	out.WriteString("2. Confirm the target App and development connection. Preview with `forj migrate --dry-run`, then apply with `forj migrate`. Scope both commands in multi-App Projects because unqualified migrate covers all streams. For an existing table, start by inspecting its schema.\n")
	out.WriteString("3. " + skills.NativeModels + "\n")
	out.WriteString("4. Pass dependencies through constructors. `NewService(db orm.DB)` receives the shared session and `NewAddCmd(service *Service)` and `NewController(service *Service)` share the service. Register `posts.NewService` in `appSet` in the owning App's `wire/inject_services_app.go`. Never construct these dependencies in Run or a handler.\n")
	out.WriteString("5. For a CLI entry point, run `forj make:command posts:add`. In `Define(cmd *command.Command)`, set `cmd.Name(\"posts:add\")` and bind fields with `cmd.Arg(&c.Title)` or `cmd.Flag(&c.DryRun)`. In `Run(ctx context.Context) error`, pass ctx to the service and report the result. Check `commands.go` and `wire/inject_cmd_app.go`.\n")
	out.WriteString("6. For HTTP, run `forj make:controller posts`. " + skills.HTTPHandlerDesign + " Pass `ctx.Context()` to the service. Check `routes.go` and `wire/inject_http_controllers_app.go`.\n")
	out.WriteString("7. Run `forj build` to regenerate Wire. For a command, check `forj posts:add --help` and run it with test data. For HTTP, check `forj route:list` and exercise the route. Use `forj run <command>` if a native CLI command shadows the App command.\n\n")

	out.WriteString("## Framework task guide\n\nRead each matching skill if installed. Check the owning App's components and pinned APIs before using a recipe. Examples use the default App.\n")
	for _, guide := range skills.FrameworkGuides() {
		fmt.Fprintf(&out, "\n### `%s`\n\n", guide.Name)
		for _, topic := range guide.Topics {
			fmt.Fprintf(&out, "- [%s](https://goforj.dev/%s) %s\n", topic.Title, topic.Path, topic.Action)
		}
	}
	out.WriteString("\n")
	writeLibraryGuide(&out, p)

	out.WriteString("## Ownership\n\n")
	out.WriteString("- Keep `app/` focused on App composition and transport registration. Put shared implementation and domain behavior in focused packages under `internal/`.\n")
	out.WriteString("- Keep packages as flat, self-contained, and portable as practical. Start with one cohesive package for a responsibility and add files within it. Create a subpackage only when it has a cohesive API and can stand on its own; avoid Java/PHP-style category nesting such as `services`, `handlers`, `models`, `types`, or `utils` merely to sort code.\n")
	out.WriteString("- Keep controllers, commands, jobs, and schedules thin; invoke services for application behavior.\n")
	out.WriteString("- Register application service constructors in the owning App's `wire/inject_services_app.go`; keep controller, command, job, and subscriber Wire sets focused on those adapter providers.\n")
	out.WriteString("- Use `forj resources:list` and `forj resources:show queue reports` to inspect Project configuration offline. For a named App, put its name after `forj`. Add `--check` only to query the running App on localhost.\n")
	out.WriteString("- For a named cache, queue, or storage, use its generator, inject the resource manager into the owning service, and resolve the generated named accessor there.\n")
	out.WriteString("- Compose typed queries in the service and pass the caller's context to execution. Use the transaction session passed to the innermost callback. Run one query at a time on that session.\n")
	out.WriteString("- Treat generated registration points as in-use framework code: preserve the generated integration unless the requested design deliberately replaces it.\n\n")

	out.WriteString("## Evidence And Validation\n\n")
	out.WriteString("- Prefer local configuration, generated source, CLI inspection commands, and focused tests as evidence for how this Project works.\n")
	out.WriteString("- Check go.mod before reading settings. With goforj.dev/env/v3, use env.Get with a typed default, env.Get(scope.Key(key), fallback) for scoped values, and env.MustGet[T] for required startup settings. Keep existing v2 Projects on their installed API.\n")
	out.WriteString("- Use Atlas project inspection and version-aware documentation when available. Otherwise consult the documentation matching the Project's GoForj version at `https://goforj.dev`; ask before inventing a convention when local and documented evidence are insufficient.\n")
	out.WriteString("- If the requested execution primitive, owning App, or package boundary remains ambiguous, inspect read-only evidence and ask the user before running generators, builds, or other commands that mutate Project state.\n")
	out.WriteString("- Run focused tests for changed packages, then the Project's relevant GoForj build or broader test command.\n")
	out.WriteString("- Keep MCP and Atlas operations read-only unless an explicit write feature is added later.\n")
	out.WriteString("- For GoForj framework validation renders, use `/tmp`, never the GoForj repo directory.\n\n")
	out.WriteString("## Capturing Project Knowledge\n\n")
	out.WriteString("- When the user teaches a durable repo-specific convention, workflow, command, or review expectation, briefly ask whether it should become a project-owned Atlas skill in `.ai/skills/<name>/SKILL.md`.\n")
	out.WriteString("- Suggest this only for patterns likely to matter again; do not suggest skills for one-off preferences or temporary debugging steps.\n")
	out.WriteString("- Keep project-owned skills short, specific, and focused on what agents should do differently in this codebase.\n\n")

	out.WriteString("## Apps\n\n")
	for _, app := range p.Apps {
		label := app.Name
		if app.Default {
			label += " (default)"
		}
		fmt.Fprintf(&out, "- `%s`: runtimes `%s`\n", label, strings.Join(app.Runtimes, "`, `"))
	}

	return strings.TrimSpace(out.String())
}

// fallback keeps generated guidance readable when GoForj supplies partial discovery data.
func fallback(value string, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}

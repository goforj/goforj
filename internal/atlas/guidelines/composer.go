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
		fmt.Fprintf(&out, "Before editing the UI, read `%s` when available. Start in the owning App's `cmd/<app>/frontend/` directory. %s\n\n", name, guidance)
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
	out.WriteString("- In a development checkout, `forj up` starts only the selected Compose services. `forj dev` runs the full development session.\n")
	out.WriteString("- From the Project root, use `forj deploy --dry-run` to preview the target, App roles, databases, migrations and routing offline. Add `--json` for automation. Overrides can change the generated plan.\n")
	out.WriteString("- Only publish explicitly requested TCP or UDP ports. Preview with `forj deploy --dry-run --publish 9000:game:7000/udp` for an App named game. Ports bind to all host IPv4 interfaces by default. Repeat `--publish` for the full set, omit it to reuse saved mappings or use `--publish none` to withdraw them. The App handles encryption. Forwarding TCP to an HTTP port bypasses managed HTTPS and remains public after `forj deploy:unroute`.\n")
	out.WriteString("- On the first interactive `forj deploy`, choose SSH or the active Docker context and optionally a domain for the default HTTP App. Review host changes before approving installation. For unattended deployments, specify the target explicitly or verify the saved destination before using `--no-interaction`.\n")
	out.WriteString("- Ship source edits with `forj deploy` from the Project root. It generates production Compose and skips CLI-only Apps. Check the saved host and schema compatibility before deploying. Generated migrations run before App replacement.\n")
	out.WriteString("- If a removed or renamed App is still running, verify the listed containers before stopping them. Preserve volumes and unrelated Compose services. Use `forj use production -- logs about` for an App named logs.\n")
	out.WriteString("- For a portable Linux bundle, run `forj deploy:render` and transfer the listed paths from `deploy/production/` privately. In the copied directory, `forj up` starts a matching release. Run `forj deploy` there to build the bundle and replace a different release.\n")
	out.WriteString("- When replacing a standalone bundle that published TCP or UDP ports, include the full mapping list in the render. To close them all, render without mappings and run `forj deploy --publish none` in the new bundle on the host.\n")
	out.WriteString("- Back up `deploy/production/.env` privately. Restore the original file before deploying or rendering an existing stack from a fresh checkout. Offline previews and renders cannot check the host's data volumes. Use a distinct Project name for a separate stack. To switch between PostgreSQL and MariaDB, migrate the data to a new database first.\n")
	out.WriteString("- When replacing a host, restore app data and databases before deploying. Restore `forj-ingress-data` only for the whole GoForj Ingress host. It contains routes and private keys for all Projects. Check a known record and verify public HTTPS after recovery.\n")
	out.WriteString("- After a portable render, `forj use production up` can reuse the saved release to keep managed HTTPS connected if the production settings still match. Use `forj deploy` from the Project root to publish changes.\n")
	out.WriteString("- Use `forj deploy --ingress external` for an existing container proxy. Apps keep their environment and expose HTTP on the Compose network. Check saved TCP mappings separately.\n")
	out.WriteString("- `forj deploy --domain NAME` starts native GoForj Ingress on ports 80 and 443 on a fresh host or reuses the host's managed proxy. Use `forj deploy --domain NAME --ingress native` to require standard Go or `forj deploy --domain NAME --ingress pooled` for pooled HTTP/1.1 with method and connection limits. Changing engines requires a separate host-wide migration. Use `forj deploy:unroute` from the current checkout to withdraw HTTPS. If requests are still draining, leave the network connected and retry the same command. Check DNS, port availability and the saved host and domain before deploying.\n")
	out.WriteString("- Automatic HTTPS needs no Project settings beyond the domain. On a new managed Go proxy, optional TLS policy lives in `/etc/forj/ingress.yml` on the Docker host. Keep DNS tokens and certificate keys out of the Project and its production environment.\n")
	out.WriteString("- During an HTTP-only update, GoForj Ingress can serve a temporary handoff container. If draining times out, leave both containers running and check `forj deploy:status`. When requests finish, retry the interrupted command, either `forj deploy` or `forj deploy:rollback`, from the same checkout. A single HTTP App can switch after its generated migration succeeds. Keep the schema compatible with both versions. Projects with migrations across multiple Apps or a Compose override use ordinary replacement.\n")
	out.WriteString("- Use `forj deploy:status` for live containers, private HTTP URLs, the SSH tunnel, HTTPS and certificate expiry. Check `live_state`, `route_state`, `rollback_available` and `rollback_reason` in `--json`. Control services from the checkout or bundle that deployed the live release. Verify public DNS and HTTPS externally. Logs can contain private data.\n")
	out.WriteString("- From the same source checkout, `forj deploy:rollback` restores a compatible previous deployment. Check the printed readiness URL or use `forj deploy:status` if the address lookup fails. A second rollback can undo the recovery. GoForj checks the saved App's roles before a managed HTTPS handoff. Migration services, changed overrides and changed production environment files prevent automatic recovery.\n")
	out.WriteString("- `forj deploy:ci` expects a push workflow named CI on main. Run it in the Project directory. The workflow goes at the Git repository root. Use `--workflow` to select an existing build by name. Use `--on push` only when deployment without a successful build is intended. Store the complete production file in `FORJ_PRODUCTION_ENV`, including passwords for all managed databases. Set `FORJ_DOMAIN` for managed HTTPS.\n")
	out.WriteString("- A fresh CI checkout has no previous build for automatic rollback. To retain release history, prepare a clean dedicated production clone with `forj deploy --host USER@HOST --revision \"$(git rev-parse HEAD)\"` before running `forj deploy:listen owner/repo`. Signed events can fast-forward that clone and run deployments.\n")
	out.WriteString("- Use `forj host:provision USER@HOST --dry-run` for a live host check. Installing just the Compose plugin leaves Docker access unchanged. Use `--grant-docker-access` only when the login should receive root-equivalent Docker group access.\n")
	out.WriteString("- List targets offline with `forj use`. For automation, run a single command such as `forj use production ps`. A target alone opens an interactive console. Check for `forj.deploy.yml` before running commands. Use `forj --help` there or `forj use production --help` in the source checkout for offline stack help. App commands run in a ready container. Verify the target before `down`. If the saved Docker daemon differs, check the SSH alias, `docker context show` and `DOCKER_HOST`.\n")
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

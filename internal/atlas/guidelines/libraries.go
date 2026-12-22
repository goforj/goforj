package guidelines

import (
	"fmt"
	"slices"
	"strings"

	"goforj.dev/internal/atlas/project"
	"goforj.dev/internal/atlas/skills"
	"goforj.dev/internal/coredeps"
	"golang.org/x/mod/module"
	"golang.org/x/mod/semver"
)

// library pairs a task with a public import, a checked example and a related Atlas skill.
type library struct {
	name, page, pkg, task, example, skill string
}

// libraryGuide uses public package names even when the docs URL follows a different convention.
var libraryGuide = []library{
	{"Command", "command", "goforj.dev/command", "Bind a generated command argument in Define", `cmd.Arg(&c.Title)`, "add-app-command"},
	{"Console", "console", "goforj.dev/console", "Report a completed CLI operation", `console.Success("Post published")`, "add-app-command"},
	{"Wire", "wire", "github.com/goforj/wire", "Register service constructors in the existing appSet", `wire.NewSet(NewService)`, "app-registration"},
	{"Env", "env", "goforj.dev/env/v3", "Read a typed setting at startup", `port := env.Get("PORT", 8080)`, "app-registration"},
	{"Web", "web", "goforj.dev/web", "Return JSON from a thin HTTP handler", `return ctx.JSON(http.StatusCreated, post)`, "add-http-route"},
	{"Validation", "validation", "goforj.dev/validation/input", "Select writable JSON fields and bind the request", `createPost := input.Define(func(p *Post, r *input.Rules) { r.Field(&p.Title).NotBlank().MaxLen(200) })
post, err := web.BindValid(ctx, createPost)`, "add-http-route"},
	{"HTTP client", "httpclient", "goforj.dev/httpclient", "Fetch typed JSON with an injected client", `posts, err := client.Get[[]Post](ctx, "/posts")`, "app-registration"},
	{"Cache", "cache", "goforj.dev/cache", "Read a typed value and distinguish a miss", `post, found, err := cache.Get[Post](ctx, store, key)`, "add-data-resource"},
	{"Storage", "storage", "goforj.dev/storage", "Write bytes through a configured disk", `err := disk.Put(ctx, "exports/posts.csv", data)`, "add-data-resource"},
	{"SQLite", "sqlite", "goforj.dev/sqlite", "Open an isolated test database. Reuse App connections in services", `db, err := sql.Open(sqlite.DriverName, ":memory:")`, "database-and-data-access"},
	{"Search", "search", "goforj.dev/search", "Query a provisioned index", `result, err := index.Search(ctx, search.Query{Text: term})`, "catalog-search"},
	{"Queue", "queue", "goforj.dev/queue", "Enqueue a typed payload with the generated job definition", `err := SendReceiptJob.Enqueue(ctx, dispatcher, SendReceipt{ID: id})`, "add-job"},
	{"Scheduler", "scheduler", "goforj.dev/scheduler/v2", "Schedule a service method in the App schedule", `schedule.Cron("0 9 * * *").Do(service.Report)`, "add-schedule"},
	{"Events", "events", "goforj.dev/events", "Publish a fact to subscribers", `err := bus.Publish(ctx, PostPublished{ID: id})`, "add-event-workflow"},
	{"Workflow", "workflow", "goforj.dev/workflow", "Checkpoint a repeatable step in a durable run", `err := run.Do("request review", service.RequestReview)`, "app-architecture"},
	{"Mail", "mail", "goforj.dev/mail", "Send email with the configured mailer", `err := mailer.Message().To(email, name).Subject("Welcome").Text(body).Send(ctx)`, "notification-delivery"},
	{"Notification", "notification", "goforj.dev/notification", "Send a plain message to a configured destination", `err := sender.Send(ctx, notification.Message{Title: "Published", Body: title})`, "notification-delivery"},
	{"Feature", "feature", "goforj.dev/feature", "Evaluate a rollout after authorization", `enabled := flags.For(feature.Target{Key: tenantID}).Enabled(ctx, "checkout-v2")`, "feature-rollouts"},
	{"Metrics", "metrics", "goforj.dev/metrics", "Register a counter once and increment it per success", `published := registry.MustCounter(metrics.Descriptor{Name: "posts_published", Help: "Published posts"})
published.Inc()`, "observability"},
	{"Secret", "secret", "goforj.dev/secret", "Read a configured value via secret.Reader without logging it", `value, err := reader.Get(ctx, "SERVICE_TOKEN")`, "app-registration"},
	{"Crypt", "crypt", "goforj.dev/crypt/v2", "Round-trip an encrypted field with the original type", `sealed, err := crypt.Encrypt(note)
plain, err := crypt.Decrypt[string](sealed)`, "database-and-data-access"},
	{"Process", "process", "goforj.dev/process", "Run a subprocess and check both err and result.ExitCode", `result, err := process.Run(ctx, "go", "version")`, "runtime-workflows"},
	{"Collection", "collection", "goforj.dev/collection/v4", "Filter a typed slice", `published := collection.New(posts).Filter(func(p Post) bool { return p.Published })`, "go-package-design"},
	{"Strings", "strings", "goforj.dev/str/v3", "Format a human-readable heading", `title := str.Of("recent_posts").Headline().String()`, "go-package-design"},
	{"GoDump", "godump", "goforj.dev/godump", "Inspect non-sensitive values during local debugging", `text := godump.DumpStr(ids)`, "debug-runtime"},
	{"Atlas", "atlas", "", "Check agent guidance and MCP readiness from the Project root", "forj atlas:doctor", "debug-runtime"},
}

// writeLibraryGuide keeps every library discoverable while distinguishing dependencies from optional tools.
func writeLibraryGuide(out *strings.Builder, p project.Project) {
	out.WriteString("## GoForj library conventions\n\nPrefer these packages for matching tasks. Check the owning App, its enabled components and `go.mod` before adding dependencies. Verify calls with `go doc <import-path>.<symbol>` from the Project root. Prefer local APIs over examples from a different version.\n\n")
	out.WriteString("Use injected services and generated resource accessors. Handle each error before the next call. For HTTP input, set server-owned fields after binding. Read the named skill when installed.\n\n")
	enabled := skills.RecommendedNames(p)
	var current, other strings.Builder
	for _, lib := range libraryGuide {
		path, version, declared := resolveImport(lib.pkg, p.Requirements)
		target := &other
		example := lib.example
		pkg := "`" + path + "`"
		if lib.pkg == "" {
			target = &current
			pkg = "forj CLI"
		} else if declared {
			target = &current
			if version != "" {
				pkg += " " + version
			}
			if path != lib.pkg || needsLocalCheck(modulePath(lib.pkg), version) {
				example = "go doc " + path
			}
		}
		if lib.page == "validation" {
			// BindValid spans two independently versioned modules.
			webPath, webVersion, found := resolveImport("goforj.dev/web", p.Requirements)
			pkg += " and `" + webPath + "`"
			if found && (webPath != "goforj.dev/web" || needsLocalCheck(webPath, webVersion)) {
				example = "go doc " + path + "\ngo doc " + webPath
			}
		}
		skill := "goforj-" + lib.skill
		if !slices.Contains(enabled, skill) {
			skill = "goforj-app-architecture"
		}
		fmt.Fprintf(target, "| [%s](https://goforj.dev/%s) | %s | %s | `%s` | `%s` |\n", lib.name, lib.page, lib.task, pkg, strings.ReplaceAll(example, "\n", "` then `"), skill)
	}
	const header = "| Library docs | When to use | Import or tool | Example or local check | Related skill |\n| --- | --- | --- | --- | --- |\n"
	out.WriteString("### Project modules and CLI\n\n" + header + current.String() + "\n")
	if other.Len() > 0 {
		out.WriteString("### Other libraries\n\nThese modules were not found in this Project's requirements. Check whether the task needs them before changing the stack.\n\n" + header + other.String() + "\n")
	}
}

// needsLocalCheck avoids recommending current examples for unverified replacements or older versions.
func needsLocalCheck(path, version string) bool {
	return version == "" || semver.Compare(version, exampleVersion(path)) < 0
}

// exampleVersion records verified example versions and otherwise follows framework pins.
func exampleVersion(path string) string {
	// Web's indexing changes do not affect the JSON and BindValid examples.
	if path == "goforj.dev/web" {
		return "v0.13.0"
	}
	if version, ok := coredeps.VersionFor(path); ok {
		return version
	}
	switch path {
	case "goforj.dev/collection/v4":
		return "v4.1.0"
	case "goforj.dev/process":
		return "v0.6.0"
	case "goforj.dev/secret", "goforj.dev/workflow":
		return "v0.2.0"
	}
	return ""
}

// modulePath maps the public input subpackage to the module that versions it.
func modulePath(pkg string) string { return strings.TrimSuffix(pkg, "/input") }

// resolveImport avoids suggesting an import migration when a Project still uses a prior module path.
func resolveImport(pkg string, requirements map[string]string) (string, string, bool) {
	path := modulePath(pkg)
	if version, ok := requirements[path]; ok {
		return pkg, version, true
	}
	base := libraryName(path)
	var matches []string
	for name := range requirements {
		if libraryName(name) == base {
			matches = append(matches, name)
		}
	}
	if len(matches) == 0 {
		return pkg, "", false
	}
	slices.Sort(matches)
	return matches[0], requirements[matches[0]], true
}

// libraryName matches earlier major versions and the former GitHub module prefix.
func libraryName(path string) string {
	base, _, _ := module.SplitPathVersion(path)
	return strings.TrimPrefix(strings.TrimPrefix(base, "github.com/goforj/"), "goforj.dev/")
}

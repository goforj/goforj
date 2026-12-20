//go:build integration

package forj

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"goforj.dev/internal/coredeps"
	"goforj.dev/internal/testkit"
	"goforj.dev/project"
)

// TestRenderedAppTestkit verifies that an app owner can use the generated harnesses with plain Go tests.
func TestRenderedAppTestkit(t *testing.T) {
	testkit.UsePublishedIntegrationForj(t)
	root := t.TempDir()
	dir := filepath.Join(root, "project")
	forj := testkit.EnsureIntegrationForjBinary(t)
	env := testkit.ProcessGoEnv(testkit.EnsureIntegrationToolsDir(t), fixtureBuildEnv())
	run := func(dir, executable string, args ...string) {
		t.Helper()
		if output, err := runAppTestkitCommand(t, dir, env, executable, args...); err != nil {
			t.Fatalf("%s %v: %v\n%s", filepath.Base(executable), args, err, output)
		}
	}
	run(root, forj, "new", "--no-interaction", "--name=Testkit", "--module=example.com/app-testkit",
		"--path="+dir, "--components=web_api,metrics", "--atlas=skip")
	run(dir, forj, "make:app", "admin", "--components", "web-api,database-sqlite,events")
	run(dir, "go", "test", "-count=1", "./internal/testing/...")
	module, err := runAppTestkitCommand(t, dir, env, "go", "list", "-m", "-f", "{{if .Replace}}replaced{{else}}downloaded{{end}}", "goforj.dev")
	if err != nil || strings.TrimSpace(module) != "downloaded" {
		t.Fatalf("check generated Project framework module: %v\n%s", err, module)
	}
	verifyAppTestkitClientMigration(t, dir, forj, run)

	copyAppTestkitFixture(t, dir, "routes.go", "app/admin/routes.go")
	copyAppTestkitFixture(t, dir, "multiapp_test.go", "internal/testing/app/multiapp_test.go")
	writeAppTestkitFile(t, dir, "app/admin/wire/inject_http_controllers_app.go", `package wire
import (
	"example.com/app-testkit/app/admin"
	"github.com/goforj/wire"
)
var appHttpControllerSet = wire.NewSet(adminapp.NewReports)
`)
	writeAppTestkitFile(t, dir, "migrations/admin/default/2026_01_01_000001_reports.go",
		`package migrations
import "goforj.dev/schema"
// init includes the fixture in its connection stream.
func init() { Migrations.Add(Reports{}) }
type Reports struct{}
func (Reports) Up(s *schema.Editor) { s.SQL("CREATE TABLE reports (id INTEGER PRIMARY KEY, title TEXT NOT NULL)") }
func (Reports) Down(s *schema.Editor) { s.DropTable("reports") }
`)
	writeAppTestkitFile(t, dir, "migrations/app/default/2026_01_01_000001_wrong_app.go",
		`package migrations
import "goforj.dev/schema"
// init includes the fixture in its connection stream.
func init() { Migrations.Add(WrongApp{}) }
type WrongApp struct{}
func (WrongApp) Up(s *schema.Editor) { s.SQL("CREATE TABLE wrong_app (id INTEGER PRIMARY KEY)") }
func (WrongApp) Down(s *schema.Editor) { s.DropTable("wrong_app") }
`)
	run(dir, forj, "render")
	run(dir, "go", "test", "-count=1", "./...")
	dependencies, err := runAppTestkitCommand(t, dir, env, "go", "list", "-deps", "./cmd/app", "./cmd/admin")
	if err != nil || strings.Contains(dependencies, "example.com/app-testkit/internal/testhttp") ||
		strings.Contains(dependencies, "goforj.dev/testing/testhttp") ||
		strings.Contains(dependencies, "github.com/imroc/req/v3") ||
		strings.Contains(dependencies, "example.com/app-testkit/internal/testing/") {
		t.Fatalf("check production dependencies: %v\n%s", err, dependencies)
	}

	sentinel := filepath.Join(root, "developer.db")
	isolatedEnv := testkit.WithEnvOverrides(env, map[string]string{
		"FORJ_APP":                 "app",
		"FORJ_COMMAND_PREFIX":      "forj",
		"DB_SQLITE_DATABASE":       sentinel,
		"DB_ADMIN_SQLITE_DATABASE": sentinel,
	})
	if output, err := runAppTestkitCommand(t, dir, isolatedEnv, "go", "test", "-race", "-count=3", "./internal/testing/..."); err != nil {
		t.Fatalf("parallel App tests: %v\n%s", err, output)
	}
	if _, err := os.Stat(sentinel); !os.IsNotExist(err) {
		t.Fatalf("tests touched the configured SQLite file: stat error %v", err)
	}

	failureDir := filepath.Join(root, "failed-boot")
	if err := os.Mkdir(failureDir, 0o700); err != nil {
		t.Fatal(err)
	}
	failureEnv := testkit.WithEnvOverrides(isolatedEnv, map[string]string{
		"TESTKIT_REJECT_BOOT": "1", "TMPDIR": failureDir, "TMP": failureDir, "TEMP": failureDir,
	})
	output, err := runAppTestkitCommand(t, dir, failureEnv, "go", "test", "-count=1", "./internal/testing/app", "-run", "^TestAppTestkitBootFailure$")
	if err == nil || !strings.Contains(output, "assemble test App \"admin\": fixture provider rejected boot") {
		t.Fatalf("expected the fixture provider failure, got %v\n%s", err, output)
	}
	entries, err := os.ReadDir(failureDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("failed boot left temporary resources: %v", entries)
	}

	failureEnv = testkit.WithEnvOverrides(isolatedEnv, map[string]string{"TESTKIT_REJECT_RESPONSE": "1"})
	output, err = runAppTestkitCommand(t, dir, failureEnv, "go", "test", "-count=1", "./internal/testing/app", "-run", "^TestAppTestkitResponseFailure$")
	if err == nil || strings.Contains(output, "fixture-confidential") || strings.Contains(output, "fixture confidential") || strings.Contains(output, "panic:") {
		t.Fatalf("expected a redacted assertion failure, got %v\n%s", err, output)
	}
	for _, diagnosis := range []string{
		"GET response status: got 200, want 201",
		"HTTP test requests require a local path beginning with /",
		"HTTP test request paths and queries must escape whitespace",
		"encode HTTP request as JSON",
		"GET response could not be decoded as *map[string]string",
		"GET response exceeded the 1048576 byte capture limit",
	} {
		if !strings.Contains(output, diagnosis) {
			t.Fatalf("missing diagnostic %q\n%s", diagnosis, output)
		}
	}
}

// verifyAppTestkitClientMigration exercises local and framework clients through the same generated App tests.
func verifyAppTestkitClientMigration(t *testing.T, dir, forj string, run func(string, string, ...string)) {
	t.Helper()
	local := filepath.Join(dir, "internal", "testhttp")
	if _, err := os.Stat(local); !os.IsNotExist(err) {
		t.Fatalf("fresh Project contains a local HTTP client: %v", err)
	}
	copyAppTestkitFixture(t, dir, "legacy_client.go.txt", "internal/testhttp/custom_client.go")
	writeAppTestkitFile(t, dir, "internal/testhttp/owner.go", `package testhttp
// OwnerHealth reads the HTTP status through the owner's local client.
func (c *Client) OwnerHealth() int { return c.Get("/-/health").StatusCode() }
`)
	const ownerTest = "internal/testing/app/owner_test.go"
	writeAppTestkitFile(t, dir, ownerTest, `package app_test
import (
	"net/http"
	"testing"
	"example.com/app-testkit/internal/testing/app"
	"example.com/app-testkit/internal/testhttp"
)
// TestOwnerHealth keeps the local type usable through the App facade.
func TestOwnerHealth(t *testing.T) {
	var client *testhttp.Client = app.New(t).Client
	if got := client.OwnerHealth(); got != http.StatusOK { t.Fatal(got) }
}
`)
	run(dir, forj, "render")
	run(dir, "go", "test", "-count=1", "./internal/testing/...")
	if err := os.Rename(local, filepath.Join(t.TempDir(), "old-client")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, ownerTest)); err != nil {
		t.Fatal(err)
	}
	run(dir, forj, "render")
	for _, app := range []string{"app", "admin"} {
		path := filepath.Join(dir, "internal", "testing", app, "app_generated.go")
		assertProjectRendererFileContains(t, path, `"goforj.dev/testing/testhttp"`)
	}
	if _, err := os.Stat(local); !os.IsNotExist(err) {
		t.Fatalf("render recreated the archived HTTP client: %v", err)
	}
}

// copyAppTestkitFixture installs owner-written test code in the rendered project.
func copyAppTestkitFixture(t *testing.T, dir, source, destination string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "app-testkit", source))
	if err != nil {
		t.Fatal(err)
	}
	writeAppTestkitFile(t, dir, destination, string(data))
}

// writeAppTestkitFile creates a fixture source below the disposable render.
func writeAppTestkitFile(t *testing.T, dir, destination, content string) {
	t.Helper()
	path := filepath.Join(dir, filepath.FromSlash(destination))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// runAppTestkitCommand bounds subprocesses and preserves the output for failure assertions.
func runAppTestkitCommand(t *testing.T, dir string, env []string, executable string, args ...string) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, args...)
	cmd.Dir = dir
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// requireAppTestkitCommand includes the subprocess output when an upgrade step fails.
func requireAppTestkitCommand(t *testing.T, cwd string, env []string, command string, args ...string) {
	t.Helper()
	if out, err := runAppTestkitCommand(t, cwd, env, command, args...); err != nil {
		t.Fatalf("%s %v: %v\n%s", command, args, err, out)
	}
}

// TestRenderedAppTestkitCacheTransition protects imports in owner packages when an existing App adds Cache.
func TestRenderedAppTestkitCacheTransition(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "mini")
	forj := testkit.EnsureIntegrationForjBinary(t)
	env := testkit.ProcessGoEnv(testkit.EnsureIntegrationToolsDir(t), nil)
	requireAppTestkitCommand(t, root, env, forj, "new", "--no-interaction", "--name=Mini", "--module=example.com/mini",
		"--path="+dir, "--components=cli,web_api,database_sqlite", "--atlas=skip")
	const owner = `package consumer_test

import (
	"net/http"
	"testing"

	"example.com/mini/internal/testing/app"
)

// TestHealth starts independent instances of the same App in parallel.
func TestHealth(t *testing.T) {
	for _, name := range []string{"first", "second"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a := app.New(t)
			a.Get("/-/health").RequireStatus(http.StatusOK)
			a.Get("/-/ready").RequireStatus(http.StatusOK)
		})
	}
}
`
	const path = "internal/consumer/health_test.go"
	writeAppTestkitFile(t, dir, path, owner)
	requireAppTestkitCommand(t, dir, env, "go", "test", "./internal/consumer")
	config, err := os.ReadFile(filepath.Join(dir, ".goforj.yml"))
	if err != nil {
		t.Fatal(err)
	}
	updated := strings.Replace(string(config), "database_sqlite]", "database_sqlite, cache]", 1)
	if updated == string(config) {
		t.Fatal("could not add Cache to the generated component list")
	}
	writeAppTestkitFile(t, dir, ".goforj.yml", updated)
	requireAppTestkitCommand(t, dir, env, forj, "render")
	writeAppTestkitFile(t, dir, "app/routes.go", `package app

import (
	"context"
	"errors"

	"example.com/mini/internal/hello"
	"example.com/mini/internal/http"
	"example.com/mini/internal/resources/caches"
	"goforj.dev/web"
)

// ProvideRoutes checks that route resources and injected services share one test-local cache.
func ProvideRoutes(controller *hello.Controller, resources http.Resources, manager *caches.Manager) ([]web.RouteGroup, error) {
	if resources.Caches != manager || manager.Default().Driver() != "memory" {
		return nil, errors.New("expected the same in-memory cache through both paths")
	}
	ctx := context.Background()
	if _, found, err := manager.Default().GetString(ctx, "boot"); err != nil || found {
		return nil, errors.New("expected an empty cache at startup")
	}
	return []web.RouteGroup{web.NewRouteGroup("/api/v1", controller.Routes())}, manager.Default().SetString(ctx, "boot", "ready", 0)
}
`)
	requireAppTestkitCommand(t, dir, env, forj, "render")
	isolatedEnv := testkit.WithEnvOverrides(env, map[string]string{"CACHE_DRIVER": "invalid"})
	requireAppTestkitCommand(t, dir, isolatedEnv, "go", "test", "-count=2", "./internal/consumer", "./internal/testing/...")

	// Adding Jobs must retain the original test and the same route providers.
	writeAppTestkitFile(t, dir, ".goforj.yml", strings.Replace(updated, "cache]", "cache, jobs]", 1))
	requireAppTestkitCommand(t, dir, env, forj, "render")
	requireAppTestkitCommand(t, dir, env, "go", "test", "-count=1", "./internal/consumer")
	if readRenderedFile(t, dir, path) != owner {
		t.Fatal("owner test changed")
	}
}

// TestAppTestkitCacheRemoval checks the reverse transition with no remaining owner dependencies.
func TestAppTestkitCacheRemoval(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "mini")
	forj := testkit.EnsureIntegrationForjBinary(t)
	env := testkit.ProcessGoEnv(testkit.EnsureIntegrationToolsDir(t), nil)
	requireAppTestkitCommand(t, root, env, forj, "new", "--no-interaction", "--name=Mini", "--module=example.com/mini", "--path="+dir, "--components=cli,web_api,cache", "--atlas=skip")
	original := readRenderedFile(t, dir, ".goforj.yml")
	config := strings.Replace(original, ", cache]", "]", 1)
	if config == original {
		t.Fatalf("Cache missing from component list in %s", original)
	}
	writeAppTestkitFile(t, dir, ".goforj.yml", config)
	var kept []string
	for _, line := range strings.Split(readRenderedFile(t, dir, ".env.testing"), "\n") {
		if !strings.HasPrefix(strings.TrimSpace(line), "CACHE_") {
			kept = append(kept, line)
		}
	}
	writeAppTestkitFile(t, dir, ".env.testing", strings.Join(kept, "\n"))
	requireAppTestkitCommand(t, dir, env, forj, "render")
	requireAppTestkitCommand(t, dir, env, "go", "test", "-count=1", "./internal/testing/app")
}

// TestAppTestkitCacheUpgrade exercises make:app when the existing Cache package predates test isolation.
func TestAppTestkitCacheUpgrade(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "upgrade")
	forj := testkit.EnsureIntegrationForjBinary(t)
	env := testkit.ProcessGoEnv(testkit.EnsureIntegrationToolsDir(t), nil)
	requireAppTestkitCommand(t, root, env, forj, "new", "--no-interaction", "--name=Upgrade", "--module=example.com/upgrade",
		"--path="+dir, "--components=cli,web_api,cache", "--atlas=skip")
	const path = "internal/resources/caches/accessors_gen.go"
	source := readRenderedFile(t, dir, path)
	start := strings.Index(source, "// NewIsolatedManager ")
	end := strings.Index(source, "// Default ")
	if start < 0 || end <= start {
		t.Fatal("could not reconstruct the previous Cache accessors")
	}
	writeAppTestkitFile(t, dir, path, source[:start]+source[end:])
	requireAppTestkitCommand(t, dir, env, forj, "make:app", "reports", "--components", "web-api,cache")
	requireAppTestkitCommand(t, dir, env, "go", "test", "./internal/testing/app", "./internal/testing/reports")
}

// TestRenderedAppTestkitCatalog verifies the request graph with every resource and unusable deployment drivers.
func TestRenderedAppTestkitCatalog(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "catalog")
	forj := testkit.EnsureIntegrationForjBinary(t)
	env := testkit.ProcessGoEnv(testkit.EnsureIntegrationToolsDir(t), nil)
	components := []string{"cli", "web_api", "database_postgres", "auth", "oauth", "metrics", "scheduler"}
	overrides := map[string]string{"AUTH_REGISTER_REQUIRES_EMAIL_VERIFICATION": "true"}
	for _, resource := range project.ResourceCatalog() {
		overrides[resource.EnvironmentKey("driver")] = "invalid"
		if resource.Key == project.ResourceDatabase {
			continue // Select one deployment dialect above.
		}
		component := resourceComponent(t, resource)
		components = append(components, string(component))
	}
	requireAppTestkitCommand(t, root, env, forj, "new", "--no-interaction", "--name=Catalog", "--module=example.com/catalog",
		"--path="+dir, "--components="+strings.Join(components, ","), "--atlas=skip")
	setRenderedEnvValue(t, dir, "FEATURE_CHECKOUT_DRIVER", "memory")
	copyAppTestkitFixture(t, dir, "billing.go", "internal/billing/billing.go")
	copyAppTestkitFixture(t, dir, "subscribers.go", "app/wire/inject_subscribers_app.go")
	copyAppTestkitFixture(t, dir, "invoice.go", "internal/jobs/invoice.go")
	const injector = "app/wire/inject_jobs_app.go"
	bindings := readRenderedFile(t, dir, injector)
	bindings = strings.Replace(bindings, "func registerJobHandlers(", `func registerJobHandlers(
		resources jobs.Resources,`, 1)
	bindings = strings.Replace(bindings, "return &jobHandlerRegistration{}", `jobs.InvoiceJob.Register(queueManager, jobs.SendInvoice(resources.Mail.Default()))
	return &jobHandlerRegistration{}`, 1)
	writeAppTestkitFile(t, dir, injector, bindings)
	copyAppTestkitFixture(t, dir, "catalog_test.go", "internal/consumer/catalog_test.go")
	copyAppTestkitFixture(t, dir, "assertions_test.go", "internal/testing/app/assertions_test.go")
	writeAppTestkitFile(t, dir, "app/search.go", `package app

import "goforj.dev/search"

// SearchDefinitions configures a real schema for the isolated index.
func SearchDefinitions() map[string]search.Definition {
	return map[string]search.Definition{"catalog": {Name: "catalog", Fields: []search.Field{{Name: "description", Type: search.TextField, Searchable: true}}}}
}
`)
	routes := readRenderedFile(t, dir, "app/routes.go")
	routes = strings.Replace(routes, "import (", `import (
		"errors"
		"example.com/catalog/internal/billing"
		"example.com/catalog/internal/resources/eventbus"
		"example.com/catalog/internal/resources/storages"
		"example.com/catalog/internal/runtime"
		"goforj.dev/orm"
		"goforj.dev/queue"
		"time"
	`, 1)
	routes = strings.Replace(routes, "func ProvideRoutes(", `func ProvideRoutes(
		dispatcher queue.Dispatcher,
		clock runtime.Clock,
		disks *storages.Manager,
		db orm.DB,
		events *eventbus.Manager,
	`, 1)
	routes = strings.Replace(routes, "return routes.Groups()", `protected.Mount([]web.Route{web.NewRoute("POST", "/enqueue", func(c web.Context) error {
		user := authapp.CurrentUser(c)
		if c.Request().URL.Query().Get("owner") != user.Username {
			return c.NoContent(403)
		}
		if err := billing.Request(c.Context(), db, dispatcher, events.Default(), user.ID); err != nil {
			if errors.Is(err, billing.ErrDispatch) {
				return c.NoContent(503)
			}
			return err
		}
		receipt := []byte(clock.Now().Format(time.RFC3339))
		if err := disks.Default().Put(c.Context(), "receipt.txt", receipt); err != nil {
			return err
		}
		return c.NoContent(202)
	})})
	return routes.Groups()`, 1)
	writeAppTestkitFile(t, dir, "app/routes.go", routes)
	requireAppTestkitCommand(t, dir, env, forj, "render")
	requireAppTestkitCommand(t, dir, testkit.WithEnvOverrides(env, overrides), "go", "test", "-count=2", "./internal/consumer", "./internal/testing/app")
}

// resourceComponent keeps new resource families in the rendered test without a separate fixture list.
func resourceComponent(t *testing.T, resource project.ResourceDefinition) project.ComponentKey {
	t.Helper()
	for _, component := range project.ComponentCatalog() {
		var selected project.Components
		selected.SetEnabled(component.Key, true)
		if resource.AppliesTo(selected) {
			return component.Key
		}
	}
	t.Fatalf("no component enables %s", resource.Key)
	return ""
}

// TestMakeAppUpgrades shares a published CLI but isolates each upgrade trigger.
// Combining stale dependencies and missing runtime code could mask a missed refresh.
func TestMakeAppUpgrades(t *testing.T) {
	testkit.UsePublishedIntegrationForj(t)
	forj := testkit.EnsureIntegrationForjBinary(t)
	env := testkit.ProcessGoEnv(testkit.EnsureIntegrationToolsDir(t), nil)
	newDesk := func(t *testing.T, components string) string {
		t.Helper()
		root := t.TempDir()
		dir := filepath.Join(root, "desk")
		requireAppTestkitCommand(t, root, env, forj, "new", "--no-interaction",
			"--name=Desk", "--module=example.com/desk", "--path="+dir,
			"--components="+components, "--atlas=skip")
		return dir
	}

	t.Run("runtime clock", func(t *testing.T) {
		dir := newDesk(t, "cli")
		const path = "internal/runtime/runtime.go"
		_, legacy, ok := strings.Cut(readRenderedFile(t, dir, path), "// RuntimeIdentity ")
		if !ok {
			t.Fatal("missing shared runtime declarations")
		}
		writeAppTestkitFile(t, dir, path, "package runtime\n\nimport \"context\"\n\n// RuntimeIdentity "+legacy)
		requireAppTestkitCommand(t, dir, env, forj, "make:app", "reports", "--components", "cli")
		requireAppTestkitCommand(t, dir, env, "go", "test", "-count=1", "./cmd/...")
	})

	t.Run("test modules", func(t *testing.T) {
		dir := newDesk(t, "cli,web_api,mail")
		checkMail := func(want string) {
			t.Helper()
			got, err := runAppTestkitCommand(t, dir, env, "go", "list", "-m", "-f", "{{.Version}}", "goforj.dev/mail")
			if err != nil || strings.TrimSpace(got) != want {
				t.Fatalf("selected Mail version = %s, want %s (error %v)", strings.TrimSpace(got), want, err)
			}
		}
		requireAppTestkitCommand(t, dir, env, "go", "mod", "edit", "-require=goforj.dev/mail@v0.4.0")
		requireAppTestkitCommand(t, dir, env, "go", "mod", "tidy")
		checkMail("v0.4.0")
		requireAppTestkitCommand(t, dir, env, forj, "make:app", "reports", "--components", "web-api,mail")
		checkMail(coredeps.MustVersionFor("goforj.dev/mail"))
		requireAppTestkitCommand(t, dir, env, "go", "test", "-count=1", "./internal/testing/...")
	})
}

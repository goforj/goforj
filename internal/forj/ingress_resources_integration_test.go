//go:build integration

package forj

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"goforj.dev/internal/testkit"
	"goforj.dev/project"
)

// TestRenderedIngressResources exercises the typed carriers in a mixed-App Project.
func TestRenderedIngressResources(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"admin", "billing"} {
		if err := writeConventionalAppMarker(root, name); err != nil {
			t.Fatal(err)
		}
	}
	full := project.Components{
		CLI: true, WebAPI: true, Cache: true, Jobs: true, DatabaseSQLite: true,
		Events: true, Feature: true, Mail: true, Notification: true, Search: true, Storage: true,
	}
	preserved := map[string]string{
		"internal/http/request.go": "package http\n\nconst appOwnedRequest = true\n",
		"internal/jobs/context.go": "package jobs\n\nconst appOwnedJobContext = true\n",
		"internal/cmd/context.go":  "package cmd\n\nconst appOwnedCommandContext = true\n",
	}
	for file, source := range preserved {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, file)), 0755); err != nil {
			t.Fatal(err)
		}
		writeIngressFixture(t, root, file, source)
	}
	queueEnv := map[string]string{
		"QUEUE_DRIVER":               "sync",
		"ADMIN_QUEUE_DRIVER":         "sync",
		"QUEUE_SUPPORTED_DRIVERS":    "sync",
		"QUEUE_EXPORTS_DRIVER":       "sync",
		"ADMIN_QUEUE_EXPORTS_DRIVER": "sync",
	}
	testkit.RenderProjectWithForj(t, root, testkit.RenderProjectRequest{
		Config: project.Config{
			ProjectName: "Ingress Resources", GoModuleName: "example.com/ingressresources",
			Render: project.RenderConfig{Components: full},
			Apps: map[string]project.AppConfig{
				"admin":   {Components: full},
				"billing": {Components: project.Components{CLI: true, WebAPI: true}},
			},
		},
		EnvOverrides: queueEnv,
	})
	for file, source := range preserved {
		if got := readRenderedFile(t, root, file); got != source {
			t.Fatalf("render replaced App-owned file %s", file)
		}
	}
	if err := testkit.ReplaceOrAppendEnvValues([]string{filepath.Join(root, ".env")}, queueEnv); err != nil {
		t.Fatal(err)
	}
	generateRenderedProject(t, root, queueEnv)
	queueAccessors := "internal/resources/queues/accessors_gen.go"
	before := readRenderedFile(t, root, queueAccessors)
	generateRenderedProject(t, root, queueEnv)
	if readRenderedFile(t, root, queueAccessors) != before {
		t.Fatal("queue accessor generation changed on a second pass")
	}

	for _, dir := range []string{"app", "app/admin", "app/billing"} {
		commands := filepath.Join(dir, "commands.go")
		source := readRenderedFile(t, root, commands)
		source = strings.Replace(source, "type Commands struct {", "type Commands struct {\n\tIngressProbe IngressProbe", 1)
		source = strings.Replace(source, "return []command.Definition{", "return []command.Definition{&r.IngressProbe,", 1)
		writeIngressFixture(t, root, commands, source)
		pkg := strings.SplitN(source[strings.Index(source, "package "):], "\n", 2)[0]
		writeIngressFixture(t, root, filepath.Join(dir, "ingress_probe.go"), pkg+"\n"+ingressProbeCommand)
		probe := ingressActiveProbe
		fullResources := dir != "app/billing"
		if !fullResources {
			probe = ingressDisabledProbe
		}
		wireIngressFixture(t, root, dir, fullResources)
		writeIngressFixture(t, root, filepath.Join(dir, "wire/ingress_test.go"), probe)
	}

	command := exec.CommandContext(t.Context(), "go", "test", "./app/wire", "./app/admin/wire", "./app/billing/wire", "-run", "^TestIngressResources$", "-count=1")
	command.Dir = root
	command.Env = testkit.IntegrationGoProcessEnv(t, map[string]string{
		"GOWORK":       "off",
		"QUEUE_DRIVER": "sync",
		"CACHE_DRIVER": "memory",
	})
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("generated ingress tests: %v\n%s", err, output)
	}

	index := exec.CommandContext(t.Context(), testkit.EnsureIntegrationForjBinary(t), "build:api-index", "--strict")
	index.Dir = root
	index.Env = command.Env
	if output, err := index.CombinedOutput(); err != nil {
		t.Fatalf("index typed ingress routes: %v\n%s", err, output)
	}
	manifest := readRenderedFile(t, root, "build/api_index.json")
	for _, evidence := range []string{"/api/v1/ingress/:id", `"function": "ingressRoute"`, `"type_name": "IngressResult"`} {
		if !strings.Contains(manifest, evidence) {
			t.Fatalf("typed route contract lacks %q", evidence)
		}
	}
}

// TestAddingAppUpgradesIngressCarriers checks that adding an App refreshes shared carriers on an older Project.
func TestAddingAppUpgradesIngressCarriers(t *testing.T) {
	root := t.TempDir()
	components := project.Components{CLI: true, WebAPI: true, Jobs: true, Cache: true}
	testkit.RenderProjectWithForj(t, root, testkit.RenderProjectRequest{
		Config: project.Config{
			ProjectName: "Ingress Upgrade", GoModuleName: "example.com/ingressupgrade",
			Render: project.RenderConfig{Components: components},
		},
	})
	for _, templatePath := range ingressTemplates(components) {
		if err := os.Remove(filepath.Join(root, strings.TrimSuffix(templatePath, ".tmpl"))); err != nil {
			t.Fatal(err)
		}
	}
	makeApp := exec.CommandContext(t.Context(), testkit.EnsureIntegrationForjBinary(t), "make:app", "operations", "--components", "cli")
	makeApp.Dir = root
	makeApp.Env = testkit.IntegrationGoProcessEnv(t, map[string]string{"GOWORK": "off"})
	if output, err := makeApp.CombinedOutput(); err != nil {
		t.Fatalf("add App to older render: %v\n%s", err, output)
	}
	for _, templatePath := range ingressTemplates(components) {
		readRenderedFile(t, root, strings.TrimSuffix(templatePath, ".tmpl"))
	}
}

// wireIngressFixture checks that existing App registration hooks can request the typed resources from Wire.
func wireIngressFixture(t *testing.T, root, dir string, fullResources bool) {
	t.Helper()

	routes := filepath.Join(dir, "routes.go")
	routeSource := readRenderedFile(t, root, routes)
	routeSource = strings.Replace(routeSource, "import (", "import (\n\t\"example.com/ingressresources/internal/http\"", 1)
	routeSource = strings.Replace(routeSource, "func ProvideRoutes(", "func ProvideRoutes(\n\tresources http.Resources,", 1)
	resourceCheck := "resources.Searches != nil || resources.Caches != nil || resources.Queues != nil"
	if fullResources {
		resourceCheck = "resources.Searches == nil || resources.Caches == nil || resources.Queues == nil"
	}
	routeSource += "\nfunc checkedIngressResources(resources http.Resources) http.Resources {\n\tif resources.Logger == nil || " +
		resourceCheck + " { panic(\"incorrect HTTP resources\") }\n\treturn resources\n}\n"
	routeSource = strings.Replace(routeSource, "api.Mount(helloController.Routes())",
		"api.Mount(helloController.Routes(), []web.Route{web.NewRoute(\"GET\", \"/ingress/:id\", http.AdaptHandler(ingressRoute, checkedIngressResources(resources)))})", 1)
	writeIngressFixture(t, root, routes, routeSource+ingressRouteSource)

	if fullResources {
		jobWiring := filepath.Join(dir, "wire/inject_jobs_app.go")
		jobSource := readRenderedFile(t, root, jobWiring)
		jobSource = strings.Replace(jobSource, "func registerJobHandlers(", "func registerJobHandlers(\n\tresources jobs.Resources,", 1)
		jobSource = strings.Replace(jobSource, ") *jobHandlerRegistration {", ") *jobHandlerRegistration {\n\tif resources.Queues != queueManager || resources.Searches == nil { panic(\"missing job resources\") }", 1)
		writeIngressFixture(t, root, jobWiring, jobSource)
	}

	command := exec.CommandContext(t.Context(), filepath.Join(testkit.EnsureIntegrationToolsDir(t), "wire"))
	command.Dir = filepath.Join(root, dir, "wire")
	command.Env = testkit.IntegrationGoProcessEnv(t, map[string]string{"GOWORK": "off"})
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("wire %s: %v\n%s", dir, err, output)
	}
}

const ingressRouteSource = `
type IngressResult struct { ID string }

func ingressRoute(r *http.Request) error {
	return r.JSON(http.StatusOK, IngressResult{ID: r.Param("id")})
}
`

// writeIngressFixture adds App-owned sources to the disposable rendered Project.
func writeIngressFixture(t *testing.T, root, name, source string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, name), []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
}

const ingressProbeCommand = `
import (
	"context"
	"fmt"

	"goforj.dev/cache"
    "goforj.dev/command"

	"example.com/ingressresources/internal/cmd"
	"example.com/ingressresources/internal/logger"
	"example.com/ingressresources/internal/resources/caches"
	"example.com/ingressresources/internal/resources/database"
	"example.com/ingressresources/internal/resources/eventbus"
	"example.com/ingressresources/internal/resources/features"
	"example.com/ingressresources/internal/resources/mail"
	"example.com/ingressresources/internal/resources/notifications"
	"example.com/ingressresources/internal/resources/queues"
	"example.com/ingressresources/internal/resources/searches"
	"example.com/ingressresources/internal/resources/storages"
)

type resourceCarrier interface {
	Logger() *logger.AppLogger
	Caches() *caches.Manager
	DB() *database.Connections
	Events() *eventbus.Manager
	Features() *features.Manager
	Mail() *mail.Manager
	Notifications() *notifications.Manager
	Queues() *queues.Manager
	Searches() *searches.Manager
	Storage() *storages.Manager
}

// IngressProbe checks the typed and standard context bindings in the same command.
type IngressProbe struct {
	want cmd.Resources
	ran bool
}

// Expect records the managers supplied by the App under test.
func (p *IngressProbe) Expect(resources cmd.Resources) { p.want = resources }

// Ran reports whether the parser ran the command.
func (p *IngressProbe) Ran() bool { return p.ran }

// Check verifies the carrier returned the App's existing manager instances.
func (p *IngressProbe) Check(carrier resourceCarrier) error {
	got := cmd.Resources{
		Logger: carrier.Logger(),
		Caches: carrier.Caches(),
		DB: carrier.DB(),
		Events: carrier.Events(),
		Features: carrier.Features(),
		Mail: carrier.Mail(),
		Notifications: carrier.Notifications(),
		Queues: carrier.Queues(),
		Searches: carrier.Searches(),
		Storage: carrier.Storage(),
	}
	if got != p.want {
		return fmt.Errorf("carrier returned the wrong App resources")
	}
	return nil
}

// CheckCache verifies the cache shares the App store and receives the invocation context.
func (p *IngressProbe) CheckCache(store *cache.Cache, ctx context.Context) error {
	if p.want.Caches == nil {
		if store != nil {
			return fmt.Errorf("disabled cache was available")
		}
		return nil
	}
	if store != p.want.Caches.Default() {
		return fmt.Errorf("expected the App default cache")
	}

	matched := false
	store.WithObserver(cache.ObserverFunc(func(observed context.Context, _ cache.CacheOpEvent) {
		matched = observed.Done() == ctx.Done()
	}))
	value, found, err := store.GetString(ctx, "ingress-probe")
	if err != nil {
		return err
	}
	if !found || value != "ready" || !matched {
		return fmt.Errorf("cache lookup used the wrong store or context")
	}
	return nil
}

// Define registers the resource probe only in this fixture.
func (*IngressProbe) Define(cmd *command.Command) {
    cmd.Name("ingress-probe")
    cmd.Summary("Check App resources")
}

// Run verifies the App supplied the expected managers and context.
func (p *IngressProbe) Run(ctx context.Context) error {
    c, ok := ctx.(*cmd.Context)
    if !ok { return fmt.Errorf("missing command resources") }
	p.ran = true
	if c.Done() != ctx.Done() {
		return fmt.Errorf("command binding changed the cancellation context")
	}
	if err := p.Check(c); err != nil {
		return err
	}
	return p.CheckCache(c.Cache(), c)
}
`

const ingressActiveProbe = `package wire

import (
	"context"
	"errors"
	stdhttp "net/http"
	"net/http/httptest"
	"testing"
	"time"

	"example.com/ingressresources/internal/cmd"
	"example.com/ingressresources/internal/http"
	"example.com/ingressresources/internal/jobs"
	"example.com/ingressresources/internal/runtime"
	"goforj.dev/queue"
	"goforj.dev/web"
	"goforj.dev/web/adapter/echoweb"
)

// TestIngressResources verifies the current App owns the supplied resources.
func TestIngressResources(t *testing.T) {
	a, err := InitializeApplication()
	if err != nil { t.Fatal(err) }
	if a.Logger() == nil || a.Cache() == nil || a.Queue() == nil || a.DB() == nil ||
		a.Events() == nil || a.Features() == nil || a.Mail() == nil ||
		a.Notifications() == nil || a.Searches() == nil || a.Storage() == nil {
		t.Fatal("the App must configure each resource")
	}
	resources := cmd.Resources{
		Logger: a.Logger(),
		Caches: a.Caches(),
		DB: a.DB(),
		Events: a.Events(),
		Features: a.Features(),
		Mail: a.Mail(),
		Notifications: a.Notifications(),
		Queues: a.Queues(),
		Searches: a.Searches(),
		Storage: a.Storage(),
	}
	probe := &a.RootCmd().IngressProbe
	probe.Expect(resources)
	if err := a.Cache().SetString(t.Context(), "ingress-probe", "ready", time.Minute); err != nil { t.Fatal(err) }

	request := httptest.NewRequest(stdhttp.MethodGet, "/probe", nil).WithContext(t.Context())
	middlewareContext, cancelMiddleware := context.WithCancel(request.Context())
	defer cancelMiddleware()
	handlerContext, cancelHandler := context.WithCancel(middlewareContext)
	defer cancelHandler()
	adapted := http.AdaptHandler(func(r *http.Request) error {
		if err := probe.Check(r); err != nil { return err }
		if native, ok := echoweb.UnwrapContext(r); !ok || native == nil {
			return errors.New("typed request lost its native Echo context")
		}
		if r.Context().Done() != middlewareContext.Done() || web.RawRequest(r).Context().Done() != request.Context().Done() {
			return errors.New("request lost the middleware context or raw request")
		}
		web.BindContext(r, handlerContext)
		if r.Bus() == nil || r.Context().Done() != handlerContext.Done() {
			return errors.New("request did not rebind its context")
		}
		if err := probe.CheckCache(r.Cache(), r.Context()); err != nil { return err }
		return r.Text(stdhttp.StatusOK, "ok")
	}, http.Resources(resources))
	handler := func(ctx web.Context) error {
		web.BindContext(ctx, middlewareContext)
		return adapted(ctx)
	}
	server, err := echoweb.NewServer(echoweb.ServerConfig{
		RouteGroups: []web.RouteGroup{web.NewRouteGroup("", []web.Route{web.NewRoute(stdhttp.MethodGet, "/probe", handler)})},
	})
	if err != nil { t.Fatal(err) }
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != stdhttp.StatusOK || recorder.Body.String() != "ok" {
		t.Fatalf("response: %d %s", recorder.Code, recorder.Body.String())
	}

	jobRan := false
	a.Queues().Register("ingress-probe", jobs.AdaptHandler(func(j *jobs.Context, message queue.Message) error {
		var payload string
		if err := message.Bind(&payload); err != nil {
			return err
		}
		if err := probe.Check(j); err != nil { return err }
		if err := probe.CheckCache(j.Cache(), j); err != nil { return err }
		if j.Queue() != a.Queue() ||
			j.Queues().Exports() == nil || j.Queues().Exports() != a.Queues().Exports() ||
			payload != "probe" || runtime.SourceFromContext(j) != runtime.SourceJobs {
			return errors.New("job received the wrong resources, payload, or context")
		}
		jobRan = true
		return nil
	}, jobs.Resources(resources)))
	if err := a.Queue().StartWorkers(t.Context()); err != nil { t.Fatal(err) }
	t.Cleanup(func() {
		if err := a.Queue().Shutdown(context.Background()); err != nil { t.Error(err) }
	})
	if _, err := a.Queue().Dispatch(t.Context(), queue.NewJob("ingress-probe").Payload([]byte("\"probe\""))); err != nil {
		t.Fatal(err)
	}
	if !jobRan { t.Fatal("job did not run") }

	if err := a.Run(t.Context(), []string{"ingress-probe"}); err != nil { t.Fatal(err) }
	if !probe.Ran() { t.Fatal("command did not run") }
}
`

const ingressDisabledProbe = `package wire

import (
	"testing"

	"example.com/ingressresources/internal/cmd"
)

// TestIngressResources verifies the current App owns the supplied resources.
func TestIngressResources(t *testing.T) {
	a, err := InitializeApplication()
	if err != nil { t.Fatal(err) }
	a.RootCmd().IngressProbe.Expect(cmd.Resources{Logger: a.Logger()})
	if err := a.Run(t.Context(), []string{"ingress-probe"}); err != nil { t.Fatal(err) }
	if !a.RootCmd().IngressProbe.Ran() { t.Fatal("command did not run") }
}
`

// TestRemoveCacheWithIngressCarriers protects owner code and allows removing an unused Cache.
func TestRemoveCacheWithIngressCarriers(t *testing.T) {
	root := t.TempDir()
	testkit.RenderProjectWithForj(t, root, testkit.RenderProjectRequest{
		Config: project.Config{
			ProjectName: "Ingress Cache Removal", GoModuleName: "example.com/ingressremoval",
			Render: project.RenderConfig{Components: project.Components{CLI: true, WebAPI: true, Cache: true, Jobs: true}},
		},
		EnvOverrides: map[string]string{"QUEUE_DRIVER": "sync", "QUEUE_SUPPORTED_DRIVERS": "sync"},
	})

	const routes = "app/routes.go"
	routeSource := readRenderedFile(t, root, routes)
	routeSource = strings.Replace(routeSource, "import (", "import (\n\t\"example.com/ingressremoval/internal/http\"", 1)
	routeSource = strings.Replace(routeSource, "func ProvideRoutes(", "func ProvideRoutes(\n\tresources http.Resources,", 1)
	writeIngressFixture(t, root, routes, routeSource)
	const jobs = "app/wire/inject_jobs_app.go"
	jobSource := readRenderedFile(t, root, jobs)
	jobSource = strings.Replace(jobSource, "func registerJobHandlers(", "func registerJobHandlers(\n\tresources jobs.Resources,", 1)
	writeIngressFixture(t, root, jobs, jobSource)
	wire := exec.CommandContext(t.Context(), filepath.Join(testkit.EnsureIntegrationToolsDir(t), "wire"))
	wire.Dir = filepath.Join(root, "app", "wire")
	wire.Env = testkit.IntegrationGoProcessEnv(t, map[string]string{"GOWORK": "off"})
	if output, err := wire.CombinedOutput(); err != nil {
		t.Fatalf("wire both resource providers: %v\n%s", err, output)
	}
	generatedWire := readRenderedFile(t, root, "app/wire/wire_gen.go")
	for _, want := range []string{"http.Resources{", "jobs.Resources{", "Caches:"} {
		if !strings.Contains(generatedWire, want) {
			t.Fatalf("fixture Wire output does not contain %s", want)
		}
	}

	config := readRenderedFile(t, root, ".goforj.yml")
	writeIngressFixture(t, root, ".goforj.yml", strings.Replace(config, ", cache", "", 1))
	testingEnv := readRenderedFile(t, root, ".env.testing")
	var kept []string
	for _, line := range strings.Split(testingEnv, "\n") {
		if !strings.HasPrefix(strings.TrimSpace(line), "CACHE_") {
			kept = append(kept, line)
		}
	}
	writeIngressFixture(t, root, ".env.testing", strings.Join(kept, "\n"))

	buildApp := func(flags ...string) {
		t.Helper()
		args := append([]string{"test"}, flags...)
		command := exec.CommandContext(t.Context(), "go", append(args, "-run", "^$", "./...")...)
		command.Dir = root
		command.Env = testkit.IntegrationGoProcessEnv(t, map[string]string{"GOWORK": "off"})
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("build generated App: %v\n%s", err, output)
		}
	}
	const owner = "app/uses_cache.go"
	writeIngressFixture(t, root, owner, "package app\nimport \"example.com/ingressremoval/internal/cmd\"\nfunc useCache(c *cmd.Context) error { return c.Cache().Delete(c, \"probe\") }\n")
	render := func(goFlags string) ([]byte, error) {
		command := exec.CommandContext(t.Context(), testkit.EnsureIntegrationForjBinary(t), "render")
		command.Dir = root
		command.Env = testkit.IntegrationGoProcessEnv(t, map[string]string{"GOWORK": "off", "GOFLAGS": goFlags})
		return command.CombinedOutput()
	}
	if output, err := render(""); err == nil || !strings.Contains(string(output), owner) {
		t.Fatalf("expected the owner source to block removal: %v\n%s", err, output)
	}
	manager := filepath.Join(root, "internal/resources/caches/manager_gen.go")
	if _, err := os.Stat(manager); err != nil {
		t.Fatalf("Cache manager must survive rejected removal: %v", err)
	}

	const shared = "internal/reporting"
	if err := os.MkdirAll(filepath.Join(root, shared), 0755); err != nil {
		t.Fatal(err)
	}
	writeIngressFixture(t, root, shared+"/context.go", `package reporting

import "example.com/ingressremoval/internal/cmd"

type Context struct {
	*cmd.Context
}
`)
	writeIngressFixture(t, root, owner, `package app

import "example.com/ingressremoval/internal/reporting"

func useCache(c *reporting.Context) error {
	return c.Cache().Delete(c, "probe")
}
`)
	if output, err := render(""); err == nil || !strings.Contains(string(output), owner) {
		t.Fatalf("expected the wrapped Cache call to block removal: %v\n%s", err, output)
	}
	if _, err := os.Stat(manager); err != nil {
		t.Fatalf("Cache manager must survive rejected wrapper removal: %v", err)
	}
	buildApp()

	writeIngressFixture(t, root, owner, `package app

import (
	"example.com/ingressremoval/internal/cmd"
	"goforj.dev/cache"
)

var _ interface{ Cache() *cache.Cache } = (*cmd.Context)(nil)
`)
	buildApp()
	if output, err := render(""); err == nil || !strings.Contains(string(output), owner) {
		t.Fatalf("expected Cache interface conformance to block removal: %v\n%s", err, output)
	}

	writeIngressFixture(t, root, shared+"/a_default.go", `//go:build !reporting || !enterprise

package reporting

type Context struct{}
`)
	wrapper := shared + "/context.go"
	writeIngressFixture(t, root, wrapper, "//go:build reporting && enterprise\n\n"+readRenderedFile(t, root, wrapper))
	writeIngressFixture(t, root, owner, `//go:build reporting && enterprise

package app

import "example.com/ingressremoval/internal/reporting"

func useCache(c *reporting.Context) error {
	return c.Cache().Delete(c, "probe")
}
`)
	buildApp("-tags=reporting,enterprise")
	if output, err := render(""); err == nil || !strings.Contains(string(output), owner) {
		t.Fatalf("expected the Cache call in the tagged build to block removal: %v\n%s", err, output)
	}
	if _, err := os.Stat(manager); err != nil {
		t.Fatalf("Cache manager must survive rejected removal: %v", err)
	}

	writeIngressFixture(t, root, shared+"/a_default.go", `//go:build !backend

package reporting

import "goforj.dev/cache"

type Context struct{ cache *cache.Cache }

func (c *Context) Cache() *cache.Cache { return c.cache }
`)
	writeIngressFixture(t, root, wrapper, `//go:build backend

package reporting

import "example.com/ingressremoval/internal/cmd"

type Context struct{ *cmd.Context }
`)
	if err := os.Remove(filepath.Join(root, owner)); err != nil {
		t.Fatal(err)
	}
	const taggedOwner = "app/uses_cache_test.go"
	writeIngressFixture(t, root, taggedOwner, `//go:build reporting

package app

import "example.com/ingressremoval/internal/reporting"

func useCache(c *reporting.Context) error {
	return c.Cache().Delete(c, "probe")
}
`)
	buildApp("-tags=backend,reporting")
	if output, err := render("-tags=backend,reporting"); err == nil || !strings.Contains(string(output), taggedOwner) {
		t.Fatalf("expected the active GOFLAGS build to block removal: %v\n%s", err, output)
	}
	if _, err := os.Stat(manager); err != nil {
		t.Fatalf("Cache manager must survive rejected GOFLAGS removal: %v", err)
	}
	if err := os.Remove(filepath.Join(root, taggedOwner)); err != nil {
		t.Fatal(err)
	}

	helper := t.TempDir()
	writeIngressFixture(t, helper, "go.mod", "module example.com/optional\n\ngo 1.27\n")
	writeIngressFixture(t, helper, "optional.go", `package optional

type Option[T any] struct{ value T }

func Some[T any](value T) Option[T] { return Option[T]{value: value} }

func (o Option[T]) Value() T { return o.value }
`)
	module := exec.CommandContext(t.Context(), "go", "mod", "edit",
		"-require=example.com/optional@v0.0.0", "-replace=example.com/optional="+helper)
	module.Dir = root
	module.Env = testkit.IntegrationGoProcessEnv(t, map[string]string{"GOWORK": "off"})
	if output, err := module.CombinedOutput(); err != nil {
		t.Fatalf("add module wrapping the carrier: %v\n%s", err, output)
	}
	writeIngressFixture(t, root, taggedOwner, `package app

import (
	"example.com/ingressremoval/internal/cmd"
	"example.com/optional"
)

func useCache(c *cmd.Context) error {
	current := optional.Some(c)
	return current.Value().Cache().Delete(c, "probe")
}
`)
	buildApp()
	if output, err := render(""); err == nil || !strings.Contains(string(output), taggedOwner) {
		t.Fatalf("expected the Cache call through another Go module to block removal: %v\n%s", err, output)
	}
	if _, err := os.Stat(manager); err != nil {
		t.Fatalf("Cache manager must survive rejected cross-module removal: %v", err)
	}
	// The compiler reports the original template location for generated code.
	source := readRenderedFile(t, root, taggedOwner)
	source = strings.Replace(source, "\treturn current.Value()", "//line reports.schema:7:1\n\treturn current.Value()", 1)
	writeIngressFixture(t, root, taggedOwner, source)
	buildApp()
	if output, err := render(""); err == nil || !strings.Contains(string(output), "reports.schema:7:") {
		t.Fatalf("expected the compiler error at the mapped source to block removal: %v\n%s", err, output)
	}
	if _, err := os.Stat(manager); err != nil {
		t.Fatalf("Cache manager must survive rejected mapped-source removal: %v", err)
	}

	if err := os.Remove(filepath.Join(root, taggedOwner)); err != nil {
		t.Fatal(err)
	}

	const fieldOwner = "internal/fieldprobe/uses_cache_test.go"
	if err := os.MkdirAll(filepath.Join(root, filepath.Dir(fieldOwner)), 0755); err != nil {
		t.Fatal(err)
	}
	writeIngressFixture(t, root, fieldOwner, `package fieldprobe

import (
	_ "example.com/ingressremoval/app/wire"
	"example.com/ingressremoval/internal/cmd"
	"example.com/optional"
)

func usesCacheField(resources cmd.Resources) bool {
	return optional.Some(resources).Value().Caches != nil
}
`)
	buildApp()
	if output, err := render(""); err == nil || !strings.Contains(string(output), fieldOwner) {
		t.Fatalf("expected the Cache field through another Go module to block removal: %v\n%s", err, output)
	}
	if _, err := os.Stat(manager); err != nil {
		t.Fatalf("Cache manager must survive rejected cross-module field removal: %v", err)
	}
	if err := os.Remove(filepath.Join(root, fieldOwner)); err != nil {
		t.Fatal(err)
	}

	writeIngressFixture(t, root, owner, `package app

import "example.com/ingressremoval/internal/reporting"

type reportContext struct {
	*reporting.Context
}

func (*reportContext) Cache() string {
	return "report state"
}

func reportState(c *reportContext) string {
	return c.Cache()
}
`)
	const maintenanceEnv = ".env.maintenance-test"
	writeIngressFixture(t, root, maintenanceEnv, "APP_MAINTENANCE_DRIVER=cache\n")
	if output, err := render(""); err == nil || !strings.Contains(string(output), "APP_MAINTENANCE_DRIVER") {
		t.Fatalf("expected cache-backed maintenance to block removal: %v\n%s", err, output)
	}
	if err := os.Remove(filepath.Join(root, maintenanceEnv)); err != nil {
		t.Fatal(err)
	}

	// Keep an unrelated baseline error while checking whether Cache removal introduces a new failure.
	const baselineOwner = "internal/fieldprobe/baseline_test.go"
	writeIngressFixture(t, root, baselineOwner, "package fieldprobe\nvar _ = preexistingCompileError\n")
	if output, err := render("-tags=backend,reporting"); err != nil {
		t.Fatalf("remove unused Cache while retaining the app-owned Cache method: %v\n%s", err, output)
	}
	if _, err := os.Stat(manager); !os.IsNotExist(err) {
		t.Fatalf("Cache manager remains after removal: %v", err)
	}
	if err := os.Remove(filepath.Join(root, baselineOwner)); err != nil {
		t.Fatal(err)
	}

	buildApp()
	buildApp("-tags=backend,reporting")
}

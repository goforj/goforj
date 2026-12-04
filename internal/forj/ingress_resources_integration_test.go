//go:build integration

package forj

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/goforj/goforj/internal/testkit"
	"github.com/goforj/goforj/project"
)

// TestRenderedIngressResources exercises the typed carriers in a mixed-App Project.
func TestRenderedIngressResources(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"admin", "billing"} {
		if err := writeConventionalAppMarker(root, name); err != nil {
			t.Fatal(err)
		}
	}
	full := project.Components{CLI: true, WebAPI: true, Cache: true, Jobs: true}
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
				"billing": {Components: project.Components{CLI: true}},
			},
		},
		EnvOverrides: queueEnv,
	})
	if err := testkit.ReplaceOrAppendEnvValues([]string{filepath.Join(root, ".env")}, queueEnv); err != nil {
		t.Fatal(err)
	}
	generateRenderedProject(t, root, queueEnv)
	queueAccessors := "internal/queues/accessors_gen.go"
	before := readRenderedFile(t, root, queueAccessors)
	generateRenderedProject(t, root, queueEnv)
	if readRenderedFile(t, root, queueAccessors) != before {
		t.Fatal("queue accessor generation changed on a second pass")
	}

	for _, dir := range []string{"app", "app/admin", "app/billing"} {
		commands := filepath.Join(dir, "commands.go")
		source := readRenderedFile(t, root, commands)
		source = strings.Replace(source, "type Commands struct {", "type Commands struct {\n\tIngressProbe IngressProbe `cmd:\"\"`", 1)
		writeIngressFixture(t, root, commands, source)
		pkg := strings.SplitN(source[strings.Index(source, "package "):], "\n", 2)[0]
		writeIngressFixture(t, root, filepath.Join(dir, "ingress_probe.go"), pkg+"\n"+ingressProbeCommand)
		probe := ingressActiveProbe
		if dir == "app/billing" {
			probe = ingressDisabledProbe
		}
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
}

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
	"example.com/ingressresources/internal/cmd"
	"github.com/goforj/cache"
	"github.com/goforj/queue"
)

// IngressProbe checks the typed and standard context bindings in the same command.
type IngressProbe struct {
	wantCache *cache.Cache
	wantQueue *queue.Queue
	ran bool
}

// Expect records the managers supplied by the App under test.
func (p *IngressProbe) Expect(cache *cache.Cache, queue *queue.Queue) {
	p.wantCache, p.wantQueue = cache, queue
}

// Ran reports whether Kong ran the command.
func (p *IngressProbe) Ran() bool { return p.ran }

// Run verifies the App supplied the expected managers and context.
func (p *IngressProbe) Run(c *cmd.Context, ctx context.Context) error {
	p.ran = true
	if c.Cache() != p.wantCache || c.Queue() != p.wantQueue || c.Done() != ctx.Done() {
		return fmt.Errorf("command binding mismatch: cache=%t queue=%t context=%t",
			c.Cache() == p.wantCache, c.Queue() == p.wantQueue, c.Done() == ctx.Done())
	}
	return nil
}
`

const ingressActiveProbe = `package wire

import (
	"context"
	"errors"
	stdhttp "net/http"
	"net/http/httptest"
	"testing"

	"example.com/ingressresources/internal/http"
	"example.com/ingressresources/internal/jobs"
	"example.com/ingressresources/internal/runtime"
	"github.com/goforj/queue"
	"github.com/goforj/web"
	"github.com/goforj/web/adapter/echoweb"
)

// TestIngressResources verifies the current App owns the supplied resources.
func TestIngressResources(t *testing.T) {
	a, err := InitializeApplication()
	if err != nil { t.Fatal(err) }
	resources := provideIngressResources(a.Caches(), a.Queues())
	if a.Cache() == nil || a.Queue() == nil {
		t.Fatal("the App must configure a cache and queue")
	}

	request := httptest.NewRequest(stdhttp.MethodGet, "/probe", nil).WithContext(t.Context())
	handler := http.AdaptHandler(resources, func(r *http.Request) error {
		if r.Cache() != a.Cache() || r.Caches().Named("default") != a.Cache() || r.Context().Done() != request.Context().Done() {
			return errors.New("request received the wrong cache or context")
		}
		return r.Text(stdhttp.StatusOK, "ok")
	})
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
	a.Queues().Register("ingress-probe", jobs.AdaptHandler(resources, func(j *jobs.Context, message queue.Message) error {
		var payload string
		if err := message.Bind(&payload); err != nil {
			return err
		}
		named := j.Queues().Named("  EXPORTS ")
		if j.Queue() != a.Queue() || j.Queues().Named("") != a.Queue() ||
			named == nil || named != a.Queues().Exports() || j.Queues().Named("missing") != nil ||
			payload != "probe" || runtime.SourceFromContext(j) != runtime.SourceJobs {
			return errors.New("job received the wrong resources, payload, or context")
		}
		jobRan = true
		return nil
	}))
	if err := a.Queue().StartWorkers(t.Context()); err != nil { t.Fatal(err) }
	t.Cleanup(func() {
		if err := a.Queue().Shutdown(context.Background()); err != nil { t.Error(err) }
	})
	if _, err := a.Queue().WithContext(t.Context()).Dispatch(queue.NewJob("ingress-probe").Payload([]byte("\"probe\""))); err != nil {
		t.Fatal(err)
	}
	if !jobRan { t.Fatal("job did not run") }

	probe := &a.RootCmd().IngressProbe
	probe.Expect(a.Cache(), a.Queue())
	if err := a.Run(t.Context(), []string{"ingress-probe"}); err != nil { t.Fatal(err) }
	if !probe.Ran() { t.Fatal("command did not run") }
}
`

const ingressDisabledProbe = `package wire

import "testing"

// TestIngressResources verifies the current App owns the supplied resources.
func TestIngressResources(t *testing.T) {
	a, err := InitializeApplication()
	if err != nil { t.Fatal(err) }
	resources := provideIngressResources()
	if resources.Cache() != nil || resources.Caches() != nil || resources.Queue() != nil || resources.Queues() != nil {
		t.Fatal("the App inherited a sibling resource")
	}
	if err := a.Run(t.Context(), []string{"ingress-probe"}); err != nil { t.Fatal(err) }
	if !a.RootCmd().IngressProbe.Ran() { t.Fatal("command did not run") }
}
`

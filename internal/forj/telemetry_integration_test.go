//go:build integration

package forj

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"goforj.dev/internal/testkit"
	"goforj.dev/project"
)

// TestRenderedTelemetryContract validates OTel export, Lighthouse projection, HTTP instrumentation, and app shutdown in real generated code.
func TestRenderedTelemetryContract(t *testing.T) {
	started := time.Now()
	testkit.UsePublishedIntegrationForj(t)
	t.Logf("published CLI setup took %s", time.Since(started).Round(time.Millisecond))

	for _, full := range []bool{false, true} {
		name := "minimal"
		if full {
			name = "full-multi-app"
		}
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			components := project.Components{CLI: true, WebAPI: true, Metrics: true}
			apps := map[string]project.AppConfig{}
			packages := []string{"./internal/logger", "./internal/inspects", "./internal/http", "./app/wire"}
			if full {
				components = project.Components{CLI: true, DemoApp: true, Mail: true, Auth: true, OAuth: true, WebAPI: true, WebUI: true, Metrics: true, Observability: true, Grafana: true, Docker: true, DatabaseSQLite: true, Scheduler: true, Cache: true, Events: true, Storage: true, Jobs: true}
				if err := writeConventionalAppMarker(root, "admin"); err != nil {
					t.Fatal(err)
				}
				apps["admin"] = project.AppConfig{Components: components}
				packages = append(packages, "./app/admin/wire", "./internal/resources/queues", "./internal/resources/eventbus", "./internal/observability", "./internal/metrics")
			}
			renderStart := time.Now()
			testkit.RenderProjectWithForj(t, root, testkit.RenderProjectRequest{Published: true, EnvOverrides: fixtureBuildEnv(), Config: project.Config{
				ProjectName: "Telemetry Test", GoModuleName: "example.com/telemetrytest", Render: project.RenderConfig{Components: components}, Apps: apps,
			}})
			t.Logf("render took %s", time.Since(renderStart).Round(time.Millisecond))
			if !full {
				addTelemetryCLIPrivacyFixture(t, root)
			}
			args := append([]string{"test", "-count=1", "-race"}, packages...)
			cmd := exec.CommandContext(t.Context(), "go", args...)
			cmd.Dir = filepath.Clean(root)
			// Each privacy case launches a race-instrumented subprocess. Avoid
			// paying the race runtime's exit delay for every completed case.
			env := fixtureBuildEnv()
			env["GORACE"] = "atexit_sleep_ms=0"
			cmd.Env = testkit.IntegrationGoProcessEnv(t, env)
			raceStart := time.Now()
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("rendered telemetry contract: %v\n%s", err, out)
			} else {
				t.Logf("race tests took %s\n%s", time.Since(raceStart).Round(time.Millisecond), out)
			}
			modules := exec.Command("go", "list", "-m", "-f", "{{if .Replace}}{{.Path}}{{end}}", "all")
			modules.Dir = root
			modules.Env = cmd.Env
			if out, err := modules.CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "" {
				t.Fatalf("rendered modules must resolve published versions without replacements: %v\n%s", err, out)
			}
			if !full {
				grpc := exec.CommandContext(t.Context(), "go", "test", "-count=1", "-tags", "otlpgrpc", "./internal/inspects", "./internal/logger")
				grpc.Dir, grpc.Env = root, cmd.Env
				if out, err := grpc.CombinedOutput(); err != nil {
					t.Fatalf("opt-in gRPC transport: %v\n%s", err, out)
				}
				bench := exec.Command("go", "test", "-run", "^$", "-bench", "^BenchmarkInspectBeginFinish$|^BenchmarkHTTPRequestInspectModes$", "-benchtime=100ms", "-benchmem", "./internal/inspects", "./internal/http")
				bench.Dir = root
				bench.Env = cmd.Env
				if out, err := bench.CombinedOutput(); err != nil {
					t.Fatalf("inspect benchmark: %v\n%s", err, out)
				} else {
					t.Logf("%s", out)
				}
			}
		})
	}
}

// addTelemetryCLIPrivacyFixture exercises app-owned global flags without changing the generated RootCmd schema.
func addTelemetryCLIPrivacyFixture(t *testing.T, root string) {
	t.Helper()
	commandsPath := filepath.Join(root, "app", "commands.go")
	commands, err := os.ReadFile(commandsPath)
	if err != nil {
		t.Fatalf("read app-owned commands for telemetry privacy fixture: %v", err)
	}
	const marker = "type Commands struct {"
	if strings.Count(string(commands), marker) != 1 {
		t.Fatal("app-owned Commands marker must occur once")
	}
	const fields = "\n\tToken string\n\tReviewSecretCmd telemetryPrivacyCommand"
	updated := strings.Replace(string(commands), marker, marker+fields, 1)
	updated = strings.Replace(updated, "return []command.Definition{", "return []command.Definition{&r.ReviewSecretCmd,", 1)
	updated += `
// Define registers application flags at the command root.
func (r *Commands) Define(cmd *command.Command) {
    cmd.Name("app")
    cmd.Flag(&r.Token).Sensitive()
}

// telemetryPrivacyCommand models a private positional value.
type telemetryPrivacyCommand struct{ Value string }

// Define keeps the argument value out of the command name.
func (c *telemetryPrivacyCommand) Define(cmd *command.Command) {
    cmd.Name("review:secret")
    cmd.Arg(&c.Value)
}

// Run leaves the fixture input untouched.
func (*telemetryPrivacyCommand) Run() error { return nil }
`
	if err := os.WriteFile(commandsPath, []byte(updated), 0o644); err != nil {
		t.Fatalf("write app-owned telemetry privacy command: %v", err)
	}
	const privacyTest = `package wire

import (
	"context"
	"example.com/telemetrytest/app"
	"example.com/telemetrytest/internal/inspects"
	"example.com/telemetrytest/internal/logger"
	"example.com/telemetrytest/internal/runtime"
	"example.com/telemetrytest/internal/cmd"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"strings"
	"testing"
)

// TestAppRunDoesNotExportCLIValues verifies automatic CLI span names exclude application flag and positional values.
func TestAppRunDoesNotExportCLIValues(t *testing.T) {
	args := []string{"--token=private-cli-secret", "review:secret", "private-positional-secret"}
	root := &app.RootCmd{}
	if err := cmd.Parser(root).Validate(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LIGHTHOUSE_ENABLED", "true")
	t.Setenv("LIGHTHOUSE_INSPECT_ENABLED", "true")
	manager := inspects.NewManager()
	exporter := &cliPrivacySpanExporter{InMemoryExporter: tracetest.NewInMemoryExporter()}
	manager.TracerProvider().RegisterSpanProcessor(sdktrace.NewSimpleSpanProcessor(exporter))
	timeouts := runtime.NewTimeouts()
	application := App{rootCmd: &app.RootCmd{}, inspects: manager, logger: logger.NewSilentLogger(), lifecycle: runtime.NewLifecycle(timeouts), appTimeouts: timeouts}
	if err := application.Run(context.Background(), args); err != nil {
		t.Fatal(err)
	}
	spans := exporter.GetSpans()
	if len(spans) != 1 {
		t.Fatalf("exported %d spans, want CLI execution", len(spans))
	}
	if strings.Contains(spans[0].Name, "private-") {
		t.Fatalf("automatic CLI span exported raw arguments: %q", spans[0].Name)
	}
	if spans[0].Name != "review:secret" {
		t.Fatalf("CLI span name=%q", spans[0].Name)
	}
}

// cliPrivacySpanExporter retains evidence after App.Run shuts down its SDK.
type cliPrivacySpanExporter struct { *tracetest.InMemoryExporter }

// Shutdown leaves exported spans available for the privacy assertion.
func (*cliPrivacySpanExporter) Shutdown(context.Context) error { return nil }
`
	if err := os.WriteFile(filepath.Join(root, "app", "wire", "cli_privacy_test.go"), []byte(privacyTest), 0o644); err != nil {
		t.Fatalf("write telemetry CLI privacy test: %v", err)
	}
}

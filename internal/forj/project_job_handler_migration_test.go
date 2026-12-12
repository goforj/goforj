package forj

import (
	"go/format"
	"strings"
	"testing"

	"goforj.dev/project"
)

// TestSyncLegacyJobHandlerRegistrationMigratesGeneratedJobConstructors verifies old make:job providers regain the handler wiring their generated contract requires.
func TestSyncLegacyJobHandlerRegistrationMigratesGeneratedJobConstructors(t *testing.T) {
	const source = `package wire

import (
	"example.com/app/internal/imports"
	"example.com/app/internal/jobs"
	"example.com/app/internal/monitoring"
	"github.com/goforj/wire"
)

var appJobSet = wire.NewSet(
	imports.NewProcessOCRJob,
	jobs.NewExampleHelloJob,
	jobs.NewExampleHelloJobCmd,
	monitoring.NewCheckService,
	monitoring.NewMonitorCheckJob,
)
`

	updated, err := syncLegacyJobHandlerRegistration(source, "example.com/app", project.Components{Jobs: true})
	if err != nil {
		t.Fatalf("syncLegacyJobHandlerRegistration() error: %v", err)
	}
	formatted, err := format.Source([]byte(updated))
	if err != nil {
		t.Fatalf("format migrated injector: %v\n%s", err, updated)
	}
	text := string(formatted)
	for _, want := range []string{
		`"example.com/app/internal/resources/queues"`,
		"registerJobHandlers,",
		"importsProcessOCRJob *imports.ProcessOCRJob,",
		"jobsExampleHelloJob *jobs.ExampleHelloJob,",
		"monitoringMonitorCheckJob *monitoring.MonitorCheckJob,",
		"queueManager.Register(imports.ProcessOCRJobTypeName, importsProcessOCRJob.HandleTask)",
		"queueManager.Register(jobs.ExampleHelloJobTypeName, jobsExampleHelloJob.HandleTask)",
		"queueManager.Register(monitoring.MonitorCheckJobTypeName, monitoringMonitorCheckJob.HandleTask)",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("migrated injector omitted %q:\n%s", want, text)
		}
	}
	for _, excluded := range []string{"ExampleHelloJobCmd *", "CheckService *"} {
		if strings.Contains(text, excluded) {
			t.Errorf("migrated injector treated unrelated provider as a job: %s", excluded)
		}
	}
	second, err := syncLegacyJobHandlerRegistration(text, "example.com/app", project.Components{Jobs: true})
	if err != nil {
		t.Fatalf("second syncLegacyJobHandlerRegistration() error: %v", err)
	}
	if second != text {
		t.Fatal("job handler migration was not idempotent")
	}
}

// TestSyncLegacyJobHandlerRegistrationPreservesQueueImportAliases verifies migration references an owner-selected import name.
func TestSyncLegacyJobHandlerRegistrationPreservesQueueImportAliases(t *testing.T) {
	const source = `package wire

import (
	"example.com/app/internal/jobs"
	queueRuntime "example.com/app/internal/resources/queues"
	"github.com/goforj/wire"
)

var appJobSet = wire.NewSet(
	jobs.NewExampleHelloJob,
)
`
	updated, err := syncLegacyJobHandlerRegistration(source, "example.com/app", project.Components{Jobs: true})
	if err != nil {
		t.Fatalf("syncLegacyJobHandlerRegistration() error: %v", err)
	}
	formatted, err := format.Source([]byte(updated))
	if err != nil {
		t.Fatalf("format aliased injector: %v\n%s", err, updated)
	}
	text := string(formatted)
	if !strings.Contains(text, "queueManager *queueRuntime.Manager") {
		t.Fatalf("migration ignored the existing Queue import alias:\n%s", text)
	}
	if strings.Contains(text, "queueManager *queues.Manager") {
		t.Fatalf("migration introduced an undefined Queue import name:\n%s", text)
	}
}

// TestSyncLegacyJobHandlerRegistrationSupportsEmptyAppSets verifies a user may remove every sample job without breaking rerender.
func TestSyncLegacyJobHandlerRegistrationSupportsEmptyAppSets(t *testing.T) {
	const source = `package wire

import "github.com/goforj/wire"

var appJobSet = wire.NewSet(
)
`
	updated, err := syncLegacyJobHandlerRegistration(source, "example.com/app", project.Components{Jobs: true})
	if err != nil {
		t.Fatalf("syncLegacyJobHandlerRegistration() error: %v", err)
	}
	formatted, err := format.Source([]byte(updated))
	if err != nil {
		t.Fatalf("format migrated injector: %v\n%s", err, updated)
	}
	for _, want := range []string{"registerJobHandlers,", "queueManager *queues.Manager", "_ = queueManager"} {
		if !strings.Contains(string(formatted), want) {
			t.Errorf("empty App migration omitted %q:\n%s", want, formatted)
		}
	}
}

// TestSyncLegacyJobHandlerRegistrationPreservesBuildConstraints verifies import creation stays beneath the package declaration.
func TestSyncLegacyJobHandlerRegistrationPreservesBuildConstraints(t *testing.T) {
	const source = `//go:build custom

package wire

var appJobSet = wire.NewSet(
)
`
	updated, err := syncLegacyJobHandlerRegistration(source, "example.com/app", project.Components{Jobs: true})
	if err != nil {
		t.Fatalf("syncLegacyJobHandlerRegistration() error: %v", err)
	}
	formatted, err := format.Source([]byte(updated))
	if err != nil {
		t.Fatalf("format build-constrained injector: %v\n%s", err, updated)
	}
	text := string(formatted)
	if !strings.HasPrefix(text, "//go:build custom\n\npackage wire\n\nimport") {
		t.Fatalf("migration misplaced the generated import:\n%s", text)
	}
}

// TestSyncLegacyJobHandlerRegistrationLeavesDisabledAppsUntouched verifies project support never widens an App without Jobs.
func TestSyncLegacyJobHandlerRegistrationLeavesDisabledAppsUntouched(t *testing.T) {
	const source = "package wire\n"
	got, err := syncLegacyJobHandlerRegistration(source, "example.com/app", project.Components{})
	if err != nil {
		t.Fatalf("syncLegacyJobHandlerRegistration() error: %v", err)
	}
	if got != source {
		t.Fatalf("disabled App injector changed:\n%s", got)
	}
}

// TestSyncStockJobHandlers keeps custom jobs and non-demo packages intact across repeated renders.
func TestSyncStockJobHandlers(t *testing.T) {
	const header = `package wire
import (
	background "example.com/app/internal/jobs"
	"example.com/app/internal/alerts"
	"example.com/app/internal/monitoring"
	"example.com/billing"
)
`
	const source = header + `var appJobSet = wire.NewSet(
	background.NewExampleHelloJob,
	background.NewExampleHelloJobCmd,
)
func registerJobHandlers(
	queueManager *queues.Manager,
	jobsExampleHelloJob *background.ExampleHelloJob,
) {
	queueManager.Register(background.ExampleHelloJobTypeName, jobsExampleHelloJob.HandleTask)
	queueManager.Register(alerts.DispatchJobTypeName, dispatchJob.HandleTask)
	queueManager.Register(monitoring.MonitorCheckJobTypeName, monitorCheckJob.HandleTask)
	queueManager.Register(billing.DispatchJobTypeName, dispatchJob.HandleTask)
}`
	const want = header + `var appJobSet = wire.NewSet(
	background.NewExampleHelloJobCmd,
)
func registerJobHandlers(
	queueManager *queues.Manager,
) {
	background.HelloJob.Register(queueManager, background.HandleHello)
	alerts.DispatchAlertJob.Register(queueManager, dispatchJob.Handle)
	monitoring.CheckMonitorsJob.Register(queueManager, monitorCheckJob.Handle)
	queueManager.Register(billing.DispatchJobTypeName, dispatchJob.HandleTask)
}`
	const module = "example.com/app"
	if got := syncStockJobHandlers(source, module, project.Components{}); got != source {
		t.Fatal("changed an App without jobs")
	}
	regular := syncStockJobHandlers(source, module, project.Components{Jobs: true})
	if !strings.Contains(regular, "background.HelloJob.Register") || strings.Count(regular, ".HandleTask)") != 3 {
		t.Fatalf("regular App:\n%s", regular)
	}
	demo := project.Components{Jobs: true, DemoApp: true}
	if got := syncStockJobHandlers(source, module, demo); got != want || syncStockJobHandlers(got, module, demo) != got {
		t.Fatalf("demo App:\n%s", got)
	}
}

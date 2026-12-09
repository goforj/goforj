package makecmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/goforj/goforj/makecmd/internal/makertest"
)

const jobWireFixture = `package wire

import (
	"github.com/goforj/wire"
	"example.com/testapp/internal/resources/queues"
)

var appJobSet = wire.NewSet(
	registerJobHandlers,
)

// jobHandlerRegistration makes fixture registration part of App construction.
type jobHandlerRegistration struct{}

// registerJobHandlers gives make:job the same stable boundary as rendered Apps.
func registerJobHandlers(
	queueManager *queues.Manager,
) *jobHandlerRegistration {
	_ = queueManager
	return &jobHandlerRegistration{}
}
`

// TestGeneratedJobTypeName verifies grouped names gain stable identities without changing ungrouped compatibility.
func TestGeneratedJobTypeName(t *testing.T) {
	tests := []struct {
		name       string
		rawName    string
		structName string
		want       string
	}{
		{name: "ungrouped compatibility", rawName: "SyncReports", structName: "SyncReportsJob", want: "syncreports"},
		{name: "grouped", rawName: "Billing:SyncReports", structName: "SyncReportsJob", want: "billing:sync-reports"},
		{name: "nested group", rawName: "Billing:Reports:SyncDaily", structName: "SyncDailyJob", want: "billing:reports:sync-daily"},
		{name: "invalid group falls back", rawName: "Billing:", structName: "BillingJob", want: "billing"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := generatedJobTypeName(tt.rawName, tt.structName); got != tt.want {
				t.Fatalf("generatedJobTypeName(%q, %q) = %q, want %q", tt.rawName, tt.structName, got, tt.want)
			}
		})
	}
}

func TestJobCmdStampsQueueName(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)

	if err := os.WriteFile("go.mod", []byte("module example.com/testapp\n\ngo 1.24\n"), 0644); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}
	if err := os.MkdirAll("wire", 0755); err != nil {
		t.Fatalf("mkdir wire: %v", err)
	}
	if err := os.WriteFile(filepath.Join("wire", "inject_jobs_app.go"), []byte(jobWireFixture), 0644); err != nil {
		t.Fatalf("write inject_jobs_app.go: %v", err)
	}

	cmd := &JobCmd{Name: "GenerateReport", Queue: "reports"}
	if err := cmd.Run(); err != nil {
		t.Fatalf("JobCmd.Run returned error: %v", err)
	}

	body, err := os.ReadFile(filepath.Join("internal", "jobs", "generate_report_job.go"))
	if err != nil {
		t.Fatalf("read generated job: %v", err)
	}
	if !strings.Contains(string(body), `.OnQueue("reports")`) {
		t.Fatalf("expected generated job to dispatch on reports queue, got:\n%s", string(body))
	}
	if !strings.Contains(string(body), `const GenerateReportJobTypeName = "generatereport"`) {
		t.Fatalf("expected ungrouped job identity to remain compatible, got:\n%s", string(body))
	}
	makertest.AssertContains(t, filepath.Join("wire", "inject_jobs_app.go"), []string{
		"jobsGenerateReportJob *jobs.GenerateReportJob",
		"queueManager.Register(jobs.GenerateReportJobTypeName, jobsGenerateReportJob.HandleTask)",
	})
}

func TestJobCmdRemoveDeletesFileAndWiring(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)

	makertest.WriteFile(t, "go.mod", "module example.com/testapp\n\ngo 1.24\n")
	makertest.WriteFile(t, filepath.Join("wire", "inject_jobs_app.go"), jobWireFixture)

	create := &JobCmd{Name: "Reports:Generate", Queue: "reports"}
	if err := create.Run(); err != nil {
		t.Fatalf("create job: %v", err)
	}

	outputPath := filepath.Join("internal", "reports", "generate_job.go")
	makertest.AssertContains(t, outputPath, []string{
		"package reports",
		`const GenerateJobTypeName = "reports:generate"`,
		"type GenerateJob struct",
		`.OnQueue("reports")`,
	})
	makertest.AssertContains(t, filepath.Join("wire", "inject_jobs_app.go"), []string{
		`"example.com/testapp/internal/reports"`,
		"reports.NewGenerateJob",
		"reportsGenerateJob *reports.GenerateJob",
		"queueManager.Register(reports.GenerateJobTypeName, reportsGenerateJob.HandleTask)",
	})

	remove := &JobCmd{Name: "Reports:Generate", Remove: true}
	if err := remove.Run(); err != nil {
		t.Fatalf("remove job: %v", err)
	}

	makertest.AssertMissing(t, outputPath)
	makertest.AssertNotContains(t, filepath.Join("wire", "inject_jobs_app.go"), []string{
		`"example.com/testapp/internal/reports"`,
		"reports.NewGenerateJob",
		"reportsGenerateJob *reports.GenerateJob",
		"queueManager.Register(reports.GenerateJobTypeName, reportsGenerateJob.HandleTask)",
	})
}

func TestJobCmdUsesActiveApp(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	t.Setenv("FORJ_APP", "reporting")

	makertest.WriteFile(t, "go.mod", "module example.com/testapp\n\ngo 1.24\n")
	makertest.WriteFile(t, filepath.Join("app", "wire", "inject_jobs_app.go"), jobWireFixture)
	makertest.WriteFile(t, filepath.Join("app", "reporting", "wire", "inject_jobs_app.go"), jobWireFixture)

	cmd := &JobCmd{Name: "Reports:Generate", Queue: "reports"}
	if err := cmd.Run(); err != nil {
		t.Fatalf("create targeted job: %v", err)
	}

	makertest.AssertContains(t, filepath.Join("app", "reporting", "wire", "inject_jobs_app.go"), []string{
		`"example.com/testapp/internal/reports"`,
		"reports.NewGenerateJob",
		"reportsGenerateJob *reports.GenerateJob",
		"queueManager.Register(reports.GenerateJobTypeName, reportsGenerateJob.HandleTask)",
	})
	makertest.AssertNotContains(t, filepath.Join("app", "wire", "inject_jobs_app.go"), []string{
		`"example.com/testapp/internal/reports"`,
		"reports.NewGenerateJob",
	})
}

package makecmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"goforj.dev/makecmd/internal/makertest"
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

// TestJobCmdStampsQueueName checks routing without a per-job Wire provider.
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
	if !strings.Contains(string(body), `var GenerateReportJob = queue.Define[GenerateReport]("generatereport")`) {
		t.Fatalf("expected ungrouped job identity to remain compatible, got:\n%s", string(body))
	}
	makertest.AssertContains(t, filepath.Join("wire", "inject_jobs_app.go"), []string{
		"jobs.GenerateReportJob.Register(queueManager, jobs.HandleGenerateReport)",
	})
	makertest.AssertNotContains(t, filepath.Join("wire", "inject_jobs_app.go"), []string{
		"jobs.NewGenerateReportJob", "*jobs.GenerateReportJob",
	})
}

func TestJobCmdRemoveDeletesFileAndWiring(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)

	makertest.WriteFile(t, "go.mod", "module example.com/testapp\n\ngo 1.24\n")
	makertest.WriteFile(t, filepath.Join("wire", "inject_jobs_app.go"), jobWireFixture)

	create := &JobCmd{Name: "Reports:Generate", Queue: "reports"}
	checkPreview(t, create, &create.DryRun, &create.Diff)
	if err := create.Run(); err != nil {
		t.Fatalf("create job: %v", err)
	}

	outputPath := filepath.Join("internal", "reports", "generate_job.go")
	makertest.AssertContains(t, outputPath, []string{
		"package reports",
		`var GenerateJob = queue.Define[Generate]("reports:generate")`,
		"func HandleGenerate(ctx context.Context, payload Generate) error",
		`.OnQueue("reports")`,
	})
	makertest.AssertContains(t, filepath.Join("wire", "inject_jobs_app.go"), []string{
		`"example.com/testapp/internal/reports"`,
		"reports.GenerateJob.Register(queueManager, reports.HandleGenerate)",
	})

	remove := &JobCmd{Name: "Reports:Generate", Remove: true}
	if err := remove.Run(); err != nil {
		t.Fatalf("remove job: %v", err)
	}

	makertest.AssertMissing(t, outputPath)
	makertest.AssertNotContains(t, filepath.Join("wire", "inject_jobs_app.go"), []string{
		`"example.com/testapp/internal/reports"`,
		"reports.GenerateJob.Register(queueManager, reports.HandleGenerate)",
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
		"reports.GenerateJob.Register(queueManager, reports.HandleGenerate)",
	})
	makertest.AssertNotContains(t, filepath.Join("app", "wire", "inject_jobs_app.go"), []string{
		`"example.com/testapp/internal/reports"`,
	})
}

// TestJobCmdLegacyWiring keeps older registrations from surviving removal or regeneration.
func TestJobCmdLegacyWiring(t *testing.T) {
	for _, action := range []string{"remove", "regenerate"} {
		t.Run(action, func(t *testing.T) {
			t.Chdir(t.TempDir())
			makertest.WriteFile(t, "go.mod", "module example.com/testapp\n\ngo 1.27\n")
			path := filepath.Join("wire", "inject_jobs_app.go")
			const legacy = "queueManager.Register(reports.GenerateJobTypeName, reportsGenerateJob.HandleTask)"
			wire := strings.Replace(jobWireFixture, "_ = queueManager", legacy, 1)
			wire = strings.Replace(wire, "registerJobHandlers,", "registerJobHandlers,\n\treports.NewGenerateJob,", 1)
			wire = strings.Replace(wire, "queueManager *queues.Manager,", "queueManager *queues.Manager,\n\treportsGenerateJob *reports.GenerateJob,", 1)
			makertest.WriteFile(t, path, wire)
			if action == "remove" {
				makertest.WriteFile(t, filepath.Join("internal", "reports", "generate_job.go"), "package reports\n")
			}
			cmd := &JobCmd{Name: "Reports:Generate", Remove: action == "remove"}
			if err := cmd.Run(); err != nil {
				t.Fatal(err)
			}
			makertest.AssertNotContains(t, path, []string{legacy, "reports.NewGenerateJob,", "reportsGenerateJob *reports.GenerateJob,"})
			if !cmd.Remove {
				makertest.AssertContains(t, path, []string{"reports.GenerateJob.Register(queueManager, reports.HandleGenerate)"})
				makertest.AssertNotContains(t, filepath.Join("internal", "reports", "generate_job.go"), []string{".OnQueue(", "json.Marshal"})
			}
		})
	}
}

// TestJobCmdSharedPackage keeps sibling registrations intact through regeneration and removal.
func TestJobCmdSharedPackage(t *testing.T) {
	t.Chdir(t.TempDir())
	makertest.WriteFile(t, "go.mod", "module example.com/testapp\n\ngo 1.27\n")
	path := filepath.Join("wire", "inject_jobs_app.go")
	makertest.WriteFile(t, path, jobWireFixture)
	makertest.WriteFile(t, filepath.Join("internal", "billing", "service.go"), "package billing\ntype Service struct{}\nfunc (Service) SendInvoice() {}\n")
	for _, name := range []string{"Billing:SendInvoice", "Billing:RefundJob", "Billing:SendInvoice"} {
		if err := (&JobCmd{Name: name}).Run(); err != nil {
			t.Fatal(err)
		}
	}
	const send = "billing.SendInvoiceJob.Register(queueManager, billing.HandleSendInvoice)"
	const refund = "billing.RefundJob.Register(queueManager, billing.HandleRefund)"
	const pkg = `"example.com/testapp/internal/billing"`
	if err := (&JobCmd{Name: "Billing:SendInvoice", Remove: true, DryRun: true}).Run(); err != nil {
		t.Fatal(err)
	}
	wire, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{send, refund, pkg} {
		if strings.Count(string(wire), line) != 1 {
			t.Fatalf("expected one %q after dry run:\n%s", line, wire)
		}
	}
	if err := (&JobCmd{Name: "Billing:SendInvoice", Remove: true}).Run(); err != nil {
		t.Fatal(err)
	}
	makertest.AssertContains(t, path, []string{refund, pkg})
	makertest.AssertNotContains(t, path, []string{send})
}

// TestJobCmdConflicts verifies that a failed generation preserves app code and wiring.
func TestJobCmdConflicts(t *testing.T) {
	for name, decl := range map[string]string{
		"payload":    "type Send struct{}",
		"definition": "var X, SendJob = 1, 2",
		"handler":    "func HandleSend() {}",
		"custom":     "type Custom struct{}",
		"invalid":    "type Bad struct{",
	} {
		t.Run(name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			makertest.WriteFile(t, "go.mod", "module example.com/testapp\n")
			wire := filepath.Join("wire", "inject_jobs_app.go")
			makertest.WriteFile(t, wire, jobWireFixture)
			path := filepath.Join("internal", "reports", "service.go")
			target := filepath.Join("internal", "reports", "send_job.go")
			if name == "custom" {
				path = target
			}
			body := "package reports\n" + decl + "\n"
			makertest.WriteFile(t, path, body)
			if err := (&JobCmd{Name: "Reports:Send"}).Run(); err == nil || !strings.Contains(err.Error(), path) {
				t.Fatalf("expected a diagnostic for %s, got %v", path, err)
			}
			for file, want := range map[string]string{path: body, wire: jobWireFixture} {
				if got, err := os.ReadFile(file); err != nil || string(got) != want {
					t.Fatalf("changed %s: %v", file, err)
				}
			}
			if _, err := os.Stat(target); path != target && !os.IsNotExist(err) {
				t.Fatal("wrote job despite conflict")
			}
		})
	}
}

// TestJobCmdRemoveOtherFile keeps a live registration when its definition uses a different filename.
func TestJobCmdRemoveOtherFile(t *testing.T) {
	t.Chdir(t.TempDir())
	makertest.WriteFile(t, "go.mod", "module example.com/testapp\n")
	wire := filepath.Join("wire", "inject_jobs_app.go")
	const handler = "jobs.HelloJob.Register(queueManager, jobs.HandleHello)"
	makertest.WriteFile(t, wire, strings.Replace(jobWireFixture, "_ = queueManager", handler, 1))
	makertest.WriteFile(t, filepath.Join("internal", "jobs", "example_hello_job.go"), "package jobs\nvar HelloJob = 1\n")
	if err := (&JobCmd{Name: "Hello", Remove: true}).Run(); err == nil || !strings.Contains(err.Error(), "HelloJob") {
		t.Fatalf("expected a conflict with HelloJob, got %v", err)
	}
	makertest.AssertContains(t, wire, []string{handler})
}

package makecmd

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"goforj.dev/console"
)

// TestQueueCmdConfiguresNamedQueue verifies direct queue creation updates the queue env section.
func TestQueueCmdConfiguresNamedQueue(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	writeQueueEnv(t, `.env`, `APP_NAME=test

# Queue
QUEUE_DRIVER=redis
QUEUE_SUPPORTED_DRIVERS=redis
QUEUE_WORKERS=30
QUEUE_NAME=default
QUEUE_SERVER_LOG_LEVEL=error
QUEUE_SHUTDOWN_TIMEOUT=10s
# Named queues can prioritize work by allocating workers:
# QUEUE_EMAILS_NAME=emails
# QUEUE_EMAILS_WORKERS=6
# QUEUE_REPORTS_NAME=reports
# QUEUE_REPORTS_WORKERS=2
`)

	cmd := &QueueCmd{Name: "emails", Workers: 6}
	if err := cmd.Run(); err != nil {
		t.Fatalf("QueueCmd.Run returned error: %v", err)
	}

	assertQueueEnvContains(t, `.env`, []string{
		"QUEUE_EMAILS_NAME=emails",
		"QUEUE_EMAILS_WORKERS=6",
		"# QUEUE_REPORTS_NAME=reports",
	})
	assertQueueEnvNotContains(t, `.env`, []string{
		"# QUEUE_EMAILS_NAME=emails",
		"# QUEUE_EMAILS_WORKERS=6",
		"QUEUE_QUEUES",
	})
}

// TestQueueCmdConfiguresBackendOverride verifies backend names can differ from resource names.
func TestQueueCmdConfiguresBackendOverride(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	writeQueueEnv(t, `.env`, `# Queue
QUEUE_DRIVER=redis
# Named queues can prioritize work by allocating workers:
`)

	cmd := &QueueCmd{Name: "reports", Workers: 2, BackendName: "production-report-jobs"}
	if err := cmd.Run(); err != nil {
		t.Fatalf("QueueCmd.Run returned error: %v", err)
	}

	assertQueueEnvContains(t, `.env`, []string{
		"QUEUE_REPORTS_NAME=production-report-jobs",
		"QUEUE_REPORTS_WORKERS=2",
	})
}

// TestQueueCmdPreservesSectionSpacingWithoutAnchor verifies compact env files keep their next section separated.
func TestQueueCmdPreservesSectionSpacingWithoutAnchor(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	writeQueueEnv(t, `.env`, `# Queue
# Available drivers: null,sync,workerpool,redis,nats,sqs,rabbitmq,sqlite,postgres,mysql
QUEUE_DRIVER=workerpool
QUEUE_SUPPORTED_DRIVERS=workerpool,redis
QUEUE_WORKERS=30
QUEUE_SHUTDOWN_TIMEOUT=10s

# Runtime
SCHEDULER_SUBPROCESS_SHUTDOWN_TIMEOUT=
`)

	cmd := &QueueCmd{Name: "reports", Workers: 2}
	if err := cmd.Run(); err != nil {
		t.Fatalf("QueueCmd.Run returned error: %v", err)
	}

	content := readQueueEnv(t, `.env`)
	want := "QUEUE_SHUTDOWN_TIMEOUT=10s\nQUEUE_REPORTS_NAME=reports\nQUEUE_REPORTS_WORKERS=2\n\n# Runtime"
	if !strings.Contains(content, want) {
		t.Fatalf("expected named queue before the section separator:\n%s", content)
	}
}

// TestQueueCmdInsertsAfterNamedQueueExamples verifies new queues do not split the anchor from examples.
func TestQueueCmdInsertsAfterNamedQueueExamples(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	writeQueueEnv(t, `.env`, `# Queue
QUEUE_DRIVER=redis
QUEUE_SUPPORTED_DRIVERS=redis
QUEUE_WORKERS=30
QUEUE_NAME=default
QUEUE_SERVER_LOG_LEVEL=error
QUEUE_SHUTDOWN_TIMEOUT=10s
# Named queues can prioritize work by allocating workers:
# QUEUE_EMAILS_NAME=emails
# QUEUE_EMAILS_WORKERS=6
# QUEUE_REPORTS_NAME=reports
# QUEUE_REPORTS_WORKERS=2
METRICS_JOBS_PORT=9101
`)

	cmd := &QueueCmd{Name: "report-processing", Workers: 30}
	if err := cmd.Run(); err != nil {
		t.Fatalf("QueueCmd.Run returned error: %v", err)
	}

	content := readQueueEnv(t, `.env`)
	assertQueueEnvContains(t, `.env`, []string{
		"# QUEUE_REPORTS_WORKERS=2\nQUEUE_REPORT_PROCESSING_NAME=report-processing",
		"QUEUE_REPORT_PROCESSING_WORKERS=30\nMETRICS_JOBS_PORT=9101",
	})
	if strings.Contains(content, "# Named queues can prioritize work by allocating workers:\nQUEUE_REPORT_PROCESSING_NAME") {
		t.Fatalf("expected queue config after examples, got:\n%s", content)
	}
}

// TestQueueCmdUpdatesExistingValues verifies repeated runs update instead of duplicating keys.
func TestQueueCmdUpdatesExistingValues(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	writeQueueEnv(t, `.env`, `# Queue
QUEUE_EMAILS_NAME=emails
QUEUE_EMAILS_WORKERS=4
`)

	cmd := &QueueCmd{Name: "emails", Workers: 8}
	if err := cmd.Run(); err != nil {
		t.Fatalf("QueueCmd.Run returned error: %v", err)
	}

	content := readQueueEnv(t, `.env`)
	if strings.Count(content, "QUEUE_EMAILS_WORKERS=") != 1 {
		t.Fatalf("expected one workers key, got:\n%s", content)
	}
	assertQueueEnvContains(t, `.env`, []string{
		"QUEUE_EMAILS_NAME=emails",
		"QUEUE_EMAILS_WORKERS=8",
	})
}

// TestQueueCmdRemoveDeletesQueueEnvKeys verifies removal only deletes generated concrete keys.
func TestQueueCmdRemoveDeletesQueueEnvKeys(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	writeQueueEnv(t, `.env`, `# Queue
# Named queues can prioritize work by allocating workers:
# QUEUE_EMAILS_NAME=emails
# QUEUE_EMAILS_WORKERS=6
QUEUE_EMAILS_NAME=emails
QUEUE_EMAILS_WORKERS=8
QUEUE_REPORTS_NAME=reports
QUEUE_REPORTS_WORKERS=2
`)

	cmd := &QueueCmd{Name: "emails", Remove: true}
	if err := cmd.Run(); err != nil {
		t.Fatalf("QueueCmd.Run returned error: %v", err)
	}

	assertQueueEnvContains(t, `.env`, []string{
		"# QUEUE_EMAILS_NAME=emails",
		"# QUEUE_EMAILS_WORKERS=6",
		"QUEUE_REPORTS_NAME=reports",
		"QUEUE_REPORTS_WORKERS=2",
	})
	assertQueueEnvNotContains(t, `.env`, []string{
		"\nQUEUE_EMAILS_NAME=emails",
		"\nQUEUE_EMAILS_WORKERS=8",
	})
}

// TestQueueCmdCreatesMissingQueueSection verifies the env editor can create a missing section.
func TestQueueCmdCreatesMissingQueueSection(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	writeQueueEnv(t, `.env`, `APP_NAME=test
`)

	cmd := &QueueCmd{Name: "billing-reports", Workers: 3}
	if err := cmd.Run(); err != nil {
		t.Fatalf("QueueCmd.Run returned error: %v", err)
	}

	assertQueueEnvContains(t, `.env`, []string{
		"# Queue",
		"# Named queues can prioritize work by allocating workers:",
		"QUEUE_BILLING_REPORTS_NAME=billing-reports",
		"QUEUE_BILLING_REPORTS_WORKERS=3",
	})
}

// TestQueueCmdRequiresName verifies non-interactive missing input fails with a clean example.
func TestQueueCmdRequiresName(t *testing.T) {
	queuePromptConsole(t, "", false)
	err := (&QueueCmd{Workers: 6}).Run()
	if err == nil {
		t.Fatal("expected missing queue name error")
	}
	message := err.Error()
	if !strings.Contains(message, "missing queue name") {
		t.Fatalf("expected missing queue name error, got %q", message)
	}
	if !strings.Contains(message, "example:") || !strings.Contains(message, "make:queue emails --workers 6") {
		t.Fatalf("expected example in missing queue name error, got %q", message)
	}
}

// TestQueueCmdRequiresWorkers verifies direct mode requires an explicit worker allocation.
func TestQueueCmdRequiresWorkers(t *testing.T) {
	queuePromptConsole(t, "", false)
	err := (&QueueCmd{Name: "emails"}).Run()
	if err == nil {
		t.Fatal("expected missing workers error")
	}
	if !strings.Contains(err.Error(), "missing workers") {
		t.Fatalf("expected missing workers error, got %q", err.Error())
	}
}

// queuePromptConsole drives the same Console prompts used by an interactive terminal.
func queuePromptConsole(t *testing.T, input string, interactive bool) *strings.Builder {
	t.Helper()
	previous := console.Default()
	t.Cleanup(func() { console.SetDefault(previous) })
	out := new(strings.Builder)
	console.SetDefault(console.New(console.Config{Stdin: strings.NewReader(input), Stdout: out, Stderr: out, InteractiveEnabled: &interactive, Color: console.ColorNever}))
	return out
}

// TestQueuePrompts retries invalid answers and derives the backend from the accepted name.
func TestQueuePrompts(t *testing.T) {
	t.Chdir(t.TempDir())
	out := queuePromptConsole(t, "\n emails \nzero\n0\n6\n\n", true)
	if err := (&QueueCmd{}).Run(); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Resource name", "Example: emails.", "Enter a value.", "workers must be a number", "workers must be greater than 0", "Backend queue name [emails]"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q in %q", want, out)
		}
	}
	data, err := os.ReadFile(".env")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"QUEUE_EMAILS_NAME=emails", "QUEUE_EMAILS_WORKERS=6"} {
		if !strings.Contains(string(data), want) {
			t.Fatalf("missing %q in %s", want, data)
		}
	}
}

// TestQueuePromptFlags keeps explicit arguments and skips optional questions for complete commands.
func TestQueuePromptFlags(t *testing.T) {
	out := queuePromptConsole(t, "3\npriority\n", true)
	m := queueResourceMaker(".env")
	values, err := m.resolveValues(ResourceInput{"name": "emails"})
	if err != nil || values["backend"] != "priority" || values["workers"] != "3" || strings.Contains(out.String(), "Resource name") {
		t.Fatalf("%v %v %q", values, err, out)
	}
	out.Reset()
	values, err = m.resolveValues(ResourceInput{"name": "emails", "workers": "2"})
	if err != nil || values["backend"] != "emails" || out.Len() != 0 {
		t.Fatalf("%v %v %q", values, err, out)
	}
}

// TestQueuePromptEOF verifies interrupted input cannot write a partial queue.
func TestQueuePromptEOF(t *testing.T) {
	t.Chdir(t.TempDir())
	queuePromptConsole(t, "emails\n2\n", true)
	if err := (&QueueCmd{}).Run(); !errors.Is(err, io.EOF) {
		t.Fatalf("expected EOF, got %v", err)
	}
	if _, err := os.Stat(".env"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unexpected env file, stat error %v", err)
	}
}

// writeQueueEnv writes test env content.
func writeQueueEnv(t *testing.T, path string, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Clean(path), []byte(content), 0644); err != nil {
		t.Fatalf("write env: %v", err)
	}
}

// readQueueEnv reads test env content.
func readQueueEnv(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		t.Fatalf("read env: %v", err)
	}
	return string(data)
}

// assertQueueEnvContains verifies env content contains all snippets.
func assertQueueEnvContains(t *testing.T, path string, snippets []string) {
	t.Helper()
	content := readQueueEnv(t, path)
	for _, snippet := range snippets {
		if !strings.Contains(content, snippet) {
			t.Fatalf("expected %s to contain %q, got:\n%s", path, snippet, content)
		}
	}
}

// assertQueueEnvNotContains verifies env content does not contain any snippet.
func assertQueueEnvNotContains(t *testing.T, path string, snippets []string) {
	t.Helper()
	content := readQueueEnv(t, path)
	for _, snippet := range snippets {
		if strings.Contains(content, snippet) {
			t.Fatalf("expected %s not to contain %q, got:\n%s", path, snippet, content)
		}
	}
}

// TestQueueReplay preserves the file identity on a no-op and rejects a stale update.
func TestQueueReplay(t *testing.T) {
	t.Chdir(t.TempDir())
	cmd := &QueueCmd{Name: "posts", Workers: 2}
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(".env")
	if err != nil {
		t.Fatal(err)
	}
	if out := checkPreview(t, cmd, &cmd.DryRun, &cmd.Diff); !strings.Contains(out, "Already current") {
		t.Fatal(out)
	}
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	if after, err := os.Stat(".env"); err != nil || !os.SameFile(before, after) {
		t.Fatalf("repeat replaced .env: %v", err)
	}
	edit, _, err := planEnvSection(".env", queueEnvSectionHeader, queueNamedInsertAfter, []EnvWrite{{Key: "QUEUE_POSTS_WORKERS", Value: "3"}})
	if err != nil {
		t.Fatal(err)
	}
	const custom = "QUEUE_POSTS_WORKERS=4\n"
	writeQueueEnv(t, ".env", custom)
	if err := replaceState(edit.path, edit.before, edit.after); err == nil || readQueueEnv(t, ".env") != custom {
		t.Fatalf("stale write: %v", err)
	}
}

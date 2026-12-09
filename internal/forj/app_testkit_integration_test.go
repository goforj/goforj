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

	"github.com/goforj/goforj/internal/testkit"
)

// TestRenderedAppTestkit verifies that an app owner can use the generated harnesses with plain Go tests.
func TestRenderedAppTestkit(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "project")
	forj := testkit.EnsureIntegrationForjBinary(t)
	env := testkit.ProcessGoEnv(testkit.EnsureIntegrationToolsDir(t), nil)
	run := func(dir, executable string, args ...string) {
		t.Helper()
		if output, err := runAppTestkitCommand(t, dir, env, executable, args...); err != nil {
			t.Fatalf("%s %v: %v\n%s", filepath.Base(executable), args, err, output)
		}
	}
	repository, err := testkit.RepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	run(dir, "go", "mod", "init", "example.com/app-testkit")
	run(dir, "go", "mod", "edit", "-replace=github.com/goforj/goforj="+repository)
	run(root, forj, "new", "--no-interaction", "--name=Testkit", "--module=example.com/app-testkit",
		"--path="+dir, "--components=web_api,metrics", "--atlas=skip", "--allow-non-empty")
	run(dir, forj, "make:app", "admin", "--components", "web-api,database-sqlite")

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
import "github.com/goforj/goforj/schema"
// init includes the fixture in its connection stream.
func init() { Migrations.Add(Reports{}) }
type Reports struct{}
func (Reports) Up(s *schema.Editor) { s.SQL("CREATE TABLE reports (id INTEGER PRIMARY KEY, title TEXT NOT NULL)") }
func (Reports) Down(s *schema.Editor) { s.DropTable("reports") }
`)
	writeAppTestkitFile(t, dir, "migrations/app/default/2026_01_01_000001_wrong_app.go",
		`package migrations
import "github.com/goforj/goforj/schema"
// init includes the fixture in its connection stream.
func init() { Migrations.Add(WrongApp{}) }
type WrongApp struct{}
func (WrongApp) Up(s *schema.Editor) { s.SQL("CREATE TABLE wrong_app (id INTEGER PRIMARY KEY)") }
func (WrongApp) Down(s *schema.Editor) { s.DropTable("wrong_app") }
`)
	run(dir, forj, "render")
	run(dir, "go", "test", "./...")
	dependencies, err := runAppTestkitCommand(t, dir, env, "go", "list", "-deps", "./cmd/app", "./cmd/admin")
	if err != nil || strings.Contains(dependencies, "example.com/app-testkit/internal/testhttp") ||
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
	output, err := runAppTestkitCommand(t, dir, failureEnv, "go", "test", "./internal/testing/app", "-run", "^TestAppTestkitBootFailure$")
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
	output, err = runAppTestkitCommand(t, dir, failureEnv, "go", "test", "./internal/testing/app", "-run", "^TestAppTestkitResponseFailure$")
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

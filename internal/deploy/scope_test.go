package deploy

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRuntimeCommand distinguishes source commands from runtime commands before any target lookup.
func TestRuntimeCommand(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.MkdirAll("cmd/admin", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join("cmd", "admin", "main.go"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir("bin", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join("bin", "worker"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		args []string
		want bool
	}{
		{nil, false},
		{[]string{"--help"}, false},
		{[]string{"--dev", "--help"}, false},
		{[]string{"help", "about"}, true},
		{[]string{"help", "build"}, false},
		{[]string{"help", "admin", "migrate"}, true},
		{[]string{"admin", "--help"}, true},
		{[]string{"resources:migrate", "--apply"}, false},
		{[]string{"backup:plan", "--help"}, false},
		{[]string{"help", "backup:plan"}, false},
		{[]string{"admin", "backup:create"}, false},
		{[]string{"admin", "backup:plan", "--help"}, false},
		{[]string{"help", "admin", "backup:plan"}, false},
		{[]string{"admin", "help", "backup:plan"}, false},
		{[]string{"--dev=false", "admin", "backup:plan"}, false},
		{[]string{"worker", "backup:plan", "--help"}, false},
		{[]string{"--unknown", "backup:plan"}, true},
		{[]string{"backup:unknown"}, false},
		{[]string{"backup"}, true},
		{[]string{"__complete", ""}, false},
		{[]string{"about"}, true},
		{[]string{"--debug", "about"}, true},
		{[]string{"--unknown", "build"}, true},
		{[]string{"-x", "about"}, true},
		{[]string{"--dev=false", "build"}, false},
		{[]string{"dev"}, false},
		{[]string{"run"}, false},
		{[]string{"new"}, false},
		{[]string{"make:controller", "Reports"}, false},
		{[]string{"env:set", "TOKEN", "value"}, false},
		{[]string{"project:describe"}, false},
		{[]string{"atlas:mcp"}, false},
		{[]string{"build:api-index"}, false},
		{[]string{"openapi:validate"}, false},
		{[]string{"test:render"}, false},
		{[]string{"test:event-pipeline"}, true},
		{[]string{"use", "production"}, false},
		{[]string{"deploy", "--dry-run"}, false},
		{[]string{"deploy:rollback"}, false},
		{[]string{"host:provision"}, false},
		{[]string{"up"}, true},
		{[]string{"down"}, true},
		{[]string{"ps"}, true},
		{[]string{"logs", "-f"}, true},
		{[]string{"start"}, true},
		{[]string{"stop"}, true},
		{[]string{"restart"}, true},
		{[]string{"route:list"}, true},
		{[]string{"migrate"}, true},
		{[]string{"reports:sync"}, true},
		{[]string{"admin", "make:controller", "Reports"}, false},
		{[]string{"admin", "reports:sync"}, true},
		{[]string{"unknown", "reports:sync"}, true},
		{[]string{"reports:sync", "build"}, true},
		{[]string{"--", "app", "build"}, false},
		{[]string{"--", "app", "make:controller", "Reports"}, false},
		{[]string{"--", "app", "about"}, true},
		{[]string{"--", "app"}, true},
	} {
		if got := runtimeCommand(test.args); got != test.want {
			t.Errorf("runtimeCommand(%q) = %v, want %v", test.args, got, test.want)
		}
	}
}

// TestExplicitSourceCommand keeps one-shot source commands separate from explicitly selected App commands.
func TestExplicitSourceCommand(t *testing.T) {
	for _, test := range []struct {
		args []string
		want bool
	}{
		{nil, false},
		{[]string{"build"}, true},
		{[]string{"backup:plan", "--help"}, true},
		{[]string{"help", "backup:plan"}, true},
		{[]string{"--dev", "backup:create"}, true},
		{[]string{"admin", "backup:create"}, false},
		{[]string{"--", "app", "backup:create"}, false},
		{[]string{"dev"}, true},
		{[]string{"run"}, true},
		{[]string{"make:controller", "Reports"}, true},
		{[]string{"--dev=false", "build"}, true},
		{[]string{"help", "build"}, true},
		{[]string{"build", "--help"}, true},
		{[]string{"help"}, false},
		{[]string{"--help"}, false},
		{[]string{"deploy"}, false},
		{[]string{"completion", "--help"}, false},
		{[]string{"help", "use"}, false},
		{[]string{"app", "build"}, false},
		{[]string{"admin", "make:controller", "Reports"}, false},
		{[]string{"--", "app", "build"}, false},
		{[]string{"help", "app", "build"}, false},
		{[]string{"help", "build", "--", "about"}, false},
		{[]string{"reports:sync", "build"}, false},
	} {
		if got := explicitSourceCommand(test.args); got != test.want {
			t.Errorf("explicitSourceCommand(%q) = %v, want %v", test.args, got, test.want)
		}
	}
}

// TestBackupOwnershipBeforeTargetLookup protects local backups even when the selected target cannot load.
func TestBackupOwnershipBeforeTargetLookup(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("FORJ_CONFIG_DIR", "relative-invalid-directory")
	if err := os.MkdirAll("cmd/admin", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("cmd/admin/main.go", nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"backup:plan", "--help"}, {"help", "backup:plan"},
		{"backup:create"}, {"admin", "backup:create"},
		{"admin", "backup:plan", "--help"}, {"help", "admin", "backup:plan"},
	} {
		cmd, handled, err := Dispatch(args, io.Discard)
		if cmd != nil || handled || err != nil {
			t.Errorf("local backup %q: cmd=%v, handled=%v, error=%v", args, cmd, handled, err)
		}
	}
	for _, args := range [][]string{
		{"use", "production", "backup:create"},
		{"use", "production", "--no-interaction", "backup:plan", "--help"},
		{"use", "production", "help", "backup:plan"},
	} {
		cmd, handled, err := Dispatch(args, io.Discard)
		if cmd != nil || !handled || err == nil || !strings.Contains(err.Error(), "runs locally") {
			t.Errorf("one-shot backup %q: cmd=%v, handled=%v, error=%v", args, cmd, handled, err)
		}
	}
}

// TestExplicitAppOwnsBackupNames preserves runtime commands after deliberate one-shot App selection.
func TestExplicitAppOwnsBackupNames(t *testing.T) {
	fakeHost(t, `
"exec -i") echo selected-app;;
`)
	for _, selector := range [][]string{{"app"}, {"--", "app"}} {
		args := append([]string{"use", "production", "--no-interaction"}, selector...)
		args = append(args, "backup:create")
		var out bytes.Buffer
		cmd, handled, err := Dispatch(args, &out)
		if cmd != nil || !handled || err != nil || out.String() != "selected-app\n" {
			t.Errorf("explicit App backup %q: cmd=%v, handled=%v, error=%v, output=%q", args, cmd, handled, err, out.String())
		}
	}
	calls, err := os.ReadFile("docker.log")
	if err != nil || strings.Count(string(calls), "/app backup:create") != 2 {
		t.Fatalf("App backup did not reach selected App twice: %q, %v", calls, err)
	}
}

package deploy

import (
	"os"
	"path/filepath"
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

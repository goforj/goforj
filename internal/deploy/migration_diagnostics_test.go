package deploy

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"goforj.dev/internal/compose"
)

// TestMigrationDiagnosticsPrivacy keeps App output out of unattended failures while preserving explicit log access.
func TestMigrationDiagnosticsPrivacy(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	const marker = "AUDIT_ONLY_MIGRATION_OUTPUT"
	const fixture = `#!/bin/sh
printf '%s\n' "$*" >> calls
case "$*" in
 *"ps --all --quiet migrate_app") echo container ;;
 "wait container") echo 39 ;;
 *"logs --tail 30 migrate_app") echo AUDIT_ONLY_MIGRATION_OUTPUT; echo AUDIT_ONLY_MIGRATION_OUTPUT >&2 ;;
esac
`
	for _, tc := range []struct {
		name, ci, parent string
		handoff, verbose bool
	}{
		{name: "portable"},
		{name: "CI portable", ci: "true"},
		{name: "managed child", parent: strconv.Itoa(os.Getppid())},
		{name: "CI managed child", ci: "true", parent: strconv.Itoa(os.Getppid())},
		{name: "untrusted target hint", parent: "123"},
		{name: "handoff", handoff: true},
		{name: "CI handoff", ci: "true", handoff: true},
		{name: "verbose handoff", handoff: true, verbose: true},
		{name: "CI verbose handoff", ci: "true", handoff: true, verbose: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			t.Chdir(root)
			t.Setenv("PATH", root)
			t.Setenv("CI", tc.ci)
			t.Setenv(deploymentParent, tc.parent)
			t.Setenv(migrationTarget, "stage")
			if err := os.WriteFile("docker", []byte(fixture), 0700); err != nil {
				t.Fatal(err)
			}
			output, err := os.Create(filepath.Join(root, "stderr"))
			if err != nil {
				t.Fatal(err)
			}
			previous := os.Stderr
			os.Stderr = output
			t.Cleanup(func() { os.Stderr = previous; _ = output.Close() })
			d := composeDeployment{Binding: compose.Binding{Project: "shop", Migrations: []string{"migrate_app"}}}
			if tc.handoff {
				stack := migratedHTTPStack()
				stack.work = &releaseWork{dir: root, target: "stage"}
				_, err = stack.prepareMigratedHandoff(t.Context(), nil, nil, []string{"app"}, tc.verbose)
			} else {
				_, err = d.migrateBeforeReplace(t.Context(), []string{"compose"}, []string{"app", "migrate_app"})
			}
			if err == nil || !strings.Contains(err.Error(), "migration migrate_app failed") || !strings.Contains(err.Error(), "exit status 39") || strings.Contains(err.Error(), marker) {
				t.Fatalf("unexpected migration failure: %v", err)
			}
			hint := "forj logs --tail 30 migrate_app"
			if tc.handoff || tc.parent == strconv.Itoa(os.Getppid()) {
				hint = "forj use stage logs --tail 30 migrate_app"
			}
			if !strings.Contains(err.Error(), hint) {
				t.Fatalf("missing destination-specific logs guidance: %v", err)
			}
			data, readErr := os.ReadFile(output.Name())
			if readErr != nil || strings.Contains(string(data), marker) != tc.verbose {
				t.Fatalf("unexpected log visibility: %q, %v", data, readErr)
			}
			calls, readErr := os.ReadFile("calls")
			if readErr != nil || strings.Contains(string(calls), "logs --tail 30") != tc.verbose {
				t.Fatalf("unexpected automatic log fetch: %q, %v", calls, readErr)
			}
			logs, err := d.command(t.Context(), []string{"logs", "--tail", "30", "migrate_app"})
			if err != nil {
				t.Fatal(err)
			}
			logs.Stdout, logs.Stderr = output, output
			if err := logs.Run(); err != nil {
				t.Fatal(err)
			}
			data, readErr = os.ReadFile(output.Name())
			if readErr != nil || !strings.Contains(string(data), marker) {
				t.Fatalf("explicit logs lost App output: %q, %v", data, readErr)
			}
		})
	}
}

// TestMigrationFailureGuidance avoids suggesting migration logs when production settings prevent activation.
func TestMigrationFailureGuidance(t *testing.T) {
	for _, first := range []bool{false, true} {
		t.Run(map[bool]string{false: "update", true: "first release"}[first], func(t *testing.T) {
			h := fakeHost(t, "")
			t.Setenv("CI", "true")
			if err := h.prepareWork([]byte("APP_KEY=changed\n"), nil, nil); err != nil {
				t.Fatal(err)
			}
			defer h.work.close()
			h.record.Pending = &pendingRelease{Release: h.record.History.Active, Environment: h.record.Environment}
			history := h.record.History
			if first {
				history = deploymentHistory{}
			}
			stack := newDeploymentStack(h.project)
			stack.Migrations = []string{"migrate_app"}
			err := (Cmd{Target: h.name}).activateStaged(compose.WithDockerContext(t.Context(), "fixture"), &stack, h, history)
			if err == nil || !strings.Contains(err.Error(), "production settings have changed") {
				t.Fatalf("lost activation failure: %v", err)
			}
			if strings.Contains(err.Error(), "logs --tail 30") {
				t.Fatalf("unrelated failure suggested migration logs: %v", err)
			}
		})
	}
}

// TestMigrationBuildFailureGuidance avoids requesting migration logs before any migration has started.
func TestMigrationBuildFailureGuidance(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	for _, handoff := range []bool{false, true} {
		t.Run(map[bool]string{false: "portable", true: "handoff"}[handoff], func(t *testing.T) {
			root := t.TempDir()
			t.Chdir(root)
			t.Setenv("PATH", root)
			if err := os.WriteFile("docker", []byte("#!/bin/sh\nexit 2\n"), 0700); err != nil {
				t.Fatal(err)
			}
			var err error
			if handoff {
				stack := migratedHTTPStack()
				stack.work = &releaseWork{dir: root, target: "stage"}
				_, err = stack.prepareMigratedHandoff(t.Context(), nil, nil, []string{"app"}, false)
			} else {
				d := composeDeployment{Binding: compose.Binding{Migrations: []string{"migrate_app"}}}
				_, err = d.migrateBeforeReplace(t.Context(), []string{"compose"}, []string{"app", "migrate_app"})
			}
			if err == nil || !strings.Contains(err.Error(), "build release") || strings.Contains(err.Error(), "logs --tail") {
				t.Fatalf("build failure suggested migration logs: %v", err)
			}
		})
	}
}

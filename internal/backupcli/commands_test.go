package backupcli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"goforj.dev/command"
	"goforj.dev/internal/commandtest"
	"goforj.dev/internal/deploy/targets"
	"goforj.dev/internal/testkit"
)

// TestBackupHelp explains ownership without resolving a personal deployment or companion.
func TestBackupHelp(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("FORJ_CONFIG_DIR", "invalid-relative-directory")
	t.Setenv("PATH", t.TempDir())
	commands := []command.Definition{NewCreateCmd(), NewListCmd(), NewPlanCmd(), NewPruneCmd(), NewRestoreCmd(), NewStatusCmd(), NewVerifyCmd()}
	for _, operation := range []string{"create", "list", "plan", "prune", "restore", "status", "verify"} {
		for _, args := range [][]string{{"backup:" + operation, "--help"}, {"help", "backup:" + operation}} {
			output := testkit.CaptureStdout(t, func() {
				if err := commandtest.Execute(t.Context(), args, commands...); err != nil {
					t.Fatal(err)
				}
			})
			for _, want := range []string{"checkout's App configuration and environment", "forj use", "may be remote", "Backup paths"} {
				if !strings.Contains(output, want) {
					t.Errorf("%q help missing %q: %s", args, want, output)
				}
			}
			if operation == "restore" && !strings.Contains(output, "Restore writes to the database and storage targets configured by this checkout.") {
				t.Fatal(output)
			}
		}
	}
}

// TestBackupRunConfigurationCue covers companion success and failure without contacting a deployment.
func TestBackupRunConfigurationCue(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("FORJ_CONFIG_DIR", t.TempDir())
	selection := targets.Selection{Name: "production", Project: "shop-production", Host: "deploy@unreachable.invalid", Daemon: "fixture-daemon"}
	if err := targets.Select(selection); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DB_DRIVER", "sqlite")
	t.Setenv("DB_CONNECTIONS", "")
	t.Setenv("DB_SUPPORTED_CONNECTIONS", "")
	diagnostics, err := os.Create(filepath.Join(t.TempDir(), "stderr"))
	if err != nil {
		t.Fatal(err)
	}
	previous := os.Stderr
	os.Stderr = diagnostics
	t.Cleanup(func() { os.Stderr = previous; diagnostics.Close() })
	output := testkit.CaptureStdout(t, func() {
		if err := (&PlanCmd{JSON: true}).Run(); err != nil {
			t.Fatal(err)
		}
	})
	if !json.Valid([]byte(output)) || !strings.Contains(output, "db.default") {
		t.Fatalf("plan stdout is not resource JSON: %q", output)
	}
	t.Setenv("DB_DRIVER", "unsupported")
	for _, c := range []struct {
		operation string
		command   interface{ Run() error }
	}{
		{"create", &CreateCmd{Path: "backups"}},
		{"list", &ListCmd{Path: "backups"}},
		{"prune", &PruneCmd{Path: "backups", DryRun: true, Keep: 14}},
		{"restore", &RestoreCmd{From: "missing-backup"}},
		{"status", &StatusCmd{Path: "backups"}},
		{"verify", &VerifyCmd{From: "missing-backup"}},
	} {
		testkit.CaptureStdout(t, func() {
			err := c.command.Run()
			if c.operation == "restore" && err == nil {
				t.Fatal("restore accepted a missing backup")
			}
		})
	}
	if got, err := targets.Active(); err != nil || got != selection {
		t.Fatalf("backup changed the personal selection: %+v, %v", got, err)
	}
	data, err := os.ReadFile(diagnostics.Name())
	if err != nil {
		t.Fatal(err)
	}
	for _, operation := range []string{"plan", "create", "list", "prune", "restore", "status", "verify"} {
		if want := "backup:" + operation + ": using checkout App configuration and environment"; !strings.Contains(string(data), want) {
			t.Errorf("stderr missing %q: %s", want, data)
		}
	}
	for _, want := range []string{"the personal deployment selection does not apply", "Restore targets are the databases and storage configured by this checkout", "--dry-run"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("stderr missing %q: %s", want, data)
		}
	}
}

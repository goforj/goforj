package forj

import (
	"os"
	"path/filepath"
	"testing"

	"goforj.dev/internal/clioutput"
	"goforj.dev/project"
)

// TestDevInitialLaunch verifies ownership across migration, server startup, and a concurrent rebuild.
func TestDevInitialLaunch(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.Mkdir("bin", 0755); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	const binary = "./bin/app"
	if err := os.WriteFile(binary, data, 0755); err != nil {
		t.Fatal(err)
	}
	config := &project.Config{
		Dev:    project.DevConfig{Apps: map[string]project.DevApp{"app": {}}},
		Render: project.RenderConfig{Components: project.Components{WebAPI: true, DatabaseSQLite: true}},
	}
	for _, mode := range []string{"unchanged", "replace source", "truncate copy", "remove copy", "abort"} {
		t.Run(mode, func(t *testing.T) {
			var launch devInitialLaunch
			defer launch.cleanup()
			cmd, err := launch.migrationCommand(config)
			if err != nil {
				t.Fatal(err)
			}
			snapshot := launch.pending.Load()
			if snapshot == nil || cmd != clioutput.ShellQuote(snapshot.Path())+" migrate" {
				t.Fatalf("unexpected migration command %q", cmd)
			}
			switch mode {
			case "replace source":
				if err := os.Rename(binary, filepath.Join("bin", "previous")); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(binary, data, 0755); err != nil {
					t.Fatal(err)
				}
			case "truncate copy":
				if err := os.Truncate(snapshot.Path(), 0); err != nil {
					t.Fatal(err)
				}
			case "remove copy":
				if err := os.Remove(snapshot.Path()); err != nil {
					t.Fatal(err)
				}
			case "abort":
				launch.cleanup()
				if _, err := os.Stat(snapshot.Path()); !os.IsNotExist(err) {
					t.Fatalf("aborted setup left a copy: %v", err)
				}
				return
			}
			prepared, err := launch.take(binary)
			if err != nil {
				t.Fatal(err)
			}
			defer prepared.Cleanup()
			if (prepared == snapshot) != (mode == "unchanged") {
				t.Fatalf("unexpected snapshot reuse for %s", mode)
			}
			if prepared != snapshot {
				if _, err := os.Stat(snapshot.Path()); !os.IsNotExist(err) {
					t.Fatalf("stale snapshot left behind: %v", err)
				}
			}
			launch.cleanup()
			if _, err := os.Stat(prepared.Path()); err != nil {
				t.Fatalf("cleanup removed a claimed executable: %v", err)
			}
			if launch.pending.Load() != nil {
				t.Fatal("snapshot available for a second launch")
			}
		})
	}
}

// TestDevInitialLaunchOverrides preserves user-defined build and runtime commands.
func TestDevInitialLaunchOverrides(t *testing.T) {
	for name, app := range map[string]project.DevApp{
		"disabled":       {Run: &project.DevAppCommand{Disabled: true}},
		"custom run":     {Run: &project.DevAppCommand{Exec: "custom"}},
		"custom build":   {Build: &project.DevAppCommand{Exec: "custom"}},
		"disabled build": {Build: &project.DevAppCommand{Disabled: true}},
	} {
		t.Run(name, func(t *testing.T) {
			config := &project.Config{
				Dev:    project.DevConfig{Apps: map[string]project.DevApp{"app": app}},
				Render: project.RenderConfig{Components: project.Components{WebAPI: true, DatabaseSQLite: true}},
			}
			var launch devInitialLaunch
			cmd, err := launch.migrationCommand(config)
			if err != nil || cmd != "./bin/app migrate" {
				t.Fatalf("migration command = %q, %v", cmd, err)
			}
		})
	}
}

// TestDevInitialLaunchInvalidBinary prevents migrations from running a partial or missing managed build.
func TestDevInitialLaunchInvalidBinary(t *testing.T) {
	t.Chdir(t.TempDir())
	config := &project.Config{
		Dev:    project.DevConfig{Apps: map[string]project.DevApp{"app": {}}},
		Render: project.RenderConfig{Components: project.Components{WebAPI: true, DatabaseSQLite: true}},
	}
	var launch devInitialLaunch
	defer launch.cleanup()
	if _, err := launch.migrationCommand(config); !os.IsNotExist(err) {
		t.Fatalf("missing binary error = %v", err)
	}
	if err := os.Mkdir("bin", 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("bin/app", []byte("partial"), 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := launch.migrationCommand(config); err == nil || launch.pending.Load() != nil {
		t.Fatal("accepted a partial executable")
	}
}

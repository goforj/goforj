package makecmd

import (
	"path/filepath"
	"strings"
	"testing"

	"goforj.dev/makecmd/internal/makertest"
)

func TestCommandTargetUsesLowercaseSignatureName(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{name: "bare pascal command", raw: "Wow", want: "wow"},
		{name: "grouped pascal command", raw: "BillingPortal:UsageReports:SyncNow", want: "billing-portal:usage-reports:sync-now"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := &CommandCmd{}
			target := cmd.resolveCommandTargetFromName(tt.raw)
			if target.commandName != tt.want {
				t.Fatalf("command name = %q, want %q", target.commandName, tt.want)
			}
		})
	}
}

func TestCommandTargetNormalizesExplicitSignatureName(t *testing.T) {
	cmd := &CommandCmd{CmdName: "Reports:SyncNow"}
	target := cmd.resolveCommandTargetFromName("Sync")
	if target.commandName != "reports:sync-now" {
		t.Fatalf("command name = %q, want reports:sync-now", target.commandName)
	}
}

func TestCommandCmdRemoveDeletesFileAndWiring(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)

	makertest.WriteFile(t, "go.mod", "module example.com/testapp\n\ngo 1.24\n")
	makertest.WriteFile(t, filepath.Join("internal", "cmd", "wire.go"), `package cmd

import "github.com/goforj/wire"

var AppCommandSet = wire.NewSet(
)
`)
	makertest.WriteFile(t, filepath.Join("internal", "cmd", "app_commands.go"), `package cmd

type Commands struct {
}

func (r *Commands) CommandList() []command.Definition {
    return []command.Definition{
    }
}

func NewCommands(
) *Commands {
	return &Commands{
	}
}
`)

	create := &CommandCmd{Name: "Reports:Sync", OutputDir: defaultCommandOutputDir}
	checkPreview(t, create, &create.DryRun, &create.Diff)
	if err := create.Run(); err != nil {
		t.Fatalf("create command: %v", err)
	}

	if out := checkPreview(t, create, &create.DryRun, &create.Diff); strings.Contains(out, "@@") {
		t.Fatalf("repeat changed registration: %s", out)
	}
	outputPath := filepath.Join("internal", "reports", "sync_cmd.go")
	makertest.AssertContains(t, outputPath, []string{
		"package reports",
		`cmd.Name("reports:sync")`, `cmd.Summary("Sync command")`,
	})
	makertest.AssertContains(t, filepath.Join("internal", "cmd", "wire.go"), []string{
		`"example.com/testapp/internal/reports"`,
		"reports.NewSyncCmd",
	})
	makertest.AssertContains(t, filepath.Join("internal", "cmd", "app_commands.go"), []string{
		`"example.com/testapp/internal/reports"`,
		"ReportsSyncCmd reports.SyncCmd",
		"reportsSyncCmd *reports.SyncCmd",
		"&r.ReportsSyncCmd,",
	})

	remove := &CommandCmd{Name: "Reports:Sync", OutputDir: defaultCommandOutputDir, Remove: true}
	if err := remove.Run(); err != nil {
		t.Fatalf("remove command: %v", err)
	}

	makertest.AssertMissing(t, outputPath)
	makertest.AssertNotContains(t, filepath.Join("internal", "cmd", "wire.go"), []string{
		`"example.com/testapp/internal/reports"`,
		"reports.NewSyncCmd",
	})
	makertest.AssertNotContains(t, filepath.Join("internal", "cmd", "app_commands.go"), []string{
		`"example.com/testapp/internal/reports"`,
		"ReportsSyncCmd reports.SyncCmd",
		"reportsSyncCmd *reports.SyncCmd",
		"&r.ReportsSyncCmd,",
	})
}

func TestCommandCmdUsesActiveApp(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	t.Setenv("FORJ_APP", "reporting")

	makertest.WriteFile(t, "go.mod", "module example.com/testapp\n\ngo 1.24\n")
	makertest.WriteFile(t, filepath.Join("app", "wire", "inject_cmd_app.go"), `package wire

import "github.com/goforj/wire"

var appCommandSet = wire.NewSet(
)
`)
	makertest.WriteFile(t, filepath.Join("app", "commands.go"), `package app

type Commands struct {
}

func (r *Commands) CommandList() []command.Definition {
    return []command.Definition{
    }
}

func NewCommands(
) *Commands {
	return &Commands{
	}
}
`)
	makertest.WriteFile(t, filepath.Join("app", "reporting", "wire", "inject_cmd_app.go"), `package wire

import "github.com/goforj/wire"

var appCommandSet = wire.NewSet(
)
`)
	makertest.WriteFile(t, filepath.Join("app", "reporting", "commands.go"), `package reportingapp

type Commands struct {
}

func (r *Commands) CommandList() []command.Definition {
    return []command.Definition{
    }
}

func NewCommands(
) *Commands {
	return &Commands{
	}
}
`)

	cmd := &CommandCmd{Name: "Reports:Sync", OutputDir: defaultCommandOutputDir}
	if err := cmd.Run(); err != nil {
		t.Fatalf("create targeted command: %v", err)
	}

	makertest.AssertContains(t, filepath.Join("app", "reporting", "wire", "inject_cmd_app.go"), []string{
		`"example.com/testapp/internal/reports"`,
		"reports.NewSyncCmd",
	})
	makertest.AssertContains(t, filepath.Join("app", "reporting", "commands.go"), []string{
		`"example.com/testapp/internal/reports"`,
		"ReportsSyncCmd reports.SyncCmd",
		"reportsSyncCmd *reports.SyncCmd",
		"&r.ReportsSyncCmd,",
	})
	makertest.AssertNotContains(t, filepath.Join("app", "wire", "inject_cmd_app.go"), []string{
		`"example.com/testapp/internal/reports"`,
		"reports.NewSyncCmd",
	})
	makertest.AssertNotContains(t, filepath.Join("app", "commands.go"), []string{
		`"example.com/testapp/internal/reports"`,
		"ReportsSyncCmd reports.SyncCmd",
		"reportsSyncCmd *reports.SyncCmd",
		"&r.ReportsSyncCmd,",
	})
}

// TestFrameworkMakerNames reserves enabled makers after their implementations move out of Project source.
func TestFrameworkMakerNames(t *testing.T) {
	root := t.TempDir()
	makertest.WriteFile(t, filepath.Join(root, ".goforj.yml"), "project_name: Example\nmodule_name: example.com/app\nrender:\n  components: [cli, web_api]\n")
	owners := discoverProjectCommandNames(root, "")
	for _, name := range []string{"make:command", "make:migration", "make:controller"} {
		if owners[name] == "" {
			t.Errorf("%s is available for duplicate registration", name)
		}
	}
	if owners["make:model"] != "" {
		t.Fatal("reserved a database command in a Project without a database")
	}
}

// TestCommandRegistration checks App-specific receiver names and unconverted registrations.
func TestCommandRegistration(t *testing.T) {
	line, err := commandRegistration([]string{"func (app *Commands) CommandList() []command.Definition {"}, "ExportCmd")
	if err != nil || strings.TrimSpace(line) != "&app.ExportCmd," {
		t.Fatalf("registration %q: %v", line, err)
	}
	if _, err := commandRegistration([]string{"type Commands struct{}"}, "ExportCmd"); err == nil {
		t.Fatal("missing CommandList accepted")
	}
}

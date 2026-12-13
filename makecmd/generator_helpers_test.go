package makecmd

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"goforj.dev/makecmd/internal/maker"
)

func TestGeneratedPackageHelpersUseCompactLowercaseSegments(t *testing.T) {
	if got := maker.GeneratedPackageSegment("BillingPortal"); got != "billingportal" {
		t.Fatalf("package segment = %q, want billingportal", got)
	}
	if got := generatedPackageName(filepath.Join("internal", "billing_portal"), "fallback"); got != "billingportal" {
		t.Fatalf("package name = %q, want billingportal", got)
	}
	if got := maker.GeneratedPackagePathParts([]string{"BillingPortal", "UsageReports"}); !reflect.DeepEqual(got, []string{"billingportal", "usagereports"}) {
		t.Fatalf("package path parts = %#v, want [billingportal usagereports]", got)
	}
	if got := maker.GeneratedPackagePathPartsFromPath("Internal/BillingPortal"); !reflect.DeepEqual(got, []string{"internal", "billingportal"}) {
		t.Fatalf("package path parts from path = %#v, want [internal billingportal]", got)
	}
	if got := generatedPackageRef(filepath.Join("internal", "billing_portal"), "fallback"); got != "billingportal" {
		t.Fatalf("package ref = %q, want billingportal", got)
	}
}

func TestActiveAppPaths(t *testing.T) {
	t.Setenv("FORJ_APP", "")
	t.Setenv("FORJ_APP", "")

	if got := maker.ActiveAppFile("commands.go"); got != filepath.Join("app", "commands.go") {
		t.Fatalf("default app file = %q, want app/commands.go", got)
	}
	if got := maker.ActiveAppWireFile("inject_cmd_app.go"); got != filepath.Join("app", "wire", "inject_cmd_app.go") {
		t.Fatalf("default app wire file = %q, want app/wire/inject_cmd_app.go", got)
	}

	t.Setenv("FORJ_APP", "reporting")
	if got := maker.ActiveAppFile("commands.go"); got != filepath.Join("app", "reporting", "commands.go") {
		t.Fatalf("additional app file = %q, want app/reporting/commands.go", got)
	}
	if got := maker.ActiveAppWireFile("inject_cmd_app.go"); got != filepath.Join("app", "reporting", "wire", "inject_cmd_app.go") {
		t.Fatalf("additional app wire file = %q, want app/reporting/wire/inject_cmd_app.go", got)
	}

	t.Setenv("FORJ_APP", "../reporting")
	if got := maker.ActiveAppFile("commands.go"); got != filepath.Join("app", "commands.go") {
		t.Fatalf("unsafe app file = %q, want app/commands.go", got)
	}
}

func TestInsertIntoCallBlockExpandsSingleLineCalls(t *testing.T) {
	lines := []string{
		"package wire",
		"",
		"var appCommandSet = wire.NewSet()",
	}
	updated, err := insertIntoCallBlock("inject.go", lines, "var appCommandSet = wire.NewSet(", "\treports.NewSyncCmd,")
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(updated, "\n")
	for _, want := range []string{
		"var appCommandSet = wire.NewSet(",
		"\treports.NewSyncCmd,",
		")",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("expected expanded call to contain %q, got:\n%s", want, got)
		}
	}
}

// TestProviderEditsKeepComments ensures nested calls and parentheses in comments cannot redirect an insertion.
func TestProviderEditsKeepComments(t *testing.T) {
	lines := strings.Split(`package wire

import (
 "github.com/goforj/wire" // Keep the framework import.
)

// var appCommandSet = wire.NewSet()
var appCommandSet = wire.NewSet(wire.Value(")"), existing) // Keep this set.
`, "\n")
	lines = insertImportIfMissing(lines, "example.com/blog/reports", "")
	lines, err := insertIntoCallBlock("inject.go", lines, "var appCommandSet = wire.NewSet(", "\treports.NewSyncCmd,")
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(lines, "\n")
	for _, want := range []string{"// Keep the framework import.", "// var appCommandSet = wire.NewSet()", `wire.Value(")"), existing,`, "reports.NewSyncCmd,", ") // Keep this set."} {
		if !strings.Contains(got, want) {
			t.Fatalf("lost %q in %s", want, got)
		}
	}
}

// TestProviderReplay checks the intended set even when the same constructor appears elsewhere.
func TestProviderReplay(t *testing.T) {
	const marker = "var appCommandSet = wire.NewSet("
	for _, args := range []string{"reports.NewSyncCmd)", "\n reports.NewSyncCmd, // Custom command.\n)"} {
		src := "package wire\n" + marker + args
		got, err := insertIntoCallBlock("inject.go", strings.Split(src, "\n"), marker, "reports.NewSyncCmd,")
		if err != nil || strings.Join(got, "\n") != src {
			t.Fatalf("replay changed registration: %v, %v", got, err)
		}
	}
	other := []string{"package wire", "var other = wire.NewSet(", "reports.NewSyncCmd,", ")"}
	if _, err := insertIntoCallBlock("inject.go", other, marker, "reports.NewSyncCmd,"); err == nil {
		t.Fatal("accepted registration in a different set")
	}
}

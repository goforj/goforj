package process

import (
	"strings"
	"testing"
)

// TestWindowsCommandStartupFailed limits fixture retries to loader diagnostics that precede test execution.
func TestWindowsCommandStartupFailed(t *testing.T) {
	const assemblerFailure = "go: error obtaining buildID for go tool asm: exit status 0xc0000142"
	const compilerFailure = `github.com/fsnotify/fsnotify/internal: C:\hostedtoolcache\windows\go\1.27.5\x64\pkg\tool\windows_amd64\compile.exe: exit status 0xc0000142` +
		"\nFAIL\texample.com/featurefixtures/internal/resources/features [build failed]\nFAIL\n"
	goTest := []string{"go", "test", "./internal/resources/features"}
	shell := []string{"sh", "-c", "true"}
	for _, test := range []struct {
		name     string
		args     []string
		exitCode int
		output   string
		want     bool
	}{
		{name: "silent loader exit", args: shell, exitCode: -1073741502, want: true},
		{name: "loader exit with script output", args: shell, exitCode: -1073741502, output: "script started"},
		{name: "ordinary shell exit", args: shell, exitCode: 1},
		{name: "Go compiler startup", args: goTest, exitCode: 1, output: compilerFailure, want: true},
		{name: "Windows line endings", args: goTest, exitCode: 1, output: strings.ReplaceAll(compilerFailure, "\n", "\r\n"), want: true},
		{name: "compiler error", args: goTest, exitCode: 1, output: strings.Replace(compilerFailure, "0xc0000142", "2", 1)},
		{name: "incomplete compiler output", args: goTest, exitCode: 1, output: strings.TrimSuffix(compilerFailure, "FAIL\n")},
		{name: "other diagnostic", args: goTest, exitCode: 1, output: "syntax error\n" + compilerFailure},
		{name: "assertion after compiler failure", args: goTest, exitCode: 1, output: compilerFailure + "--- FAIL: TestOther\n"},
		{name: "unrelated executable", args: goTest, exitCode: 1, output: strings.Replace(compilerFailure, "compile.exe", "fixture.exe", 1)},
		{name: "Go assembler startup", args: goTest, exitCode: 1, output: assemblerFailure + "\r\n", want: true},
		{name: "repeated assembler diagnostics", args: goTest, exitCode: 1, output: assemblerFailure + "\n" + assemblerFailure, want: true},
		{name: "assembly assertion failure", args: goTest, exitCode: 1, output: "go: error obtaining buildID for go tool asm: exit status 2"},
		{name: "fixture assertion", args: goTest, exitCode: 1, output: "--- FAIL: TestFeatureLifecycle"},
		{name: "mixed failure output", args: goTest, exitCode: 1, output: assemblerFailure + "\n--- FAIL: TestFeatureLifecycle"},
		{name: "diagnostic from another executable", args: shell, exitCode: 1, output: assemblerFailure},
		{name: "diagnostic from another Go command", args: []string{"go", "mod", "tidy"}, exitCode: 1, output: assemblerFailure},
		{name: "Go executable without arguments", args: []string{"go"}, exitCode: 1, output: assemblerFailure},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := windowsCommandStartupFailed(test.args, test.exitCode, test.output); got != test.want {
				t.Fatalf("retry = %v, want %v", got, test.want)
			}
		})
	}
}

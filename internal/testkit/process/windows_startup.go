// Package process runs subprocesses for test fixtures.
package process

import (
	"errors"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"
)

// IsWindowsDLLInitFailure recognizes STATUS_DLL_INIT_FAILED in either signed or unsigned exit status form.
func IsWindowsDLLInitFailure(exitCode int) bool {
	return uint32(exitCode) == 0xC0000142
}

// RetryWindowsStartup reruns a test fixture at most twice when it reports a Windows process startup failure.
func RetryWindowsStartup(t testing.TB, goos string, startupFailed func() bool) {
	t.Helper()
	for attempt := 1; ; attempt++ {
		failed := startupFailed()
		if !failed || goos != "windows" || attempt == 3 {
			return
		}
		t.Logf("Windows process failed during startup (STATUS_DLL_INIT_FAILED), retry %d/2", attempt)
		time.Sleep(25 * time.Millisecond)
	}
}

// CombinedOutputWithWindowsStartupRetry reruns a fixture with a fresh command after a recognized loader failure.
func CombinedOutputWithWindowsStartupRetry(t testing.TB, newCommand func() *exec.Cmd) ([]byte, error) {
	t.Helper()
	var output []byte
	var err error
	RetryWindowsStartup(t, runtime.GOOS, func() bool {
		command := newCommand()
		output, err = command.CombinedOutput()
		var exit *exec.ExitError
		return errors.As(err, &exit) && windowsCommandStartupFailed(command.Args, exit.ExitCode(), string(output))
	})
	return output, err
}

// windowsCommandStartupFailed limits retries to loader failures before any test runs.
func windowsCommandStartupFailed(args []string, exitCode int, output string) bool {
	if IsWindowsDLLInitFailure(exitCode) {
		return output == ""
	}
	if exitCode != 1 || len(args) < 2 || args[0] != "go" || args[1] != "test" {
		return false
	}
	if compilerStartupFailure.MatchString(output) {
		return true
	}
	// Go reports the assembler's status while probing its build ID, before the fixture runs.
	const assemblerFailure = "go: error obtaining buildID for go tool asm: exit status 0xc0000142"
	for line := range strings.SplitSeq(strings.TrimSpace(output), "\n") {
		if strings.TrimSpace(line) != assemblerFailure {
			return false
		}
	}
	return true
}

// compilerStartupFailure requires the complete single-package build failure so
// a second diagnostic or failed assertion never causes a fixture to run again.
var compilerStartupFailure = regexp.MustCompile(`^\S+: [A-Za-z]:\\[^\r\n]+\\pkg\\tool\\windows_\w+\\compile\.exe: exit status 0xc0000142\r?\n` +
	`FAIL[ \t]+\S+[ \t]+\[build failed\]\r?\nFAIL\r?\n?$`)

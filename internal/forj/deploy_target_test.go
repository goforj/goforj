package forj

import (
	"os"
	"runtime"
	"strings"
	"testing"
)

// TestDeploymentListenerTarget requires a successful deployment and verifies live identity on every check.
func TestDeploymentListenerTarget(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("PATH", dir)
	for _, path := range []string{deploymentDir, "_data/forj"} {
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path, data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0700); err != nil {
			t.Fatal(err)
		}
	}
	check := func(want string) {
		t.Helper()
		err := verifyListenerTarget(t.Context())
		if (err == nil) != (want == "") || err != nil && !strings.Contains(err.Error(), want) {
			t.Fatalf("expected %q, got %v", want, err)
		}
	}
	write("docker", `#!/bin/sh
test "$*" = "--host ssh://deploy@host info --format {{.ID}}" || exit 2
echo "Docker warning" >&2
if test "$DAEMON" = fail; then echo "host offline" >&2; exit 1; fi
echo "$DAEMON"
`)
	write(deploymentDir+"/.env", "")
	check("no matching release")
	write(deploymentDir+".yml", "custom")
	check("user-owned")
	stack := newDeploymentStack("shop")
	bind := func(host string) {
		t.Helper()
		if err := stack.bindSource(host); err != nil {
			t.Fatal(err)
		}
	}
	bind("bad host")
	write(releaseHistoryPath, "{")
	check("read " + releaseHistoryPath)
	write(releaseHistoryPath, `{"Active":{"Project":"shop","Daemon":"prod"}}`)
	check("SSH host")
	bind("deploy@host")
	for daemon, want := range map[string]string{"prod": "", "other": "differs", "": "differs", "fail": "host offline"} {
		t.Setenv("DAEMON", daemon)
		check(want)
	}
}

package cli

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestLocalRuntimeCLIExitStatus exercises the real CLI entrypoint in the compiled test subprocess.
func TestLocalRuntimeCLIExitStatus(t *testing.T) {
	if args := os.Getenv("FORJ_TEST_LOCAL_RUNTIME_ARGS"); args != "" {
		os.Args = append([]string{"forj"}, strings.Split(args, "\n")...)
		Run()
		os.Exit(0)
	}
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Compose fixture")
	}
	root := t.TempDir()
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	t.Setenv("FORJ_CONFIG_DIR", t.TempDir())
	t.Setenv("FORJ_APP", "")
	config := "project_name: Example\nmodule_name: example.com/app\ndev:\n  pre:\n    - name: Run Docker Compose\n      cmd: docker-compose up -d\n"
	if err := os.WriteFile(filepath.Join(root, ".goforj.yml"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	for _, operation := range []string{"ps", "logs", "start", "stop", "restart"} {
		for _, code := range []int{17, 130} {
			t.Run(fmt.Sprintf("%s/%d", operation, code), func(t *testing.T) {
				script := fmt.Sprintf("#!/bin/sh\nprintf 'compose failure\\n' >&2\nexit %d\n", code)
				if err := os.WriteFile(filepath.Join(bin, "docker-compose"), []byte(script), 0700); err != nil {
					t.Fatal(err)
				}
				child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestLocalRuntimeCLIExitStatus$")
				child.Dir = root
				child.Env = append(os.Environ(), "FORJ_TEST_LOCAL_RUNTIME_ARGS="+operation)
				output, err := child.CombinedOutput()
				var exit *exec.ExitError
				if !errors.As(err, &exit) || exit.ExitCode() != code {
					t.Fatalf("CLI exit = %v, want %d; output: %s", err, code, output)
				}
				if string(output) != "compose failure\n" {
					t.Fatalf("CLI output = %q, want only streamed Compose diagnostic", output)
				}
			})
		}
	}
}

// TestLocalRuntimeEmptyOutput protects scripts that inspect container IDs or count JSON results.
func TestLocalRuntimeEmptyOutput(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".goforj.yml"), []byte("project_name: Example\nmodule_name: example.com/app\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FORJ_CONFIG_DIR", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	t.Setenv("FORJ_APP", "")
	for _, tc := range []struct{ args, want string }{
		{"ps\n--format\njson", "[]\n"}, {"ps\n--format=json", "[]\n"}, {"ps\n-q", ""}, {"ps\n--quiet", ""}, {"ps\n--quiet\n--format=json", ""},
	} {
		child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestLocalRuntimeCLIExitStatus$")
		child.Dir = root
		child.Env = append(os.Environ(), "FORJ_TEST_LOCAL_RUNTIME_ARGS="+tc.args)
		output, err := child.CombinedOutput()
		if err != nil || string(output) != tc.want {
			t.Errorf("%q produced %q (%v), want %q", tc.args, output, err, tc.want)
		}
	}
}

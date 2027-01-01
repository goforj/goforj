//go:build !windows

package cli

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"goforj.dev/internal/compose"
)

// TestDeploymentCLIChildExitStatus exercises signals from real Docker children
// through direct dispatch and the portable bundle's locked command wrapper.
func TestDeploymentCLIChildExitStatus(t *testing.T) {
	if args := os.Getenv("FORJ_TEST_DEPLOYMENT_CLI_ARGS"); args != "" {
		os.Args = append([]string{"forj"}, strings.Split(args, "\n")...)
		Run()
		os.Exit(0)
	}
	t.Setenv("FORJ_CONFIG_DIR", t.TempDir())
	t.Setenv("DOCKER_CONTEXT", "fixture")
	t.Setenv("DOCKER_HOST", "")
	for _, mode := range []string{"direct", "locked"} {
		for _, result := range []struct {
			name, script string
			code         int
			uncertain    bool
		}{
			{"interrupt", "kill -INT $$", 130, true},
			{"terminate", "kill -TERM $$", 143, true},
			{"transport", "exit 255", 255, true},
			{"failure", "exit 17", 17, false},
		} {
			t.Run(mode+"/"+result.name, func(t *testing.T) {
				root := t.TempDir()
				binding := "project: signal-fixture\nfiles: [compose.yaml]\napps:\n  app: {service: app, binary: /app}\n"
				args := []string{"stop"}
				if mode == "locked" {
					binding = compose.GeneratedHeader + binding
					args = []string{"--confirm", "signal-fixture", "stop"}
				}
				docker := `#!/bin/sh
set -eu
if [ "$1" = --context ]; then shift 2; fi
case "$1 $2" in
"volume create") printf '%s\n' "${4#*=}" >owner ;;
"volume inspect") /bin/cat owner ;;
"volume rm") /bin/rm owner ;;
"volume ls"|"ps -a") ;;
"compose --project-name") printf 'compose diagnostic\n' >&2; ` + result.script + ` ;;
*) exit 79 ;;
esac
`
				for name, body := range map[string]string{
					"forj.deploy.yml": binding,
					"compose.yaml":    "services:\n  app: {image: scratch}\n",
					"docker":          docker,
				} {
					if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0700); err != nil {
						t.Fatal(err)
					}
				}
				child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestDeploymentCLIChildExitStatus$")
				child.Dir = root
				child.Env = append(os.Environ(), "PATH="+root, "FORJ_TEST_DEPLOYMENT_CLI_ARGS="+strings.Join(args, "\n"))
				output, err := child.CombinedOutput()
				var exit *exec.ExitError
				if !errors.As(err, &exit) || exit.ExitCode() != result.code {
					t.Fatalf("CLI exit = %v, want %d; output: %s", err, result.code, output)
				}
				if !strings.Contains(string(output), "compose diagnostic\n") {
					t.Fatalf("missing Docker diagnostic: %s", output)
				}
				_, lockErr := os.Stat(filepath.Join(root, "owner"))
				retained := mode == "locked" && result.uncertain
				if retained && lockErr != nil || !retained && !os.IsNotExist(lockErr) {
					t.Fatalf("lock retained = %v, stat error = %v", retained, lockErr)
				}
				if retained && !strings.Contains(string(output), "kept forj-deploy-lock-signal-fixture") {
					t.Fatalf("missing lock recovery advice: %s", output)
				}
			})
		}
	}
}

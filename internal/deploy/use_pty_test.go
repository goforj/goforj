//go:build darwin || dragonfly || freebsd || linux || netbsd || openbsd

package deploy

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"
)

// TestDeploymentUsePTY exercises destination pinning and command handoff on a controlling terminal.
func TestDeploymentUsePTY(t *testing.T) {
	if os.Getenv("FORJ_USE_PTY_HELPER") == "1" {
		if err := (&UseCmd{Target: "qa-eu"}).Run(t.Context()); err != nil {
			t.Fatal(err)
		}
		return
	}
	for _, ending := range []string{"exit\r", "\x04"} {
		t.Run(map[string]string{"exit\r": "exit", "\x04": "EOF"}[ending], func(t *testing.T) {
			root := t.TempDir()
			if err := os.Mkdir(filepath.Join(root, "deploy"), 0700); err != nil {
				t.Fatal(err)
			}
			const binding = `project: shop-qa
host: ops@host
files: [compose.yml]
apps:
  app: {service: api, binary: /app}
`
			const docker = `#!/bin/sh
set -eu
test -z "${DOCKER_HOST:-}"
test -z "${DOCKER_CONTEXT:-}"
test "$1 $2" = "--host ssh://ops@host"
shift 2
printf '%s\n' "$*" >>calls
case "$*" in
  'info --format {{.ID}}') echo qa-daemon ;;
  'compose --project-name shop-qa --env-file /dev/null --file compose.yml ps --format table {{.Service}}\t{{.Status}}\t{{.Ports}}') echo PTY-PS ;;
  'compose --project-name shop-qa --env-file /dev/null --file compose.yml ps -a --format table {{.Service}}\t{{.Status}}\t{{.Ports}}') echo PTY-ALL ;;
  'compose --project-name shop-qa --env-file /dev/null --file compose.yml ps --format json') echo PTY-JSON ;;
  'compose --project-name shop-qa --env-file /dev/null --file compose.yml ps -q') echo PTY-QUIET ;;
  'ps -a --filter label=com.docker.compose.project=shop-qa '*"--no-trunc --filter label=com.docker.compose.service=api")
    echo '{"Project":"shop-qa","Service":"api","State":"running","ID":"` + fixtureContainerID + `"}' ;;
  'exec -i -t ` + fixtureContainerID + ` /app about') echo PTY-ABOUT ;;
  'compose --project-name shop-qa --env-file /dev/null --file compose.yml logs -f')
    echo PTY-FOLLOWING
    exec /bin/sleep 60 ;;
  'compose --project-name shop-qa --env-file /dev/null --file compose.yml down') echo PTY-DOWN ;;
  *) echo "unexpected Docker arguments: $*" >&2; exit 1 ;;
esac
`
			for path, data := range map[string]string{
				"deploy/qa-eu.yml": binding,
				"forj.deploy.yml":  strings.ReplaceAll(binding, "shop-qa", "wrong-project"),
				"docker":           docker,
			} {
				if err := os.WriteFile(filepath.Join(root, path), []byte(data), 0700); err != nil {
					t.Fatal(err)
				}
			}
			cmd, terminal := startConsolePTY(t, root, "DOCKER_HOST=tcp://unrelated", "DOCKER_CONTEXT=unrelated")
			await, send := terminal.awaitOutput, terminal.send
			const prompt = "[qa-eu] shop-qa · ops@host > "
			await(prompt)
			if ending == "exit\r" {
				for _, command := range []struct{ input, marker string }{
					{"ps\r", "PTY-PS"},
					{"ps -a\r", "PTY-ALL"},
					{"ps --format json\r", "PTY-JSON"},
					{"ps -q\r", "PTY-QUIET"},
					{"about\r", "PTY-ABOUT"},
					{"app about\r", "PTY-ABOUT"},
					{"forj ab\t\r", "PTY-ABOUT"},
				} {
					send(command.input)
					await(command.marker)
					await(prompt)
				}
				send("logs -f\r")
				await("PTY-FOLLOWING")
				send("\x03")
				await(prompt)
				for _, tc := range []struct{ input, marker string }{
					{"down -v", "unsupported deployment option"},
					{"restart --build", "unsupported deployment option"},
					{"deploy --dry-run", "preview a source deployment"},
					{"up --scale", "requires a value"},
					{"deploy:status", "run ps"},
					{"deploy:rollback", "Type help for commands on qa-eu"},
				} {
					send(tc.input + "\r")
					await(tc.marker)
					await(prompt)
				}
				send("status\r")
				await("For service status, run ps.")
				await("Type shop-qa to continue:")
				send("\r")
				await("Canceled.")
				await(prompt)
				send("purge --help\r")
				await(`Help runs inside "app". This command may still change data.`)
				await("Type shop-qa to continue:")
				send("\r")
				await("Canceled.")
				await(prompt)
				send("down\r")
				await("Type shop-qa to continue:")
				send("\r")
				await(prompt)
				calls, err := os.ReadFile(filepath.Join(root, "calls"))
				if err != nil || strings.Contains(string(calls), " down\n") {
					t.Fatalf("default confirmation executed down: %s (%v)", calls, err)
				}
				send("restart api\r")
				await("Continue? [y/N]")
				send("\r")
				await("Canceled.")
				await(prompt)
				send("app migrate --dry-run --force\r")
				await(`This command can change data in "app".`)
				await("Type shop-qa to continue:")
				send("\x03")
				await("Canceled.")
				await(prompt)
				send("down\r")
				await("Type shop-qa to continue:")
				path := filepath.Join(root, "deploy/qa-eu.yml")
				if err := os.WriteFile(path, []byte(strings.ReplaceAll(binding, "ops@host", "ops@other")), 0600); err != nil {
					t.Fatal(err)
				}
				send("shop-qa\r")
				await("target changed")
				await(prompt)
				if err := os.WriteFile(path, []byte(binding), 0600); err != nil {
					t.Fatal(err)
				}
				send("down\r")
				await("Type shop-qa to continue:")
				send("shop-qa\r")
				await("PTY-DOWN")
				await(prompt)
			}
			send(ending)
			if err := cmd.Wait(); err != nil {
				t.Fatalf("session exit: %v", err)
			}
			calls, err := os.ReadFile(filepath.Join(root, "calls"))
			if err != nil {
				t.Fatal(err)
			}
			lines := strings.Split(strings.TrimSpace(string(calls)), "\n")
			const info = "info --format {{.ID}}"
			if lines[0] != info {
				t.Fatalf("session entered without checking Docker identity: %s", calls)
			}
			for i, line := range lines {
				if strings.HasSuffix(line, " ps") || strings.HasPrefix(line, "ps -a ") || strings.HasSuffix(line, " logs -f") || strings.HasSuffix(line, " down") {
					if i == 0 || lines[i-1] != info {
						t.Fatalf("command ran without a fresh Docker identity check: %s", calls)
					}
				}
			}
			if ending == "exit\r" && strings.Count(string(calls), " down\n") != 1 {
				t.Fatalf("approved down must execute exactly once: %s", calls)
			}
		})
	}
}

// TestConsoleDockerContextSwitch changes the default immediately after verification.
// The approved operation and each following command must still use the displayed destination.
func TestConsoleDockerContextSwitch(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "deploy"), 0700); err != nil {
		t.Fatal(err)
	}
	const docker = `#!/bin/sh
set -eu
if [ "$*" = "context show" ]; then
  if [ -f changed ]; then echo production; else echo qa; fi
  exit 0
fi
test "$1 $2" = "--context qa" || exit 9
shift 2
case "$*" in
  'info --format {{.ID}}')
    if [ -f opened ]; then : >changed; fi
    : >opened
    echo qa-daemon ;;
  *' down') test -f changed; echo REMOVED-QA ;;
  'ps -a '*label=com.docker.compose.service=api) exit 0 ;;
  *) exit 10 ;;
esac
`
	if err := os.WriteFile(filepath.Join(root, "docker"), []byte(docker), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "deploy/qa-eu.yml"), []byte(deploymentFixture), 0600); err != nil {
		t.Fatal(err)
	}
	cmd, terminal := startConsolePTY(t, root, "DOCKER_HOST=", "DOCKER_CONTEXT=")
	const prompt = `[qa-eu] shop-prod · Docker context "qa" > `
	terminal.awaitOutput(prompt)
	terminal.send("down\r")
	terminal.awaitOutput("Type shop-prod to continue:")
	terminal.send("shop-prod\r")
	terminal.awaitOutput("REMOVED-QA")
	terminal.awaitOutput(prompt)
	terminal.send("about\r")
	terminal.awaitOutput("Start the service with up api")
	terminal.awaitOutput(prompt)
	terminal.send("exit\r")
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
}

// startConsolePTY isolates Docker configuration while exercising the actual foreground process group.
func startConsolePTY(t *testing.T, root string, env ...string) (*exec.Cmd, *terminalHarness) {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, executable, "-test.run=^TestDeploymentUsePTY$")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "FORJ_USE_PTY_HELPER=1", "PATH="+root, "CI=", "NO_COLOR=1", "TERM=xterm")
	cmd.Env = append(cmd.Env, env...)
	master, err := pty.Start(cmd)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	return cmd, monitorTerminal(t, master)
}

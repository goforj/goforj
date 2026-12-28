package deploy

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"goforj.dev/internal/compose"
	"goforj.dev/internal/descriptor"
	"goforj.dev/project"
)

// fixtureReleaseInputs gives a simulated deployment the same production settings check as a real release.
func fixtureReleaseInputs(t *testing.T) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(deploymentDir, ".env"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	inputs, err := releaseInputs()
	if err != nil {
		t.Fatal(err)
	}
	return inputs
}

// TestRecoveryRejectsEditedInputs prevents a failed build from deploying unreviewed operator changes.
func TestRecoveryRejectsEditedInputs(t *testing.T) {
	for _, change := range []string{".env", "compose.override.yaml", "missing"} {
		t.Run(change, func(t *testing.T) {
			t.Chdir(t.TempDir())
			if err := os.MkdirAll(deploymentDir, 0700); err != nil {
				t.Fatal(err)
			}
			active := deploymentRelease{
				Daemon: "prod", Project: "shop", Inputs: fixtureReleaseInputs(t),
				Manifest: deploymentHeader + "services: {}\n", Binding: deploymentHeader + "old",
			}
			next := active
			next.Binding = deploymentHeader + "new"
			if change == "missing" {
				if err := os.Remove(filepath.Join(deploymentDir, ".env")); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(filepath.Join(deploymentDir, change), []byte("KEY=unreviewed"), 0600); err != nil {
				t.Fatal(err)
			}
			failure := errors.New("build failed")
			run := func(context.Context, string) error {
				t.Fatal("attempted to restore with unreviewed settings")
				return nil
			}
			history := deploymentHistory{Active: active}
			err := history.recoverActivation(t.Context(), next, run, failure)
			if !errors.Is(err, failure) || !strings.Contains(err.Error(), ".env") || strings.Contains(err.Error(), "unreviewed") {
				t.Fatalf("expected the original error and a safe refusal, got %v", err)
			}
			if _, err := os.Stat(filepath.Join(deploymentDir, "forj.deploy.yml")); !os.IsNotExist(err) {
				t.Fatalf("recovery replaced the binding before validating the settings: %v", err)
			}
		})
	}
}

// TestDeploymentPromotionRecovery keeps rejected sibling images out of a later saved-release up.
func TestDeploymentPromotionRecovery(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	const docker = `#!/bin/sh
set -eu
case "$*" in
"exec forj-ingress ingress list")
 echo '[{"project":"shop","domain":"shop.example.com","upstream":"shop-web:3000"}]';;
"ps -aq "*)
 if [ -e "$ROOT/candidate" ]; then echo "$ID"; fi;;
"compose -p shop -f compose.yaml -f - build worker scheduler app")
 /bin/cat > "$ROOT/override";;
"compose -p shop -f compose.yaml -f - run --no-deps --detach --name shop-handoff --label dev.goforj.handoff=shop app")
 /usr/bin/cmp "$ROOT/override" -
 : > "$ROOT/candidate";;
"exec $ID /app health --url http://127.0.0.1:3000 --fail") :;;
"exec forj-ingress ingress register "*shop-handoff:3000)
 echo handoff > "$ROOT/route";;
"exec forj-ingress ingress drain --domain shop.example.com") :;;
"image tag forj.local/handoff:"*" shop-worker")
 echo next > "$ROOT/image-worker";;
"image tag forj.local/handoff:"*" shop-scheduler")
 if [ "$FAIL" = scheduler ]; then echo 'scheduler promotion rejected' >&2; exit 1; fi
 echo next > "$ROOT/image-scheduler";;
"image tag forj.local/handoff:"*" shop-app")
 echo 'HTTP promotion rejected' >&2
 exit 1;;
"ps -q "*)
 if [ -e "$ROOT/restored" ]; then echo "$ID"; fi;;
"exec forj-ingress ingress register "*shop-web:3000)
 test -e "$ROOT/restored"
 echo main > "$ROOT/route";;
"stop $ID")
 test "$(/bin/cat "$ROOT/route")" = main;;
"rm $ID") /bin/rm "$ROOT/candidate";;
"image rm --force --no-prune forj.local/handoff:"*) :;;
"compose --project-name shop --env-file /dev/null --file "*" up --detach --wait")
 for service in app worker scheduler; do
  test "$(/bin/cat "$ROOT/image-$service")" = old
 done
 /bin/cat "$ROOT/image-worker" > "$ROOT/recreated-worker";;
*) echo "Unexpected $*" >&2; exit 2;;
esac
`
	for _, tc := range []struct {
		failure string
		corrupt bool
	}{
		{"scheduler", false},
		{"promotion", false},
		{"scheduler", true},
		{"promotion", true},
	} {
		t.Run(fmt.Sprintf("%s/restore-rejected=%t", tc.failure, tc.corrupt), func(t *testing.T) {
			root := t.TempDir()
			t.Chdir(root)
			t.Setenv("ROOT", root)
			t.Setenv("PATH", root)
			t.Setenv("FAIL", tc.failure)
			t.Setenv("ID", strings.Repeat("a", 64))
			write := func(name, body string) {
				t.Helper()
				if err := os.WriteFile(name, []byte(body), 0700); err != nil {
					t.Fatal(err)
				}
			}
			read := func(name string) string {
				t.Helper()
				data, err := os.ReadFile(name)
				if err != nil {
					t.Fatal(err)
				}
				return strings.TrimSpace(string(data))
			}
			build := rollbackFixtureImage()
			dir := filepath.Join(deploymentDir, build)
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			write(filepath.Join(dir, "Dockerfile"), "FROM scratch")
			write(filepath.Join(dir, "app"), "binary")
			write("docker", docker)
			stack := handoffStack()
			stack.nativeProxy = true
			stack.addApp(descriptor.App{Name: "worker"}, project.Components{Jobs: true})
			stack.addApp(descriptor.App{Name: "scheduler"}, project.Components{Scheduler: true})
			active := deploymentRelease{
				Daemon: "daemon", Project: stack.Name, Domain: stack.Domain, Inputs: fixtureReleaseInputs(t),
				Apps: []string{"app", "worker", "scheduler"}, Binding: deploymentHeader + "old binding",
				Manifest: deploymentHeader + "services:\n",
			}
			for _, service := range active.Apps {
				active.Manifest += fmt.Sprintf("  %s: {build: ./%s}\n", service, build)
				write("image-"+service, "old")
			}
			next := active
			next.Manifest = strings.ReplaceAll(active.Manifest, build, "image-rejected")
			next.Binding = deploymentHeader + "new binding"
			if err := next.writeDescriptors(); err != nil {
				t.Fatal(err)
			}
			if tc.corrupt {
				write(filepath.Join(dir, "app"), "changed")
			}
			restores := 0
			run := func(_ context.Context, action string) error {
				if action != "deploy" {
					t.Fatalf("activated rejected images with %s", action)
				}
				restores++
				scheduler := "old"
				if tc.failure == "promotion" {
					scheduler = "next"
				}
				if read("image-worker") != "next" || read("image-scheduler") != scheduler || read("image-app") != "old" {
					t.Fatal("fixture did not partially replace canonical image tags")
				}
				for name, body := range active.descriptors() {
					if read(filepath.Join(deploymentDir, name)) != strings.TrimSpace(body) {
						t.Fatalf("recovery did not select the saved %s", name)
					}
				}
				for _, service := range active.Apps {
					write("image-"+service, "old")
				}
				write("restored", "")
				return nil
			}
			history := deploymentHistory{Active: active}
			err := history.deploy(t.Context(), nil, &stack, next, false, run)
			cause := "scheduler promotion rejected"
			if tc.failure == "promotion" {
				cause = "HTTP promotion rejected"
			}
			if err == nil || !strings.Contains(err.Error(), cause) {
				t.Fatalf("lost promotion failure: %v", err)
			}
			if tc.corrupt {
				if restores != 0 || !strings.Contains(err.Error(), "restore last healthy release") || !strings.Contains(err.Error(), "has changed") || read("route") != "handoff" {
					t.Fatalf("unsafe recovery from altered saved artifacts: restores=%d, err=%v", restores, err)
				}
				if _, err := os.Stat("candidate"); err != nil {
					t.Fatalf("removed serving candidate after recovery failed: %v", err)
				}
				return
			}
			if restores != 1 || !strings.Contains(err.Error(), "Restored the last healthy release") || read("route") != "main" {
				t.Fatalf("did not finish recovery before switching HTTPS: restores=%d, err=%v", restores, err)
			}
			if _, err := os.Stat("candidate"); !os.IsNotExist(err) {
				t.Fatalf("did not retire the candidate after recovery: %v", err)
			}
			deployment := composeDeployment{Binding: compose.Binding{Project: stack.Name, Files: []string{filepath.Join(deploymentDir, "compose.yaml")}}}
			cmd, err := deployment.command(t.Context(), []string{"up"})
			if err != nil {
				t.Fatal(err)
			}
			if output, err := cmd.Output(); err != nil {
				t.Fatalf("saved-release up reused a rejected image: %v\n%s", err, output)
			}
			if read("recreated-worker") != "old" {
				t.Fatal("saved-release up recreated the worker from rejected code")
			}
		})
	}
}

// TestCanceledPromotionRecovery protects a later up when Compose was interrupted after retagging images.
func TestCanceledPromotionRecovery(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.MkdirAll(deploymentDir, 0700); err != nil {
		t.Fatal(err)
	}
	previous := deploymentRelease{
		Daemon: "prod", Project: "shop", Apps: []string{"app", "worker"}, Inputs: fixtureReleaseInputs(t),
		Manifest: deploymentHeader + "services: {}\n", Binding: deploymentHeader + "old",
	}
	next := previous
	next.Binding = deploymentHeader + "next"
	history := deploymentHistory{Active: previous}
	ctx, cancel := context.WithCancel(compose.WithDockerContext(t.Context(), "shop-context"))
	cancel()
	restored := false
	run := func(ctx context.Context, action string) error {
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) > 3*time.Minute || ctx.Err() != nil || compose.DockerContext(ctx) != "shop-context" || action != "deploy" {
			t.Fatal("recovery must have a live, bounded context on the original Docker host")
		}
		restored = true
		return nil
	}
	if err := history.recoverActivation(ctx, next, run, ctx.Err()); !restored || !errors.Is(err, context.Canceled) {
		t.Fatalf("failed to restore after cancellation: %v", err)
	}
	restored = false
	next.Daemon = "other"
	if err := history.recoverActivation(ctx, next, run, ctx.Err()); restored || !errors.Is(err, context.Canceled) {
		t.Fatalf("attempted recovery on another host: %v", err)
	}
}

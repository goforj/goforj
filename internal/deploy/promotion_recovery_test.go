package deploy

import (
	"context"
	"encoding/json"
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
	inputs, err := (*releaseWork)(nil).inputs()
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
			run := func(context.Context, deploymentRelease, string) error {
				t.Fatal("attempted to restore with unreviewed settings")
				return nil
			}
			history := deploymentHistory{Active: active}
			err := history.recoverActivation(t.Context(), nil, nil, next, run, failure)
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
"ps -aq --no-trunc --filter label=com.docker.compose.project=shop --filter label=com.docker.compose.oneoff=False") echo 'app worker scheduler';;
"inspect --type container --format "*) echo "$SNAPSHOT";;
"image tag sha256:"*" forj.local/recovery:"*)
 /bin/cp "$ROOT/immutable-${3#sha256:}" "$ROOT/${4#*:}"
 echo "$4" >> "$ROOT/retained";;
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
"image tag forj.local/"*" shop-worker")
 if [ -e "$ROOT/${3#*:}" ]; then
  if [ "${REJECT_RESTORE:-}" = yes ]; then echo 'previous image retag rejected' >&2; exit 1; fi
  test "$(/bin/cat "$ROOT/image-worker")" = next
  if [ "$FAIL" = scheduler ]; then test "$(/bin/cat "$ROOT/image-scheduler")" = old; else test "$(/bin/cat "$ROOT/image-scheduler")" = next; fi
  if [ "$FAIL" = activation ]; then test "$(/bin/cat "$ROOT/image-app")" = next; else test "$(/bin/cat "$ROOT/image-app")" = old; fi
  : > "$ROOT/partial"
  /bin/cp "$ROOT/${3#*:}" "$ROOT/image-worker"
 else echo next > "$ROOT/image-worker"; fi;;
"image tag forj.local/"*" shop-scheduler")
 if [ -e "$ROOT/${3#*:}" ]; then /bin/cp "$ROOT/${3#*:}" "$ROOT/image-scheduler"; exit; fi
 if [ "$FAIL" = scheduler ]; then echo 'scheduler promotion rejected' >&2; exit 1; fi
 echo next > "$ROOT/image-scheduler";;
"image tag forj.local/"*" shop-app")
 if [ -e "$ROOT/${3#*:}" ]; then /bin/cp "$ROOT/${3#*:}" "$ROOT/image-app"; exit; fi
 if [ "$FAIL" = activation ]; then echo next > "$ROOT/image-app"; exit; fi
 if [ "${EDIT_INPUTS:-}" = yes ]; then echo 'changed' > "$ROOT/deploy/production/.env"; fi
 echo 'HTTP promotion rejected' >&2
 exit 1;;
"ps -q "*)
 : > "$ROOT/healthy-queried"
 echo "$ID";;
"exec forj-ingress ingress register "*shop-web:3000)
 test -e "$ROOT/restored"
 echo main > "$ROOT/route";;
"container inspect "*" $ID") echo 65;;
"stop $ID")
 test "$(/bin/cat "$ROOT/route")" = main;;
"rm $ID") /bin/rm "$ROOT/candidate";;
"image rm --force --no-prune forj.local/"*)
 shift 4; for tag in "$@"; do /bin/rm -f "$ROOT/${tag#*:}"; done;;
"compose --project-name shop --env-file /dev/null --file "*" up --detach --wait")
 for service in app worker scheduler; do
  test "$(/bin/cat "$ROOT/image-$service")" = old
 done
 /bin/cat "$ROOT/image-worker" > "$ROOT/recreated-worker";;
*) echo "Unexpected $*" >&2; exit 2;;
esac
`
	for _, tc := range []struct {
		failure       string
		corrupt       bool
		rejectRestore bool
		rejectBuild   bool
		canonical     string
	}{
		{"scheduler", false, false, false, "old"},
		{"promotion", false, false, false, "old"},
		{"scheduler", true, false, false, "old"},
		{"promotion", true, false, false, "old"},
		{"promotion", false, true, false, "old"},
		{"promotion", false, true, true, "old"},
		{"activation", false, false, false, "old"},
		{"promotion", false, false, false, "stale"},
		{"promotion", false, false, false, "missing"},
		{"promotion", false, false, false, "unverified"},
		{"promotion", false, false, false, "edited-inputs"},
	} {
		t.Run(fmt.Sprintf("%s/corrupt=%t/retag-rejected=%t/build-rejected=%t/tags=%s", tc.failure, tc.corrupt, tc.rejectRestore, tc.rejectBuild, tc.canonical), func(t *testing.T) {
			root := t.TempDir()
			t.Chdir(root)
			t.Setenv("ROOT", root)
			t.Setenv("PATH", root)
			t.Setenv("FAIL", tc.failure)
			if tc.canonical == "edited-inputs" {
				t.Setenv("EDIT_INPUTS", "yes")
			}
			if tc.rejectRestore {
				t.Setenv("REJECT_RESTORE", "yes")
			}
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
			stack.addApp(descriptor.App{Name: "worker"}, project.Components{Jobs: true}, nil)
			stack.addApp(descriptor.App{Name: "scheduler"}, project.Components{Scheduler: true}, nil)
			active := deploymentRelease{
				Daemon: "daemon", Project: stack.Name, Domain: stack.Domain, Inputs: fixtureReleaseInputs(t),
				Apps: []string{"app", "worker", "scheduler"}, Binding: deploymentHeader + "old binding",
				Manifest: deploymentHeader + "services:\n",
			}
			builds := make(map[string]string)
			var snapshot strings.Builder
			for i, service := range active.Apps {
				active.Manifest += fmt.Sprintf("  %s: {build: ./%s}\n", service, build)
				write("image-"+service, "old")
				builds[service] = strings.Repeat("b", 64)
				image := strings.Repeat(string(rune('a'+i)), 64)
				write("immutable-"+image, "old")
				state := "exited"
				if service == "app" {
					state = "running"
				}
				_ = json.NewEncoder(&snapshot).Encode(map[string]string{"ID": service, "Service": service, "Project": "shop", "Build": builds[service], "Image": "sha256:" + image, "State": state, "Oneoff": "False"})
			}
			active.ID = buildSetID(builds)
			if tc.canonical == "unverified" {
				data := strings.Replace(snapshot.String(), strings.Repeat("b", 64), strings.Repeat("e", 64), 1)
				snapshot.Reset()
				snapshot.WriteString(data)
			}
			t.Setenv("SNAPSHOT", snapshot.String())
			if tc.canonical == "missing" {
				if err := os.Remove("image-worker"); err != nil {
					t.Fatal(err)
				}
			} else {
				write("image-worker", tc.canonical)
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
			run := func(_ context.Context, _ deploymentRelease, action string) error {
				if action == "deploy" {
					if !tc.rejectRestore && tc.canonical != "unverified" {
						t.Fatal("rebuilt instead of restoring verified immutable images")
					}
					if tc.rejectBuild {
						return errors.New("saved rebuild rejected")
					}
					for _, service := range active.Apps {
						write("image-"+service, "old")
					}
				} else if action != "up" {
					t.Fatalf("unexpected activation action %s", action)
				}
				if tc.failure == "activation" && read("image-app") == "next" {
					return errors.New("replacement failed")
				}
				restores++
				if _, err := os.Stat("partial"); err != nil && !tc.rejectRestore && tc.canonical != "unverified" {
					t.Fatal("fixture did not verify partial image promotion before recovery")
				}
				for name, body := range active.descriptors() {
					if read(filepath.Join(deploymentDir, name)) != strings.TrimSpace(body) {
						t.Fatalf("recovery did not select the saved %s", name)
					}
				}
				for _, service := range active.Apps {
					if read("image-"+service) != "old" {
						t.Fatalf("recovery did not restore the exact previous %s image", service)
					}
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
			if tc.failure == "activation" {
				cause = "replacement failed"
			}
			if err == nil || !strings.Contains(err.Error(), cause) {
				t.Fatalf("lost promotion failure: %v", err)
			}
			if tc.corrupt || tc.rejectBuild || tc.canonical == "edited-inputs" {
				want := "has changed"
				if tc.rejectBuild {
					want = "saved rebuild rejected"
				}
				if tc.canonical == "edited-inputs" {
					want = "settings have changed"
				}
				if restores != 0 || !strings.Contains(err.Error(), "restore last healthy release") || !strings.Contains(err.Error(), want) || read("route") != "handoff" {
					t.Fatalf("unsafe recovery from altered saved artifacts: restores=%d, err=%v", restores, err)
				}
				if _, err := os.Stat("candidate"); err != nil {
					t.Fatalf("removed serving candidate after recovery failed: %v", err)
				}
				if _, err := os.Stat("healthy-queried"); !os.IsNotExist(err) {
					t.Fatal("a healthy original HTTP service masked incomplete sibling recovery")
				}
				for _, ref := range strings.Fields(read("retained")) {
					if _, statErr := os.Stat(strings.TrimPrefix(ref, "forj.local/recovery:")); statErr != nil || !strings.Contains(err.Error(), ref) {
						t.Fatalf("lost retained original image reference %s", ref)
					}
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
			if tc.canonical == "unverified" {
				if _, err := os.Stat("retained"); !os.IsNotExist(err) {
					t.Fatal("retained an image from an unverified live release")
				}
			}
		})
	}
}

// TestRetainHandoffImages accepts only consistent immutable images from every container of the saved release.
func TestRetainHandoffImages(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	const docker = `#!/bin/sh
set -eu
test "$1 $2" = '--host ssh://fixture' || exit 2
shift 2
case "$1 $2" in
"ps -aq") test "$MODE" != ps-error || exit 1; test "$MODE" != missing || exit; echo 'worker app';;
"inspect --type")
 echo inspect >> queries
 test "$MODE" != inspect-error || exit 1
 echo "$SNAPSHOT";;
"image tag")
 case "$3" in sha256:*) ;; *) echo 'mutable source rejected' >&2; exit 3;; esac
 test "$3" != "$FAIL" || { echo 'cannot retain image' >&2; exit 1; }
 printf '%s' "$3" > "${4#*:}";;
"image rm")
 shift 4
 for tag in "$@"; do /bin/rm "${tag#*:}"; done;;
*) exit 3;;
esac`
	for _, mode := range []string{"valid", "replicas", "mixed-images", "mixed-builds", "incomplete", "missing", "ps-error", "inspect-error", "malformed", "bad-image", "bad-digest", "moved-tag", "foreign", "oneoff", "legacy", "unknown-service", "tag-worker", "tag-app"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			t.Chdir(dir)
			t.Setenv("PATH", dir)
			t.Setenv("MODE", mode)
			t.Setenv("FAIL", "")
			builds := map[string]string{"worker": strings.Repeat("a", 64), "app": strings.Repeat("b", 64)}
			release := deploymentRelease{Project: "shop", Apps: []string{"app", "worker"}, ID: buildSetID(builds)}
			rows := []map[string]string{
				{"ID": "worker", "Service": "worker", "Project": "shop", "Build": builds["worker"], "Image": "sha256:" + strings.Repeat("c", 64), "State": "exited", "Oneoff": "False"},
				{"ID": "app", "Service": "app", "Project": "shop", "Build": builds["app"], "Image": "sha256:" + strings.Repeat("d", 64), "State": "running", "Oneoff": "False"},
			}
			switch mode {
			case "moved-tag":
				release.artifactLabels = map[string]string{builds["app"]: strings.Repeat("e", 64)}
				rows[1]["Artifact"] = strings.Repeat("f", 64)
			case "legacy":
				release.ID = ""
			case "replicas":
				rows = append(rows, rows[0])
			case "mixed-images", "mixed-builds":
				replica := make(map[string]string)
				for k, v := range rows[0] {
					replica[k] = v
				}
				key := "Image"
				value := "sha256:" + strings.Repeat("e", 64)
				if mode == "mixed-builds" {
					key = "Build"
					value = strings.Repeat("e", 64)
				}
				replica[key] = value
				rows = append(rows, replica)
			case "incomplete":
				rows = rows[:1]
			case "bad-image":
				rows[0]["Image"] = "shop-worker"
			case "bad-digest":
				rows[0]["Image"] = "sha256:abc"
			case "foreign":
				rows[0]["Project"] = "other"
			case "oneoff":
				rows[0]["Oneoff"] = "True"
			case "tag-worker", "tag-app":
				t.Setenv("FAIL", rows[map[string]int{"tag-worker": 0, "tag-app": 1}[mode]]["Image"])
			}
			var snapshot strings.Builder
			for _, row := range rows {
				if err := json.NewEncoder(&snapshot).Encode(row); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "malformed" {
				snapshot.Reset()
				snapshot.WriteString("not-json")
			}
			t.Setenv("SNAPSHOT", snapshot.String())
			if err := os.WriteFile("docker", []byte(docker), 0700); err != nil {
				t.Fatal(err)
			}
			args := []string{"--host", "ssh://fixture"}
			images := []serviceImage{{service: "worker"}, {service: "app"}}
			if mode == "unknown-service" {
				images = append(images, serviceImage{service: "other"})
			}
			saved, err := release.retainHandoffImages(t.Context(), args, images)
			valid := mode == "valid" || mode == "replicas"
			if valid {
				if err != nil || len(saved) != 2 {
					t.Fatalf("did not retain verified images: %v, %v", saved, err)
				}
				for i, image := range saved {
					raw, err := os.ReadFile(strings.TrimPrefix(image.tag, "forj.local/recovery:"))
					if err != nil || string(raw) != rows[i]["Image"] {
						t.Fatalf("retained wrong image: %s, %v", raw, err)
					}
				}
				removeHandoffImages(t.Context(), args, saved)
			} else if err == nil || len(saved) != 0 {
				t.Fatalf("accepted unverified images: %v, %v", saved, err)
			}
			entries, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			for _, entry := range entries {
				if entry.Name() != "docker" && entry.Name() != "queries" {
					t.Fatalf("retained reference leaked: %s", entry.Name())
				}
			}
			queries, _ := os.ReadFile("queries")
			if mode != "missing" && mode != "ps-error" && mode != "legacy" && string(queries) != "inspect\n" {
				t.Fatalf("expected one batched image inspection, got %s", queries)
			}
		})
	}
}

// TestHandoffRecoveryFallback preserves the recovery deadline and rechecks saved inputs before rebuilding.
func TestHandoffRecoveryFallback(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	for _, mode := range []string{"retag-failed", "up-failed", "double-failure", "edited-inputs", "edited-build"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			t.Chdir(dir)
			t.Setenv("PATH", dir)
			if err := os.MkdirAll(deploymentDir, 0700); err != nil {
				t.Fatal(err)
			}
			status := "0"
			if mode == "retag-failed" {
				status = "1"
			}
			if err := os.WriteFile("docker", []byte("#!/bin/sh\nexit "+status+"\n"), 0700); err != nil {
				t.Fatal(err)
			}
			build := rollbackFixtureImage()
			buildDir := filepath.Join(deploymentDir, build)
			if err := os.MkdirAll(buildDir, 0700); err != nil {
				t.Fatal(err)
			}
			for name, body := range map[string]string{"Dockerfile": "FROM scratch", "app": "binary"} {
				if err := os.WriteFile(filepath.Join(buildDir, name), []byte(body), 0600); err != nil {
					t.Fatal(err)
				}
			}
			release := deploymentRelease{Project: "shop", Apps: []string{"app"}, Inputs: fixtureReleaseInputs(t), Manifest: deploymentHeader + "services:\n  app: {build: ./" + build + "}\n", Binding: deploymentHeader}
			images := []serviceImage{{service: "app", tag: "forj.local/recovery:original"}}
			var deadline time.Time
			builds := 0
			upFailure := errors.New("original image start failed")
			buildFailure := errors.New("saved source build failed")
			run := func(ctx context.Context, _ deploymentRelease, action string) error {
				got, ok := ctx.Deadline()
				if deadline.IsZero() {
					deadline = got
				}
				if !ok || !got.Equal(deadline) || time.Until(got) > 3*time.Minute {
					t.Fatal("fallback extended or dropped the original recovery deadline")
				}
				if action == "up" {
					if mode == "edited-inputs" {
						if err := os.WriteFile(filepath.Join(deploymentDir, ".env"), []byte("changed"), 0600); err != nil {
							t.Fatal(err)
						}
					}
					if mode == "edited-build" {
						if err := os.WriteFile(filepath.Join(buildDir, "app"), []byte("changed"), 0600); err != nil {
							t.Fatal(err)
						}
					}
					return upFailure
				}
				if action != "deploy" {
					t.Fatalf("unexpected fallback action %s", action)
				}
				builds++
				if mode == "double-failure" {
					return buildFailure
				}
				return nil
			}
			err := release.restore(t.Context(), nil, images, run)
			switch mode {
			case "edited-inputs":
				if builds != 0 || !errors.Is(err, upFailure) || !strings.Contains(err.Error(), "settings have changed") {
					t.Fatalf("rebuilt unreviewed settings: builds=%d, err=%v", builds, err)
				}
			case "edited-build":
				if builds != 0 || !errors.Is(err, upFailure) || !strings.Contains(err.Error(), "has changed") {
					t.Fatalf("rebuilt altered saved inputs: builds=%d, err=%v", builds, err)
				}
			case "double-failure":
				if builds != 1 || !errors.Is(err, upFailure) || !errors.Is(err, buildFailure) {
					t.Fatalf("lost recovery failures: builds=%d, err=%v", builds, err)
				}
			default:
				if builds != 1 || err != nil {
					t.Fatalf("saved-source fallback did not recover: builds=%d, err=%v", builds, err)
				}
			}
		})
	}
}

// TestCanceledHostRecovery requires cancellation to leave enough time to download
// the last healthy build, even on a machine without local release files.
func TestCanceledHostRecovery(t *testing.T) {
	h := fakeHost(t, "")
	if err := h.workingFiles(); err != nil {
		t.Fatal(err)
	}
	defer h.work.close()
	history := h.record.History
	next := history.Active
	next.ID = strings.Repeat("d", 64)
	next.Binding += "# candidate\n"
	ctx, cancel := context.WithCancel(compose.WithDockerContext(t.Context(), "fixture"))
	cancel()
	restored := false
	err := history.recoverActivation(ctx, nil, nil, next, func(ctx context.Context, _ deploymentRelease, action string) error {
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) > 3*time.Minute || ctx.Err() != nil || compose.DockerContext(ctx) != "fixture" || action != "deploy" {
			t.Fatal("expected bounded recovery on the original host")
		}
		if err := history.Active.checkBuildFiles(); err != nil {
			t.Fatalf("missing host build during recovery: %v", err)
		}
		restored = true
		return nil
	}, ctx.Err())
	if !restored || !errors.Is(err, context.Canceled) || errors.Is(err, errRecoveryIncomplete) {
		t.Fatalf("restored=%v, err=%v", restored, err)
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
	run := func(ctx context.Context, _ deploymentRelease, action string) error {
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) > 3*time.Minute || ctx.Err() != nil || compose.DockerContext(ctx) != "shop-context" || action != "deploy" {
			t.Fatal("recovery must have a live, bounded context on the original Docker host")
		}
		restored = true
		return nil
	}
	if err := history.recoverActivation(ctx, nil, nil, next, run, ctx.Err()); !restored || !errors.Is(err, context.Canceled) {
		t.Fatalf("failed to restore after cancellation: %v", err)
	}
	restored = false
	next.Daemon = "other"
	if err := history.recoverActivation(ctx, nil, nil, next, run, ctx.Err()); restored || !errors.Is(err, context.Canceled) {
		t.Fatalf("attempted recovery on another host: %v", err)
	}
}

// TestHostRetainedRecovery avoids blob downloads until verified original images need a source rebuild.
func TestHostRetainedRecovery(t *testing.T) {
	for _, mode := range []string{"retained", "edited-settings", "unavailable-build", "invalid-reference"} {
		t.Run(mode, func(t *testing.T) {
			h := fakeHost(t, "")
			if err := h.workingFiles(); err != nil {
				t.Fatal(err)
			}
			defer h.work.close()
			release := h.record.History.Active
			if mode == "invalid-reference" {
				release.Manifest = strings.Replace(release.Manifest, "build: ./image-", "build: ../image-", 1)
			}
			const docker = `#!/bin/sh
printf '%s\n' "$*" >> recovery.log
if [ "$1" = --context ]; then shift 2; fi
case "$1 $2" in
"image tag") exit 0;;
*) echo 'blob store unavailable' >&2; exit 53;;
esac
`
			if err := os.WriteFile("docker", []byte(docker), 0700); err != nil {
				t.Fatal(err)
			}
			images := []serviceImage{{service: "app", tag: "forj.local/recovery:original"}}
			ctx, cancel := context.WithCancel(compose.WithDockerContext(t.Context(), "fixture"))
			cancel()
			upFailure := errors.New("retained image could not start")
			starts := 0
			err := release.restore(ctx, nil, images, func(ctx context.Context, _ deploymentRelease, action string) error {
				starts++
				deadline, ok := ctx.Deadline()
				if !ok || time.Until(deadline) > 3*time.Minute || ctx.Err() != nil || compose.DockerContext(ctx) != "fixture" || action != "up" {
					t.Fatalf("retained recovery lost its host, deadline, or no-build activation: %s", action)
				}
				for name, body := range release.descriptors() {
					data, err := os.ReadFile(filepath.Join(h.work.dir, name))
					if err != nil || string(data) != body {
						t.Fatalf("retained recovery did not restore %s: %v", name, err)
					}
				}
				if mode == "edited-settings" {
					if err := os.WriteFile(filepath.Join(h.work.dir, ".env"), []byte("unreviewed"), 0600); err != nil {
						t.Fatal(err)
					}
				}
				if mode != "retained" {
					return upFailure
				}
				return nil
			})
			log, _ := os.ReadFile("recovery.log")
			switch mode {
			case "retained":
				if err != nil || starts != 1 || strings.Contains(string(log), "volume") {
					t.Fatalf("retained recovery depended on unavailable blobs: starts=%d, err=%v, log=%s", starts, err, log)
				}
			case "edited-settings":
				if !errors.Is(err, upFailure) || !strings.Contains(err.Error(), "settings have changed") || strings.Contains(string(log), "volume") {
					t.Fatalf("fallback fetched builds before checking operator settings: %v, log=%s", err, log)
				}
			case "unavailable-build":
				if !errors.Is(err, upFailure) || !strings.Contains(err.Error(), "deployment host") || !strings.Contains(string(log), "volume") {
					t.Fatalf("fallback lost original failure or skipped build download: %v, log=%s", err, log)
				}
			case "invalid-reference":
				if err == nil || !strings.Contains(err.Error(), "invalid saved build reference") || starts != 0 || len(log) != 0 {
					t.Fatalf("retained recovery accepted unsafe saved descriptors: starts=%d, err=%v, log=%s", starts, err, log)
				}
			}
		})
	}
}

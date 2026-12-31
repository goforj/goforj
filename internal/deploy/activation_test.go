package deploy

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"goforj.dev/internal/compose"
)

// TestManagedActivation checks that controller promotion uses the host's
// exact inputs and transport, independent of the checkout or selected context.
func TestManagedActivation(t *testing.T) {
	for _, host := range []string{"", "ops@fixture"} {
		t.Run("host="+host, func(t *testing.T) {
			h := fakeHost(t, `"compose --project-name")
  test -z "${UNRELATED_APP_KEY-}"
  test -z "${COMPOSE_PROFILES-}"
  /bin/cat >activated
  if test -e disconnect; then exit 255; fi
  ;;`)
			t.Setenv("COMPOSE_PROFILES", "test")
			t.Setenv("UNRELATED_APP_KEY", "local")
			ctx := compose.WithDockerContext(t.Context(), "fixture")
			if err := h.workingFiles(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = h.work.close() })
			r := h.record.History.Active
			run := runOnHost(host, false)
			// Unrelated names in the checkout cannot redirect host activation.
			if err := os.WriteFile("forj.deploy.yml", []byte("invalid"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := run(ctx, r, "up"); err != nil {
				t.Fatal(err)
			}
			body, err := os.ReadFile("activated")
			if err != nil || string(body) != r.Manifest {
				t.Fatalf("wrong release manifest: %v, %q", err, body)
			}
			selector := "--context fixture"
			if host != "" {
				selector = "--host ssh://" + host
			}
			want := selector + " compose --project-name shop-production --env-file " + filepath.Join(h.work.dir, ".env") + " --project-directory " + h.work.dir + " --file - up --detach --wait --no-build"
			calls, err := os.ReadFile("docker.log")
			if err != nil || !strings.Contains(string(calls), want) || strings.Contains(string(calls), "volume create") {
				t.Fatalf("managed activation changed destination or acquired another lock: %v, %s", err, calls)
			}
			if err := os.WriteFile("disconnect", nil, 0600); err != nil {
				t.Fatal(err)
			}
			err = run(ctx, r, "up")
			if !errors.Is(err, errDockerExitUnconfirmed) {
				t.Fatalf("unconfirmed Compose exit lost: %v", err)
			}
			history := deploymentHistory{Active: r}
			got := history.recoverActivation(ctx, nil, nil, r, func(context.Context, deploymentRelease, string) error {
				t.Fatal("recovery raced an unconfirmed operation")
				return nil
			}, err)
			if got != err {
				t.Fatalf("unconfirmed result changed: %v", got)
			}
			r.Binding = "malformed: ["
			if err := run(ctx, r, "deploy"); err == nil || errors.Is(err, errDockerExitUnconfirmed) {
				t.Fatalf("unexpected invalid binding error: %v", err)
			}
		})
	}
}

// TestRepeatActivation models builders that assign a new manifest ID on
// every build. Verified images must survive a fresh deploy, while a database
// still receives a new migration container and an independent exit check.
func TestRepeatActivation(t *testing.T) {
	for _, tc := range []struct {
		name, override           string
		migrate, legacy, rebuild bool
	}{
		{name: "verified"},
		{name: "migration", migrate: true},
		{name: "port binding", override: "app: {ports: !override ['127.0.0.1:3000:3000']}"},
		{name: "renamed image", override: "app: {image: team/shop}", rebuild: true},
		{name: "sidecar build", override: "worker: {build: ./custom}", rebuild: true},
		{name: "operator platform", override: "app: {platform: linux/arm64}", rebuild: true},
		{name: "operator pull policy", override: "app: {pull_policy: build}", rebuild: true},
		{name: "legacy recipe", legacy: true, rebuild: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := fakeHost(t, `"image inspect") echo "$IMAGE $LABEL" ;;
"compose --project-name")
case "$*" in
 *" config --services") printf 'app\nmigrate_app\n';;
 *" up --detach --no-build --force-recreate migrate_app") echo migration >> steps;;
 *" ps --all --quiet migrate_app") echo migration-id;;
 *" up --detach --wait --no-build"*) echo reuse >> steps;;
 *" up --detach --wait --build") echo build >> steps;;
 *) exit 99;;
esac;;
"wait migration-id") echo confirmed >> steps; echo 0;;`)
			if err := h.workingFiles(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = h.work.close() })
			r := h.record.History.Active
			digest := fmt.Sprintf("%x", sha256.Sum256([]byte("app")))
			recipe := imageRecipe("FROM scratch\n", digest)
			if tc.legacy {
				recipe = "FROM scratch\n"
			}
			saved := artifact{Binary: digest, Dockerfile: recipe}
			name := fmt.Sprintf("image-%x", sha256.Sum256([]byte(recipe+"app")))
			r.work.artifacts[name] = saved
			tag := releaseImageName(r.Project, "app", "./"+name)
			t.Setenv("IMAGE", tag)
			t.Setenv("LABEL", saved.imageLabel())
			r.Manifest = deploymentHeader + "services:\n  app: {build: ./" + name + ", image: " + tag + "}\n"
			if tc.override != "" {
				r.Binding = strings.Replace(r.Binding, "[compose.yaml]", "[compose.yaml, compose.override.yaml]", 1)
				raw := []byte("services: {" + tc.override + "}")
				files := overrideFiles{"custom/Dockerfile": {Data: []byte("FROM scratch\n")}}
				overrides, err := files.references(nil, raw, false)
				if err != nil {
					t.Fatal(err)
				}
				r.overrides = overrides
				if err := r.work.settings(nil, raw); err != nil {
					t.Fatal(err)
				}
			}
			want := "reuse\n"
			if tc.migrate {
				r.Migrates = true
				r.Binding += "migrations: [migrate_app]\n"
				r.Manifest += "  migrate_app: {image: " + tag + "}\n"
				want = "migration\nconfirmed\nreuse\n"
			} else if tc.rebuild {
				want = "build\n"
			}
			ctx := compose.WithDockerContext(t.Context(), "fixture")
			for range 2 {
				if err := runOnHost("", false)(ctx, r, "deploy"); err != nil {
					t.Fatal(err)
				}
			}
			steps, err := os.ReadFile("steps")
			if err != nil || string(steps) != want+want {
				t.Fatalf("repeat activation steps %q: %v", steps, err)
			}
		})
	}
}

// TestActivationDiagnostics bounds quiet progress, preserves failed commands
// and verifies that verbose mode streams the complete build transcript.
func TestActivationDiagnostics(t *testing.T) {
	var diagnostics composeDiagnostics
	for _, chunk := range []string{strings.Repeat("a", 40000), strings.Repeat("b", 6000), "failure"} {
		if n, err := diagnostics.Write([]byte(chunk)); err != nil || n != len(chunk) {
			t.Fatalf("diagnostic write = %d, %v", n, err)
		}
	}
	if got := diagnostics.tail.String(); len(got) != 32<<10 || !strings.HasSuffix(got, strings.Repeat("b", 6000)+"failure") {
		t.Fatal("bounded diagnostics lost the latest output")
	}
	if runtime.GOOS == "windows" {
		t.Skip("POSIX output fixture")
	}
	f, err := os.CreateTemp(t.TempDir(), "progress")
	if err != nil {
		t.Fatal(err)
	}
	previous := os.Stderr
	os.Stderr = f
	t.Cleanup(func() { os.Stderr = previous; _ = f.Close() })
	run := func(script string, verbose bool) error {
		cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", script)
		cmd.Stderr = os.Stderr
		return activateDeployment(t.Context(), cmd, verbose)
	}
	if err := run("echo hidden; echo progress >&2", false); err != nil {
		t.Fatal(err)
	}
	err = run("echo failed >&2; exit 12", false)
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 12 || !strings.Contains(err.Error(), "failed: exit status 12\nfailed") {
		t.Fatalf("missing failure diagnostics: %v", err)
	}
	if err := run("echo verbose; echo details >&2", true); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(f.Name()); err != nil || string(got) != "verbose\ndetails\n" {
		t.Fatalf("unexpected progress transcript %q: %v", got, err)
	}
}

// TestDockerSSHDisconnect covers Docker CLI's exit 1 when its nested SSH
// process loses the response to a write. Each execution path sees stderr differently.
func TestDockerSSHDisconnect(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	const transport = "error during connect: Post \"http://docker.example.com/v1.51/containers/fixture/stop\": command [ssh -T -- example.invalid docker system dial-stdio] has exited with exit status 255"
	for _, diagnostic := range []string{
		transport,
		"error during connect: Post \"http://docker.example.com/v1.51/containers/fixture/stop\": EOF",
		"Post \"http://docker.example.com/v1.51/containers/fixture/stop\": read: connection reset by peer",
	} {
		if !lostDockerTransport([]byte(diagnostic)) {
			t.Fatalf("missed Docker disconnect: %s", diagnostic)
		}
	}
	for _, diagnostic := range []string{"failed to solve: unexpected EOF", "migration failed: connection reset by peer", "error during connect: permission denied"} {
		if lostDockerTransport([]byte(diagnostic)) {
			t.Fatalf("known failure looked unconfirmed: %s", diagnostic)
		}
	}
	t.Setenv("DOCKER_DIAGNOSTIC", transport)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte("#!/bin/sh\necho \"$DOCKER_DIAGNOSTIC\" >&2\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	ctx := t.Context()
	for _, verbose := range []bool{false, true} {
		err := activateDeployment(ctx, exec.CommandContext(ctx, "docker", "compose", "up"), verbose)
		if !errors.Is(err, errDockerExitUnconfirmed) {
			t.Fatalf("activation verbose=%v: %v", verbose, err)
		}
	}
	var stderr strings.Builder
	cmd := exec.CommandContext(ctx, "docker", "compose", "stop")
	cmd.Stderr = &stderr
	if err := runComposeChange(ctx, cmd, os.Stdout); !errors.Is(err, errDockerExitUnconfirmed) || !strings.Contains(stderr.String(), transport) {
		t.Fatalf("service write: %v, %s", err, stderr.String())
	}
	if _, err := proxyDockerChange(ctx, nil, "exec", proxyContainer, "ingress", "remove"); !errors.Is(err, errDockerExitUnconfirmed) {
		t.Fatalf("route change: %v", err)
	}
	if _, err := proxyDocker(ctx, nil, "exec", proxyContainer, "ingress", "list"); err == nil || errors.Is(err, errDockerExitUnconfirmed) {
		t.Fatalf("inspection attributed a write: %v", err)
	}
}

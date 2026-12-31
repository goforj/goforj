package deploy

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"goforj.dev/internal/compose"
)

// TestDeploymentBundlePorts keeps a transferred private bundle from silently retaining old listeners.
func TestDeploymentBundlePorts(t *testing.T) {
	t.Setenv("DOCKER_CONTEXT", "fixture")
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("PATH", dir)
	write := func(file, contents string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, file), []byte(contents), 0700); err != nil {
			t.Fatal(err)
		}
	}
	write("docker", `#!/bin/sh
echo "$*" >>calls
case "$1 $2" in
"volume create") [ "$MODE" != busy ] || exit 2; echo "${4#*=}" >owner ;;
"volume inspect") read -r owner <owner; echo "$owner" ;;
"volume rm") /bin/rm owner ;;
"volume ls") test -f owner ;;
"ps -a") echo "$ROUTE" ;;
"exec forj-ingress") echo '[{"project":"shop","domain":"shop.test","upstream":"shop-web:3000"}]' ;;
"ps -aq") [ "$MODE" != unavailable ] || exit 3; if [ "$MODE" != fresh ]; then echo proxy; fi ;;
"compose --project-name")
  case "$*" in
    *"config --services")
      [ "$MODE" != inspect ] || exit 3
      echo app
      if [ "$MODE" = override ]; then echo forj-ports; fi ;;
    *"up --detach --wait"* ) [ "$MODE" != failed ] || exit 4 ;;
    *) exit 5 ;;
  esac ;;
"stop proxy") [ "$MODE" != stop ] || exit 6 ;;
"rm proxy"|"network rm") ;;
"network ls") echo network ;;
*) exit 7 ;;
esac
`)
	const binding = compose.GeneratedHeader + "project: shop\nfiles: [compose.yaml, compose.override.yaml]\napps:\n  app: {service: app, binary: /app}\n"
	write("forj.deploy.yml", binding)
	var help strings.Builder
	if cmd, ok, err := Dispatch([]string{"help", "deploy"}, &help); !ok || err != nil || cmd != nil || !strings.Contains(help.String(), "forj deploy --publish none") {
		t.Fatalf("offline help: %s %v", help.String(), err)
	}
	help.Reset()
	if _, _, err := Dispatch([]string{"up", "--help"}, &help); err != nil || !strings.Contains(help.String(), "replace a different release with this bundle, run forj deploy here") {
		t.Fatalf("missing replacement guidance: %s %v", help.String(), err)
	}
	if options, ok := Completions([]string{"deploy"}); !ok || !slices.Contains(options, "--publish=none") {
		t.Fatalf("missing port withdrawal option: %v", options)
	}
	if _, _, err := Dispatch([]string{"--confirm", "shop", "up"}, io.Discard); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected missing manifest, got %v", err)
	}
	write("compose.yaml", compose.GeneratedHeader+"services:\n  forj-ports:\n    labels:\n      dev.goforj.ports: shop\n")
	if _, _, err := Dispatch([]string{"--confirm", "shop", "deploy", "--publish", "none"}, io.Discard); err == nil || !strings.Contains(err.Error(), "deploy:render") {
		t.Fatalf("accepted a bundle with ports: %v", err)
	}
	if cmd, _, err := Dispatch([]string{"--confirm", "shop", "up"}, io.Discard); err != nil || cmd != nil {
		t.Fatalf("published bundle should start normally: %v", err)
	}
	t.Setenv("ROUTE", "running forj-ingress go-v1")
	if _, _, err := Dispatch([]string{"--confirm", "shop", "deploy"}, io.Discard); err == nil || !strings.Contains(err.Error(), "shop.test") {
		t.Fatalf("missed existing HTTPS route: %v", err)
	}
	t.Setenv("ROUTE", "")
	write("compose.yaml", compose.GeneratedHeader+"services: {app: {image: demo}}\n")
	for _, op := range []string{"up", "deploy"} {
		if cmd, _, err := Dispatch([]string{"--confirm", "shop", op}, io.Discard); cmd != nil || err == nil || !strings.Contains(err.Error(), "forj deploy --publish none") {
			t.Errorf("expected %s to stop with a recovery command: %v", op, err)
		}
	}
	t.Setenv("MODE", "unavailable")
	if _, _, err := Dispatch([]string{"--confirm", "shop", "deploy"}, io.Discard); err == nil || !strings.Contains(err.Error(), "proxy ps") {
		t.Fatalf("inconclusive port check: %v", err)
	}
	t.Setenv("MODE", "fresh")
	if cmd, _, err := Dispatch([]string{"--confirm", "shop", "deploy"}, io.Discard); cmd != nil || err != nil {
		t.Fatalf("new private stack blocked: %v", err)
	}
	for _, tc := range []struct{ mode, args, problem string }{
		{"busy", "deploy --publish none", "deployment lock"},
		{"inspect", "deploy --publish none", "inspect deployment services"},
		{"override", "deploy --publish none", "compose.override.yaml"},
		{"failed", "deploy --publish=none", "exit status 4"},
		{"stop", "deploy --publish none", "retry forj deploy --publish none"},
		{"success", "deploy --publish none", ""},
		{"fresh", "deploy --publish=none", ""},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			t.Setenv("MODE", tc.mode)
			write("calls", "")
			var out strings.Builder
			cmd, handled, err := Dispatch(append([]string{"--confirm", "shop"}, strings.Fields(tc.args)...), &out)
			var exit ExitError
			if errors.As(err, &exit) != (tc.mode == "failed") || tc.mode == "failed" && exit.ExitCode() != 4 {
				t.Fatalf("incorrect Compose exit status: %v", err)
			}
			if cmd != nil || !handled || (tc.problem == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), tc.problem) {
				t.Fatalf("withdrawal: %v, %v", cmd, err)
			}
			log, err := os.ReadFile("calls")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat("owner"); !os.IsNotExist(err) {
				t.Fatal("lock leaked")
			}
			trace := string(log)
			stop := strings.Index(trace, "stop proxy")
			up := strings.Index(trace, "up --detach --wait --build")
			wantStart := tc.problem == "" || tc.mode == "failed" || tc.mode == "stop"
			wantStop := tc.mode == "success" || tc.mode == "stop"
			if (up >= 0) != wantStart || (stop >= 0) != wantStop || stop >= 0 && up >= stop {
				t.Fatalf("wrong withdrawal order:\n%s", trace)
			}
			removedNetwork := strings.Contains(trace, "network rm network")
			reported := strings.Contains(out.String(), "TCP and UDP")
			if removedNetwork != (tc.problem == "") || reported != removedNetwork {
				t.Fatalf("unexpected result %q:\n%s", out.String(), trace)
			}
		})
	}
	write("forj.deploy.yml", binding+"migrations: [migrate_app]\n")
	write("calls", "")
	if _, _, err := Dispatch([]string{"--confirm", "shop", "deploy", "--publish=none"}, io.Discard); err == nil || !strings.Contains(err.Error(), "migration service") {
		t.Fatalf("missing migration did not block withdrawal: %v", err)
	}
	log, err := os.ReadFile("calls")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(log), "config --services") != 1 || strings.Contains(string(log), "network rm") {
		t.Fatalf("expected a single service check and no removal:\n%s", log)
	}
}

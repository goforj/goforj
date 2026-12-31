package deploy

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"goforj.dev/internal/compose"
	"goforj.dev/internal/descriptor"
	"goforj.dev/project"
)

// migratedHTTPStack describes the API preset, whose migration service shares the App's image context.
func migratedHTTPStack() deploymentStack {
	s := newDeploymentStack("shop")
	s.Domain = "shop.example.com"
	s.nativeProxy = true
	s.addApp(descriptor.App{Name: project.DefaultAppName, Runtimes: []descriptor.Runtime{{DefaultPort: 3000}}}, project.Components{WebAPI: true, DatabaseSQLite: true}, nil)
	s.setImage("app", "./image", "amd64")
	return s
}

// TestDeploymentSharedMigrationImage prevents parallel builds from producing different images for one App.
func TestDeploymentSharedMigrationImage(t *testing.T) {
	s := migratedHTTPStack()
	app, migration := s.Services["app"], s.Services["migrate_app"]
	if app["build"] != "./image" || app["image"] != releaseImageName("shop", "app", "./image") || migration["image"] != app["image"] {
		t.Fatalf("expected a shared local image, got App %v and migration %v", app, migration)
	}
	if _, duplicate := migration["build"]; duplicate {
		t.Fatal("migration has an independent build")
	}
	for _, service := range []map[string]any{app, migration} {
		if service["platform"] != "linux/amd64" || service["pull_policy"] != "never" {
			t.Fatalf("service could use another image: %v", service)
		}
	}
}

// TestMigratedHandoffEligibility keeps coupled schemas and background roles on the existing path.
func TestMigratedHandoffEligibility(t *testing.T) {
	s := migratedHTTPStack()
	if s.handoffExclusion(false) != "" {
		t.Fatal("expected the API preset to support an HTTP handoff")
	}
	s.Name = strings.Repeat("x", 128)
	if s.handoffExclusion(false) != "" {
		t.Fatal("the shortened handoff alias must also work with migrations")
	}
	for _, change := range []func(*deploymentStack){
		func(s *deploymentStack) { s.addApp(descriptor.App{Name: "other"}, project.Components{}, nil) },
		func(s *deploymentStack) { s.Migrations = []string{"migrate_other"} },
		func(s *deploymentStack) { s.Migrations = append(s.Migrations, "migrate_other") },
		func(s *deploymentStack) { delete(s.Services, "migrate_app") },
		func(s *deploymentStack) { s.Roles["app"] = deploymentAppReport{Roles: []string{"http", "scheduler"}} },
	} {
		copy := migratedHTTPStack()
		change(&copy)
		if copy.handoffExclusion(false) == "" {
			t.Fatalf("unsafe deployment was eligible: %+v", copy)
		}
	}
}

// TestMigratedHandoff checks the real activation callback, including service tag and environment isolation.
func TestMigratedHandoff(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	const fixture = `#!/bin/sh
set -eu
test "$1" = --host && test "$2" = ssh://docker@fixture.test
shift 2
step() {
 echo "$1" >>"$ROOT/steps"
 if [ "$FAIL" = "edit-$1" ]; then echo 'DB_DSN=${DB_SERVER}' >> "$ROOT/deploy/production/.env";fi
 if [ "$FAIL" = "$1" ]; then exit 1;fi
}
case "$*" in
"exec forj-ingress ingress list") step list;echo '[{"project":"shop","domain":"shop.example.com","upstream":"shop-web:3000"}]';;
"ps -aq "*)
 step find
 if [ "$FAIL" = missing-env ]; then /bin/rm -f "$ROOT/deploy/production/.env"; fi
 if [ -e "$ROOT/started" ];then echo "$ID";fi;;
"compose -p shop -f compose.yaml -f - build $BUILDS")
 test -z "${DB_INPUT:-}"
 /bin/cat >"$ROOT/service"
 /usr/bin/grep -Fq '"migrate_app":{"image":"forj.local/handoff:' "$ROOT/service"
 step build;;
"compose -p shop -f compose.yaml -f - up --detach --no-build --force-recreate migrate_app")
 /usr/bin/cmp "$ROOT/service" -
 step migrate;;
"compose -p shop -f compose.yaml -f - ps --all --quiet migrate_app")
 step inspect;echo abc;;
"wait abc") step wait;if [ "$FAIL" = schema ];then echo 1;else echo 0;fi;;
"compose -p shop -f compose.yaml -f - logs --tail 30 migrate_app") step logs;;
"compose -p shop -f compose.yaml -f - run --no-deps --detach --name shop-handoff --label dev.goforj.handoff=shop app")
 test -z "${DB_INPUT:-}"
 /usr/bin/cmp "$ROOT/service" -
 step candidate;: >"$ROOT/started";;
"exec $ID /app health --url http://127.0.0.1:3000 --fail") step ready;;
"inspect "*) step state;echo "exited (exit code 1)";;
"exec forj-ingress ingress register "*shop-handoff:3000) step switch;;
"exec forj-ingress ingress register "*shop-web:3000) step publish;;
"exec forj-ingress ingress drain --domain shop.example.com") step drain;;
"image tag forj.local/handoff:"*" shop-forj-ports")
 /usr/bin/grep -Fq "\"forj-ports\":{\"image\":\"$3\"" "$ROOT/service";step promote-ports;;
"image tag forj.local/handoff:"*" shop-app")
 /usr/bin/grep -Fq "\"image\":\"$3\"" "$ROOT/service";step promote;;
"compose -p shop -f compose.yaml up --detach --wait --no-build --no-deps $RUNTIME")
 test -z "${DB_INPUT:-}"
 step activate;;
"ps -q "*)
 step recover;;
"image rm --force --no-prune forj.local/handoff:"*)
 /usr/bin/grep -Fq "\"image\":\"$5\"" "$ROOT/service";step untag;;
"container inspect "*" $ID") echo 65;;
"stop $ID") step stop;;
"rm $ID") step remove;;
*) echo "Unexpected $*" >&2;exit 2;;
esac`
	const prep = "list find build migrate inspect wait "
	const ready = prep + "candidate find ready "
	const complete = ready + "switch drain promote activate publish drain stop remove untag"
	for _, tc := range []struct {
		name, fail, steps string
		restore           bool
	}{
		{"success", "", complete, false},
		{"managed database and ports", "", strings.Replace(complete, "promote", "promote-ports promote", 1), false},
		{"build", "build", "list find build untag", true},
		{"connection added during route lookup", "edit-find", "list find", true},
		{"production file removed during route lookup", "missing-env", "list find", true},
		{"connection added during build", "edit-build", "list find build untag", true},
		{"connection added during migration", "edit-wait", prep + "untag", true},
		{"connection added during drain", "edit-drain", ready + "switch drain recover untag", true},
		{"migration", "schema", prep + "untag", true},
		{"start candidate", "candidate", prep + "candidate untag", true},
		{"unhealthy", "ready", ready + "state stop remove untag", true},
		{"promotion", "promote", ready + "switch drain promote recover untag", true},
		{"activation", "activate", ready + "switch drain promote activate recover untag", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			t.Chdir(root)
			t.Setenv("ROOT", root)
			t.Setenv("PATH", root)
			t.Setenv("DB_INPUT", "must-not-leak")
			t.Setenv("FAIL", tc.fail)
			t.Setenv("ID", strings.Repeat("c", 64))
			if err := os.MkdirAll(deploymentDir, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile("docker", []byte(fixture), 0700); err != nil {
				t.Fatal(err)
			}
			stack := migratedHTTPStack()
			previous := deploymentRelease{
				Project: "shop", Daemon: "test", Domain: "shop.example.com", Migrates: true,
				Apps: []string{"app"}, Manifest: deploymentHeader + "old", Binding: deploymentHeader + "old",
			}
			t.Setenv("BUILDS", "app")
			t.Setenv("RUNTIME", "app")
			if tc.name == "managed database and ports" {
				stack.Services["database_app"] = map[string]any{"image": "postgres:16"}
				if err := stack.publishPorts([]string{"9000:3000/tcp"}); err != nil {
					t.Fatal(err)
				}
				previous.Publish = stack.Listeners.spec()
				t.Setenv("BUILDS", "app forj-ports")
				t.Setenv("RUNTIME", "app database_app forj-ports")
			}
			previous.Inputs = fixtureReleaseInputs(t)
			next := previous
			next.Manifest = deploymentHeader + "services:\n  app:\n    environment:\n      FORJ_APP: app\n      DB_DRIVER: sqlite\n      DB_INPUT: " + compose.FileValue("DB_INPUT")
			next.Binding = deploymentHeader + "new"
			if err := next.writeDescriptors(); err != nil {
				t.Fatal(err)
			}
			if previous.canAutomaticallyRestore(next) {
				t.Fatal("migrations must not enable automatic rollback")
			}
			history := deploymentHistory{Active: previous}
			args := []string{"--host", "ssh://docker@fixture.test"}
			err := history.deploy(t.Context(), args, &stack, next, false, runOnHost("docker@fixture.test", false))
			data, readErr := os.ReadFile("steps")
			if readErr != nil {
				t.Fatal(readErr)
			}
			if (err != nil) != (tc.fail != "") || strings.Join(strings.Fields(string(data)), " ") != tc.steps {
				t.Fatalf("steps %s, error %v", data, err)
			}
			if strings.HasPrefix(tc.fail, "edit-") && (!strings.Contains(err.Error(), ".env") || !strings.Contains(err.Error(), "run forj deploy")) {
				t.Fatalf("missing connection change guidance: %v", err)
			}
			if tc.fail == "missing-env" && !strings.Contains(err.Error(), ".env") {
				t.Fatalf("missing production file diagnostics: %v", err)
			}
			expected := next
			if tc.restore {
				expected = previous
			}
			for file, want := range map[string]string{"compose.yaml": expected.Manifest, "forj.deploy.yml": expected.Binding} {
				got, err := os.ReadFile(filepath.Join(deploymentDir, file))
				if err != nil || string(got) != want {
					t.Fatalf("unexpected %s: %s, %v", file, got, err)
				}
			}
		})
	}
}

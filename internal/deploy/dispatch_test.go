package deploy

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"goforj.dev/internal/compose"
	"goforj.dev/internal/deploy/targets"
)

// fixtureContainerID exercises the full Docker ID check before an App receives arguments.
const fixtureContainerID = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

// TestDeploymentLogTail keeps explicit limits intact and applies the default
// to both managed and operator-owned Compose invocations.
func TestDeploymentLogTail(t *testing.T) {
	fakeHost(t, "")
	if err := os.MkdirAll("deploy", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("deploy/custom.yml", []byte(deploymentFixture), 0600); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"production", "custom"} {
		for _, tc := range []struct{ line, want string }{
			{"logs", "logs --tail=100"}, {"logs -f app", "logs -f app --tail=100"},
			{"logs --tail 0 app", "logs --tail 0 app"}, {"logs --tail=7", "logs --tail=7"},
			{"logs --tail all", "logs --tail all"}, {"logs app --tail=all", "logs app --tail=all"},
		} {
			args := append([]string{"use", target}, strings.Fields(tc.line)...)
			cmd, handled, err := Dispatch(args, io.Discard)
			if err != nil || !handled || cmd == nil || !strings.HasSuffix(strings.Join(cmd.Args, " "), " "+tc.want) {
				t.Errorf("%v: %v, %v", args, cmd, err)
			}
		}
	}
	for _, tail := range []string{"-1", "ALL", "10.5", "18446744073709551616"} {
		cmd, _, err := Dispatch([]string{"use", "production", "logs", "--tail=" + tail}, io.Discard)
		if err == nil || !strings.Contains(err.Error(), "--tail") || cmd != nil {
			t.Errorf("accepted invalid tail %q: %v, %v", tail, cmd, err)
		}
	}
}

// fixtureAppDocker returns the service requested by the final Docker label filter.
const fixtureAppDocker = `#!/bin/sh
test "$1" = ps || exit 11
for service do :; done
printf '{"Project":"shop-prod","Service":"%s","State":"running","ID":"` + fixtureContainerID + `"}\n' "${service##*=}"
`

// TestDeploymentLifecycleAppEscape keeps existing Apps reachable without changing stack operations.
func TestDeploymentLifecycleAppEscape(t *testing.T) {
	t.Setenv("DOCKER_CONTEXT", "fixture")
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	root := t.TempDir()
	t.Chdir(root)
	t.Setenv("PATH", root)
	if err := os.Mkdir("deploy", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "docker"), []byte(fixtureAppDocker), 0700); err != nil {
		t.Fatal(err)
	}
	fixture := deploymentFixture
	for _, op := range deploymentOperations {
		fixture += fmt.Sprintf("  %s: {service: svc-%s, binary: /%s}\n", op.name, op.name, op.name)
	}
	for _, path := range []string{"forj.deploy.yml", "deploy/production.yml"} {
		if err := os.WriteFile(path, []byte(fixture), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, selection := range [][]string{nil, {"use", "production"}} {
		var help bytes.Buffer
		if _, handled, err := Dispatch(append(append([]string{}, selection...), "--help"), &help); !handled || err != nil {
			t.Fatalf("root help: handled=%v, error=%v", handled, err)
		}
		prefix := "forj"
		if len(selection) > 0 {
			prefix += " use production"
			selection = append(selection, "--no-interaction")
		}
		for _, op := range deploymentOperations {
			if !strings.Contains(help.String(), prefix+" -- "+op.name+" --help") {
				t.Errorf("help omits escaped App %s: %s", op.name, help.String())
			}
			for _, command := range [][]string{{"about", "two words", "--env", "staging", "$literal"}, {"--help"}, {"--dry-run"}} {
				args := append(append(append([]string{}, selection...), "--", op.name), command...)
				cmd, handled, err := Dispatch(args, io.Discard)
				if !handled || err != nil || cmd == nil {
					t.Fatalf("%v: handled=%v, cmd=%v, error=%v", args, handled, cmd, err)
				}
				want := append([]string{"exec", "-i", fixtureContainerID, "/" + op.name}, command...)
				if !reflect.DeepEqual(cmd.Args[1:], want) {
					t.Errorf("%v: exec=%q, want %q", args, cmd.Args, want)
				}
			}
			args := append(append([]string{}, selection...), op.name)
			cmd, handled, err := Dispatch(args, io.Discard)
			if !handled || err != nil || cmd == nil || cmd.Args[1] != "compose" {
				t.Fatalf("lifecycle %v: handled=%v, cmd=%v, error=%v", args, handled, cmd, err)
			}
		}
	}
	for _, args := range [][]string{{"--"}, {"--", "missing", "about"}, {"--", "logs"}} {
		if cmd, handled, err := Dispatch(args, io.Discard); !handled || cmd != nil || err == nil {
			t.Errorf("accepted incomplete App selection %v: %v, %v, %v", args, cmd, handled, err)
		}
	}
	// The portable bundle path must also bypass deploy/up start orchestration.
	if err := os.WriteFile("forj.deploy.yml", []byte(compose.GeneratedHeader+strings.Replace(fixture, "[compose.yml, production.yml]", "[compose.yaml]", 1)), 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"deploy", "up"} {
		cmd, handled, err := Dispatch([]string{"--", name, "--help"}, io.Discard)
		if !handled || err != nil || cmd == nil || cmd.Args[1] != "exec" {
			t.Errorf("portable App %s: handled=%v, cmd=%v, error=%v", name, handled, cmd, err)
		}
	}
}

// deploymentFixture covers default and named Apps in a user-owned binding.
const deploymentFixture = `project: shop-prod
files: [compose.yml, production.yml]
env_file: production.env
apps:
  app: {service: api, binary: /app}
  admin: {service: staff, binary: /admin}
`

// TestExplicitSourceCommandsStayLocal rejects source workflows before reading target configuration or contacting a host.
func TestExplicitSourceCommandsStayLocal(t *testing.T) {
	h := fakeHost(t, "")
	if err := targets.Select(targets.Selection{Name: h.name, Project: h.project, Context: h.shared.Context, Daemon: h.engine.id}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("deploy.yaml", []byte("invalid: ["), 0600); err != nil {
		t.Fatal(err)
	}
	for _, command := range [][]string{
		{"build"}, {"dev"}, {"run"}, {"make:controller", "Reports"},
		{"help", "build"}, {"build", "--help"}, {"--dev=false", "build"},
		{"env:set", "NAME", "value"}, {"project:describe"}, {"resources:migrate"},
	} {
		if cmd, handled, err := Dispatch(command, io.Discard); cmd != nil || handled || err != nil {
			t.Errorf("persisted target captured local %q: cmd=%v, handled=%v, error=%v", command, cmd, handled, err)
		}
		for _, flags := range [][]string{nil, {"--no-interaction"}} {
			args := append(append([]string{"use", "production"}, flags...), command...)
			cmd, handled, err := Dispatch(args, io.Discard)
			if cmd != nil || !handled || err == nil || !strings.Contains(err.Error(), "runs locally") || !strings.Contains(err.Error(), "without use NAME") {
				t.Errorf("%q: cmd=%v, handled=%v, error=%v", args, cmd, handled, err)
			}
		}
	}
	if calls, err := os.ReadFile("docker.log"); !os.IsNotExist(err) {
		t.Fatalf("source commands contacted Docker: %q, %v", calls, err)
	}
}

// TestExplicitAppOwnsSourceCommandNames preserves custom runtime commands behind an explicit App selector.
func TestExplicitAppOwnsSourceCommandNames(t *testing.T) {
	fakeHost(t, `
"exec -i") printf '%s:0' "$7" > token; echo selected-app;;
"exec BBBB") /bin/cat token;;
`)
	var out bytes.Buffer
	cmd, handled, err := Dispatch([]string{"use", "production", "--no-interaction", "app", "build"}, &out)
	if cmd != nil || !handled || err != nil || out.String() != "selected-app\n" {
		t.Fatalf("explicit App command: cmd=%v, handled=%v, error=%v, output=%q", cmd, handled, err, out.String())
	}
	calls, err := os.ReadFile("docker.log")
	if err != nil || !strings.Contains(string(calls), "exec -i "+strings.Repeat("b", 64)+" /bin/sh -c") || !strings.Contains(string(calls), " /app build\n") {
		t.Fatalf("custom build did not reach the selected App: %q, %v", calls, err)
	}
}

// TestManagedAppUsageExit preserves the App's status for CLI hints after
// releasing the lock held while an unfamiliar command ran.
func TestManagedAppUsageExit(t *testing.T) {
	fakeHost(t, `"exec -i") test -f owner; printf '%s:80' "$7" > token; exit 80;;
"exec BBBB") /bin/cat token;;`)
	args := []string{"use", "production", "--no-interaction", "status"}
	cmd, handled, err := Dispatch(args, io.Discard)
	var exit ExitError
	if cmd != nil || !handled || !errors.As(err, &exit) || exit.ExitCode() != 80 {
		t.Fatalf("managed usage exit: %v, %v, %v", cmd, handled, err)
	}
	if _, err := os.Stat("owner"); !os.IsNotExist(err) {
		t.Fatalf("usage error left the deployment locked: %v", err)
	}
}

// TestHostInspectionDuringEdits keeps a deployed App observable while the
// caller edits unrelated development files or renders a portable bundle.
func TestHostInspectionDuringEdits(t *testing.T) {
	h := fakeHost(t, `
"ps -a") echo '{"project":"shop-production","id":"BBBB","service":"staff","state":"running","build":"AAAA"}';;
"exec -i") read -r input; echo "$input";;
`)
	h.record.History.Active.Binding += "  admin: {service: staff, binary: /admin}\n"
	h.record.Override = []byte("services:\n  staff:\n    environment: {CUSTOM: saved}\n")
	writeFakeHost(t, h)
	if err := os.MkdirAll(deploymentDir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"compose.yaml", ".env", deploymentDir + "/compose.override.yaml", deploymentDir + "/.env", deploymentDir + "/forj.deploy.yml"} {
		if err := os.WriteFile(path, []byte("invalid: ["), 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("DOCKER_HOST", "ssh://unrelated")
	for _, args := range [][]string{{"ps", "--all"}, {"logs", "staff"}, {"admin", "about"}} {
		cmd, handled, err := Dispatch(append([]string{"use", "production"}, args...), io.Discard)
		if err != nil || !handled || cmd == nil {
			t.Fatalf("%v: handled=%v, cmd=%v, error=%v", args, handled, cmd, err)
		}
		if args[0] == "admin" {
			if cmd.Stdin != nil || strings.Join(cmd.Args[1:], " ") != "--context fixture exec -i "+strings.Repeat("b", 64)+" /admin about" {
				t.Fatalf("App did not receive its own command and stdin: %v", cmd.Args)
			}
			cmd.Stdin = strings.NewReader("user input\n")
			if out, err := cmd.Output(); err != nil || string(out) != "user input\n" {
				t.Fatalf("App input %q, %v", out, err)
			}
			continue
		}
		want := "--context fixture compose --project-name shop-production --env-file " + os.DevNull + " --file - " + strings.Join(args, " ")
		if args[0] == "logs" {
			want += " --tail=100"
		}
		if cmd.Stdin == nil || strings.Join(cmd.Args[1:], " ") != want {
			t.Fatalf("read local files: %v", cmd.Args)
		}
		manifest, err := io.ReadAll(cmd.Stdin)
		if err != nil || string(manifest) != "services:\n    app:\n        image: scratch\n    staff:\n        image: scratch\n" {
			t.Fatalf("unexpected Compose input %q: %v", manifest, err)
		}
	}
}

// TestDeploymentSelection confines automatic routing to a bound directory.
func TestDeploymentSelection(t *testing.T) {
	t.Chdir(t.TempDir())
	if cmd, _, err := Dispatch([]string{"about"}, io.Discard); cmd != nil || err != nil {
		t.Fatalf("unbound command: %v %v", cmd, err)
	}
	if err := os.Mkdir("deploy", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("deploy/prod.yml", []byte(deploymentFixture+"host: deploy@host\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("COMPOSE_PROFILES", "unrelated")
	cmd, _, err := Dispatch([]string{"use", "prod", "--no-interaction", "deploy"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"docker", "--host", "ssh://deploy@host", "compose", "--project-name", "shop-prod", "--env-file", "production.env", "--file", "compose.yml", "--file", "production.yml", "up", "--detach", "--wait", "--build"}
	if !reflect.DeepEqual(cmd.Args, want) || strings.Contains(strings.Join(cmd.Env, "\n"), "COMPOSE_PROFILES=") {
		t.Fatalf("wrong Compose invocation: %q", cmd.Args)
	}
	for _, args := range [][]string{{"use", "", "ps"}, {"use", "../prod", "ps"}, {"use", "missing", "about"}, {"use", "prod", "down", "-v"}, {"use", "prod", "up", "-f", "other.yml"}, {"use", "prod", "admin"}} {
		if _, _, err := Dispatch(args, io.Discard); err == nil {
			t.Errorf("accepted %q", args)
		}
	}
}

// TestDeploymentOperationOptions checks the allowlist before approval or any Docker command.
func TestDeploymentOperationOptions(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	d := selectedDeployment{mode: managedDeployment}
	for _, line := range []string{
		"logs -f --since=5m --tail 20 api", "logs --follow --tail=all", "ps --all --format json",
		"ps -a -q", "up --pull missing --scale api=2 --wait-timeout 30 --build",
	} {
		if err := d.validateOperation(strings.Fields(line)); err != nil {
			t.Errorf("%s: %v", line, err)
		}
	}
	for _, line := range []string{
		"down -v", "down --remove-orphans", "up -f other.yml", "up --env-file other",
		"up --pull=", "up --scale --build", "restart --tail 3", "stop -f", "logs --since", "ps --build",
	} {
		d.args = strings.Fields(line)
		approve := func(string, []string) error {
			t.Fatalf("prompted for %s", line)
			return nil
		}
		cmd, err := d.dispatch(t.Context(), io.Discard, nil, approve)
		flag, _, _ := strings.Cut(d.args[1], "=")
		if err == nil || cmd != nil || !strings.Contains(err.Error(), flag) {
			t.Errorf("accepted %s: %v, %v", line, cmd, err)
		}
	}
}

// TestDeploymentBindingErrors prevents malformed release configuration from reaching source dispatch.
func TestDeploymentBindingErrors(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, data := range []string{"", "{}", deploymentFixture + "bogus: true", deploymentFixture + "---\n{}", deploymentFixture + "host: -bad", strings.Replace(deploymentFixture, "/app", "relative", 1), strings.Replace(deploymentFixture, "compose.yml", "''", 1)} {
		if err := os.WriteFile("forj.deploy.yml", []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := Dispatch([]string{"up"}, io.Discard); err == nil {
			t.Errorf("accepted %q", data)
		}
	}
}

// TestReadyContainer requires the intended running replica and rejects ambiguous health or identity.
func TestReadyContainer(t *testing.T) {
	const ready = `{"project":"shop","service":"api","state":"running","id":"` + fixtureContainerID + `","status":"Up 2 minutes (healthy)","oneoff":"False"}`
	for _, tc := range []struct{ field, replacement string }{
		{"shop", "other"}, {"api", "worker"}, {"running", "exited"}, {"healthy", "unhealthy"},
		{"healthy", "health: starting"}, {"healthy", "unknown"}, {"False", "True"},
		{fixtureContainerID, ""}, {fixtureContainerID, fixtureContainerID[:12]},
	} {
		other := strings.Replace(ready, tc.field, tc.replacement, 1)
		rows, err := deploymentServices(other, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := readyContainer(rows, "shop", "api"); err == nil {
			t.Errorf("accepted %s", other)
		}
		rows, err = deploymentServices(other+"\n"+ready, nil)
		if err != nil {
			t.Fatal(err)
		}
		if id, err := readyContainer(rows, "shop", "api"); err != nil || id != fixtureContainerID {
			t.Fatalf("selected %q: %v", id, err)
		}
	}
}

// TestHostAppSnapshot uses one live service snapshot for a write and keeps
// inspection available if a different build is already running.
func TestHostAppSnapshot(t *testing.T) {
	fakeHost(t, `
"ps -a") echo '{"project":"shop-production","id":"BBBB","service":"app","state":"running","build":"'"$BUILD"'"}';;
"exec -i") test -f owner; printf '%s:0' "$7" > token; echo "$*" >changes;;
"exec BBBB") /bin/cat token;;
`)
	write := []string{"use", "production", "--no-interaction", "migrate"}
	t.Setenv("BUILD", strings.Repeat("c", 64))
	if cmd, _, err := Dispatch(write, io.Discard); cmd != nil || err == nil || !strings.Contains(err.Error(), "host is running") {
		t.Fatalf("stale write: %v, %v", cmd, err)
	}
	if cmd, _, err := Dispatch([]string{"use", "production", "about"}, io.Discard); err != nil || cmd == nil {
		t.Fatalf("inspect newer release: %v, %v", cmd, err)
	}
	t.Setenv("BUILD", strings.Repeat("a", 64))
	cmd, handled, err := Dispatch(write, io.Discard)
	changes, readErr := os.ReadFile("changes")
	if !handled || err != nil || cmd != nil || readErr != nil || !strings.HasPrefix(string(changes), "exec -i "+strings.Repeat("b", 64)+" /bin/sh -c") || !strings.HasSuffix(string(changes), " /app migrate\n") {
		t.Fatalf("write to current release: %v, %v, %v, %s", cmd, err, readErr, changes)
	}
	queries, err := os.ReadFile("docker.log")
	if err != nil || strings.Count(string(queries), "--context fixture exec ") != 2 || strings.Count(string(queries), "--no-trunc") != 3 || strings.Count(string(queries), "--filter label=com.docker.compose.service=") != 1 {
		t.Fatalf("expected one snapshot per command, filtered only for about: %s, %v", queries, err)
	}
}

// TestDeploymentAppRecovery keeps recovery commands in the environment the user selected.
func TestDeploymentAppRecovery(t *testing.T) {
	t.Setenv("DOCKER_CONTEXT", "fixture")
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	root := t.TempDir()
	t.Chdir(root)
	t.Setenv("PATH", root)
	if err := os.Mkdir("deploy", 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"forj.deploy.yml", "deploy/production.yml"} {
		if err := os.WriteFile(name, []byte(deploymentFixture), 0600); err != nil {
			t.Fatal(err)
		}
	}
	const docker = "#!/bin/sh\nprintf '%s\\n' \"$PS_ROWS\"\n"
	if err := os.WriteFile(filepath.Join(root, "docker"), []byte(docker), 0700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args, rows, want string
	}{
		{"about", "", "no running container for shop-prod/api. Start the service with forj up api"},
		{"use production admin about", "", "no running container for shop-prod/staff. Start the service with forj use production up staff"},
		{"use production about", `{"Project":"shop-prod","Service":"api","State":"running","Health":"unhealthy","ID":"` + fixtureContainerID + `"}`, "no ready container for shop-prod/api. Check forj use production ps --all and forj use production logs api"},
	} {
		t.Run(tc.args, func(t *testing.T) {
			t.Setenv("PS_ROWS", tc.rows)
			cmd, selected, err := Dispatch(strings.Fields(tc.args), io.Discard)
			if cmd != nil || !selected || err == nil || err.Error() != tc.want {
				t.Fatalf("cmd=%v, selected=%v, error=%v, want %q", cmd, selected, err, tc.want)
			}
		})
	}
}

// TestDeploymentAppDispatch verifies argv boundaries and the single selected container.
func TestDeploymentAppDispatch(t *testing.T) {
	t.Setenv("DOCKER_CONTEXT", "fixture")
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	root := t.TempDir()
	t.Chdir(root)
	t.Setenv("PATH", root)
	if err := os.WriteFile("forj.deploy.yml", []byte(deploymentFixture), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "docker"), []byte(fixtureAppDocker), 0700); err != nil {
		t.Fatal(err)
	}
	for _, prefix := range []string{"", "app", "admin"} {
		args := []string{"reports:export", "two words", "--env", "staging", "$literal"}
		binary := "/app"
		if prefix == "admin" {
			binary = "/admin"
		}
		want := append([]string{fixtureContainerID, binary}, args...)
		if prefix != "" {
			args = append([]string{prefix}, args...)
		}
		cmd, _, err := Dispatch(args, io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(cmd.Args[len(cmd.Args)-len(want):], want) {
			t.Errorf("unexpected exec: %q", cmd.Args)
		}
	}
	if err := os.Remove("docker"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Dispatch([]string{"about"}, io.Discard); err == nil {
		t.Fatal("missing Docker fell back to local command")
	}
}

// TestDeploymentAppHelpDispatch keeps supported help spellings on the selected App binary.
func TestDeploymentAppHelpDispatch(t *testing.T) {
	t.Setenv("DOCKER_CONTEXT", "fixture")
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	root := t.TempDir()
	t.Chdir(root)
	t.Setenv("PATH", root)
	if err := os.Mkdir("deploy", 0700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"forj.deploy.yml", "deploy/production.yml"} {
		if err := os.WriteFile(path, []byte(deploymentFixture+"  completion: {service: complete, binary: /completion}\n  use: {service: app-use, binary: /use}\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "docker"), []byte(fixtureAppDocker), 0700); err != nil {
		t.Fatal(err)
	}
	for _, selection := range [][]string{nil, {"use", "production", "--no-interaction"}} {
		for _, tc := range []struct {
			args, want []string
			exampleApp string
		}{
			{[]string{"help", "admin", "about"}, []string{"/admin", "about", "--help"}, "admin"},
			{[]string{"admin", "help", "about"}, []string{"/admin", "about", "--help"}, "admin"},
			{[]string{"help", "admin"}, []string{"/admin", "--help"}, ""},
			{[]string{"admin", "about", "--help"}, []string{"/admin", "about", "--help"}, "admin"},
			{[]string{"db", "-h"}, []string{"/app", "db", "-h"}, "app"},
			{[]string{"admin", "cache", "--help"}, []string{"/admin", "cache", "--help"}, "admin"},
			{[]string{"db", "--", "--help"}, []string{"/app", "db", "--", "--help"}, ""},
			{[]string{"app", "--", "--help"}, []string{"/app", "--", "--help"}, ""},
			{[]string{"cache", "--print"}, []string{"/app", "cache", "--print"}, ""},
			{[]string{"help", "app", "about"}, []string{"/app", "about", "--help"}, "app"},
			{[]string{"app", "help", "about"}, []string{"/app", "about", "--help"}, "app"},
			{[]string{"help", "about"}, []string{"/app", "help", "about"}, "app"},
			{[]string{"help", "unknown"}, []string{"/app", "help", "unknown"}, "app"},
			{[]string{"unknown", "help", "about"}, []string{"/app", "unknown", "help", "about"}, ""},
			{[]string{"about", "help"}, []string{"/app", "about", "help"}, ""},
			{[]string{"admin", "help", "about", "--", "two words"}, []string{"/admin", "help", "about", "--", "two words"}, ""},
			{[]string{"help", "admin", "--", "about"}, []string{"/app", "help", "admin", "--", "about"}, ""},
			{[]string{"help", "completion", "--", "about"}, []string{"/app", "help", "completion", "--", "about"}, ""},
			{[]string{"--", "admin", "help", "about"}, []string{"/admin", "help", "about"}, "admin"},
			{[]string{"--", "completion", "--help"}, []string{"/completion", "--help"}, ""},
			{[]string{"--", "use", "--help"}, []string{"/use", "--help"}, ""},
		} {
			args := append(append([]string{}, selection...), tc.args...)
			cmd, handled, err := Dispatch(args, io.Discard)
			if err != nil || !handled || cmd == nil {
				t.Fatalf("%v: command=%v, handled=%v, error=%v", args, cmd, handled, err)
			}
			want := []string{"exec", "-i"}
			if tc.exampleApp != "" {
				prefix := "forj"
				if len(selection) > 0 {
					prefix += " use production"
				}
				want = append(want, "--env", "FORJ_COMMAND_PREFIX="+prefix+" "+tc.exampleApp)
			}
			want = append(append(want, fixtureContainerID), tc.want...)
			if !reflect.DeepEqual(cmd.Args[1:], want) {
				t.Errorf("%v: got %q, want %q", args, cmd.Args[1:], want)
			}
		}
	}
	if cmd, handled, err := Dispatch([]string{"completion", "--help"}, io.Discard); cmd != nil || handled || err != nil {
		t.Fatalf("framework completion captured: %v, %v, %v", cmd, handled, err)
	}
	for _, tc := range []struct{ name, binary string }{{"completion", "/completion"}, {"use", "/use"}} {
		cmd, handled, err := Dispatch([]string{"use", "production", "help", tc.name}, io.Discard)
		if err != nil || !handled || cmd == nil || !reflect.DeepEqual(cmd.Args[1:], []string{"exec", "-i", fixtureContainerID, tc.binary, "--help"}) {
			t.Errorf("target App help %s: %v, %v, %v", tc.name, cmd, handled, err)
		}
	}
	cmd, handled, err := Dispatch([]string{"use", "production", "completion", "--help"}, io.Discard)
	if err != nil || !handled || cmd == nil || !reflect.DeepEqual(cmd.Args[1:], []string{"exec", "-i", fixtureContainerID, "/completion", "--help"}) {
		t.Fatalf("explicit environment completion App: %v, %v, %v", cmd, handled, err)
	}
}

// TestProvisionRunsOutsideDeployment ensures host setup works before an App is deployed.
func TestProvisionRunsOutsideDeployment(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("forj.deploy.yml", []byte(deploymentFixture), 0600); err != nil {
		t.Fatal(err)
	}
	cmd, _, err := Dispatch([]string{"host:provision", "box", "--dry-run"}, io.Discard)
	if err != nil || cmd != nil {
		t.Fatalf("host setup delegated to deployment: %v, %v", cmd, err)
	}
}

// TestDeploymentMigrationGate proves a failed candidate cannot reach the App replacement command.
func TestDeploymentMigrationGate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	root := t.TempDir()
	t.Chdir(root)
	t.Setenv("PATH", root)
	const script = `#!/bin/sh
printf '%s\n' "$*" >> calls
case "$*" in
 *"config --services") [ "$MODE" != inspect ] || exit 1; printf '%s\n' "$SERVICES" ;;
 *build) [ "$MODE" != build ] || exit 2; if [ "$MODE" = edited ]; then echo DB_DSN=other >> .env; fi ;;
 *"--force-recreate migrate_app") [ "$MODE" != start ] || exit 1 ;;
 *"ps --all --quiet migrate_app") [ "$MODE" != missingID ] || exit 1; [ "$MODE" != extraID ] || echo another; echo container ;;
 "wait container")
   case "$MODE" in
     wait) exit 255 ;;
     invalid) echo invalid ;;
     migrate) echo 23 ;;
     *) echo 0 ;;
   esac ;;
esac
`
	if err := os.WriteFile(filepath.Join(root, "docker"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	d := composeDeployment{Binding: compose.Binding{Migrations: []string{"migrate_app"}}}
	if err := (selectedDeployment{composeDeployment: d}).validateOperation([]string{"deploy", "api"}); err == nil {
		t.Fatal("service selection bypassed migration gate")
	}
	for _, tc := range []struct{ mode, services, want string }{
		{"inspect", "", "inspect deployment services"},
		{"missing", "api", "unavailable"},
		{"empty", "migrate_app", "no runtime"},
		{"build", "api migrate_app", "build release"},
		{"edited", "api migrate_app", "changed during deployment"},
		{"start", "api migrate_app", "start migration"},
		{"missingID", "api migrate_app", "expected one container"},
		{"extraID", "api migrate_app", "expected one container"},
		{"wait", "api migrate_app", "wait for migration"},
		{"invalid", "api migrate_app", "invalid exit status"},
		{"migrate", "api migrate_app", "migration migrate_app failed"},
		{"ready", "api migrate_app db", ""},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			t.Setenv("MODE", tc.mode)
			t.Setenv("SERVICES", tc.services)
			if err := os.WriteFile("calls", nil, 0600); err != nil {
				t.Fatal(err)
			}
			d := d
			if tc.mode == "edited" {
				if err := os.WriteFile(".env", nil, 0600); err != nil {
					t.Fatal(err)
				}
				inputs, err := compose.ResolveInputs([]byte(deploymentHeader+"services: {app: {environment: {DB_DRIVER: sqlite}}}"), ".env", false)
				if err != nil {
					t.Fatal(err)
				}
				d.inputs = inputs
			}
			cmd, err := d.lifecycle(t.Context(), []string{"compose"}, []string{"deploy"})
			unknown := slices.Contains([]string{"missingID", "extraID", "wait", "invalid"}, tc.mode)
			if errors.Is(err, compose.ErrMigrationUnconfirmed) != unknown || deploymentOutcomeUnconfirmed(err) != unknown {
				t.Fatalf("unexpected migration result: %v", err)
			}
			if tc.want != "" {
				if err == nil || !strings.Contains(err.Error(), tc.want) || cmd != nil {
					t.Fatalf("unexpected result %v, %v", cmd, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Run(); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile("calls")
			if err != nil {
				t.Fatal(err)
			}
			if string(data) != "compose config --services\ncompose build\ncompose up --detach --no-build --force-recreate migrate_app\ncompose ps --all --quiet migrate_app\nwait container\ncompose up --detach --wait --no-build --no-deps api db\n" {
				t.Fatalf("unexpected calls: %s", data)
			}
		})
	}
}

// TestDeploymentNativeHelpAliases keeps host CLI help independent of bundle validity and Docker.
func TestDeploymentNativeHelpAliases(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("PATH", t.TempDir())
	for _, fixture := range []string{deploymentFixture, "invalid binding"} {
		if err := os.WriteFile("forj.deploy.yml", []byte(fixture), 0600); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"use", "completion", "host:provision"} {
			for _, args := range [][]string{{"help", name}, {name, "--help"}} {
				cmd, handled, err := Dispatch(args, io.Discard)
				if cmd != nil || handled || err != nil {
					t.Errorf("native help %v delegated: %v, %v, %v", args, cmd, handled, err)
				}
			}
		}
	}
}

// TestMissingTargetRecovery never steers a missing production target to the only configured host.
func TestMissingTargetRecovery(t *testing.T) {
	setupManagedHelp(t)
	if err := os.WriteFile("deploy.yaml", []byte("targets:\n  staging:\n    host: ops@staging\n"), 0600); err != nil {
		t.Fatal(err)
	}
	check := func(name, want string) {
		t.Helper()
		cmd, handled, err := Dispatch([]string{"use", name, "ps"}, io.Discard)
		if cmd != nil || !handled || err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "forj deploy --dry-run") {
			t.Fatalf("missing %s: %v, %v, %v", name, cmd, handled, err)
		}
	}
	check("production", `no target "production" in this checkout. Available targets: staging`)
	if err := os.Remove("deploy.yaml"); err != nil {
		t.Fatal(err)
	}
	check("preview", "forj deploy --target preview --host USER@HOST --dry-run")
	if err := os.WriteFile("forj.deploy.yml", []byte(deploymentFixture), 0600); err != nil {
		t.Fatal(err)
	}
	check("production", `no target "production" in this bundle. Run forj --help here`)
}

// TestCustomBindingRecovery never turns status, help or a preview into advice to update a live stack.
func TestCustomBindingRecovery(t *testing.T) {
	setupManagedHelp(t)
	if err := os.Mkdir("deploy", 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"custom", "staging"} {
		if err := os.WriteFile(filepath.Join("deploy", name+".yml"), []byte(deploymentFixture), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ command, want string }{
		{"use custom deploy:status", "forj use custom ps"},
		{"use custom --no-interaction deploy:rollback", "forj use custom ps"},
		{"use custom help deploy:unroute", "forj use custom ps"},
		{"use custom deploy --dry-run", "forj use custom deploy --help"},
		{"use staging deploy:status", "forj deploy:status --target staging"},
	} {
		cmd, handled, err := Dispatch(strings.Fields(tc.command), io.Discard)
		if cmd != nil || !handled || err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "to apply") {
			t.Errorf("%s: cmd=%v, handled=%v, error=%v, want %s", tc.command, cmd, handled, err, tc.want)
		}
	}
	if err := os.Remove("deploy.yaml"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir("deploy.yaml", 0700); err != nil {
		t.Fatal(err)
	}
	cmd, handled, err := Dispatch([]string{"use", "staging", "deploy:status"}, io.Discard)
	if cmd != nil || !handled || err == nil || !strings.Contains(err.Error(), "deploy.yaml must be a regular file") {
		t.Fatalf("broken shared config fell back to a custom binding: %v, %v, %v", cmd, handled, err)
	}
}

// TestOneShotManagedSourceRecovery keeps source-only recovery on the requested target without host access.
func TestOneShotManagedSourceRecovery(t *testing.T) {
	setupManagedHelp(t)
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"deploy:status", "--json"}, "forj deploy:status --json --target staging"},
		{[]string{"--no-interaction", "deploy:ci"}, "forj deploy:ci --help --target staging"},
		{[]string{"deploy:listen", "owner/shop"}, "forj deploy:listen --help --target staging"},
		{[]string{"deploy:render"}, "forj deploy:render --help from the Project root"},
		{[]string{"deploy:rollback"}, "forj deploy:rollback --target staging"},
		{[]string{"deploy:unroute"}, "forj deploy:unroute --target staging"},
		{[]string{"--no-interaction", "deploy:rollback"}, "forj deploy:rollback --target staging --no-interaction"},
		{[]string{"--no-interaction", "deploy:unroute"}, "forj deploy:unroute --target staging --no-interaction"},
		{[]string{"help", "deploy:rollback"}, "forj deploy:rollback --help --target staging"},
		{[]string{"deploy"}, "forj deploy --target staging"},
		{[]string{"--no-interaction", "deploy"}, "forj deploy --target staging --no-interaction"},
		{[]string{"--no-interaction", "deploy", "--dry-run"}, "forj deploy --dry-run --target staging --no-interaction"},
		{[]string{"deploy:rollback", "--target", "production"}, "forj deploy:rollback --help --target staging"},
		{[]string{"deploy:rollback", "--json"}, "forj deploy:rollback --json --target staging"},
		{[]string{"deploy:unroute", "--dry-run"}, "forj deploy:unroute --help --target staging"},
		{[]string{"deploy:status", "--logs", "--json"}, "forj deploy:status --help --target staging"},
		{[]string{"deploy:status", "--logs"}, "forj deploy:status --logs --target staging"},
		{[]string{"deploy", "--env-file", "private.env"}, "forj deploy --help --target staging"},
	} {
		args := append([]string{"use", "staging"}, tc.args...)
		cmd, handled, err := Dispatch(args, io.Discard)
		if cmd != nil || !handled || err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%v: %v, %v, %v; want %s", args, cmd, handled, err, tc.want)
		}
		if tc.args[len(tc.args)-1] == "deploy" && !strings.Contains(err.Error(), "forj use staging up") {
			t.Errorf("deploy recovery lost runtime target: %v", err)
		}
	}
}

// TestStandaloneDeploymentModes keeps ownership separate from metadata provenance
// so display changes cannot enable or disable bundle safeguards.
func TestStandaloneDeploymentModes(t *testing.T) {
	for _, tc := range []struct {
		name, files, host string
		generated         bool
		mode              deploymentMode
	}{
		{name: "operator binding", files: "compose.yaml", mode: customDeployment},
		{name: "portable bundle", files: "compose.yaml", generated: true, mode: portableDeployment},
		{name: "portable override", files: "compose.yaml, compose.override.yaml", generated: true, mode: portableDeployment},
		{name: "generated SSH binding", files: "compose.yaml", host: "deploy@host", generated: true, mode: customDeployment},
		{name: "generated alternate manifest", files: "custom.yaml", generated: true, mode: customDeployment},
		{name: "generated relative spelling", files: "./compose.yaml", generated: true, mode: customDeployment},
		{name: "generated alternate first file", files: "custom.yaml, compose.yaml", generated: true, mode: customDeployment},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			raw := "project: shop-prod\nfiles: [" + tc.files + "]\napps: {app: {service: app, binary: /app}}\nmigrations: [migrate_app]\n"
			if tc.host != "" {
				raw += "host: " + tc.host + "\n"
			}
			if tc.generated {
				raw = compose.GeneratedHeader + raw
			}
			if err := os.WriteFile("forj.deploy.yml", []byte(raw), 0600); err != nil {
				t.Fatal(err)
			}
			d, err := standaloneBinding([]string{"deploy"})
			if err != nil || d == nil {
				t.Fatalf("load standalone selection: %v", err)
			}
			if d.mode != tc.mode || d.generated != tc.generated {
				t.Fatalf("mode=%v generated=%v, want mode=%v generated=%v", d.mode, d.generated, tc.mode, tc.generated)
			}
			// A different display prefix must leave the established policy intact.
			d.prefix = "forj use example"
			portable := tc.mode == portableDeployment
			if err := d.validateOperation([]string{"deploy", "--publish=none"}); (err == nil) != portable {
				t.Fatalf("port withdrawal policy changed: %v", err)
			}
			if got := d.operationCompletions([]string{"deploy"}); slices.Contains(got, "--publish=none") != portable {
				t.Fatalf("port completion policy changed: %v", got)
			}
			var help strings.Builder
			if err := d.help(&help, "deploy", "fixture"); err != nil || strings.Contains(help.String(), "in the new bundle") != portable {
				t.Fatalf("bundle guidance changed: %s, %v", help.String(), err)
			}
			d.args = []string{"--confirm", "shop-prod", "up"}
			if err := d.bundleConfirmation(); err != nil || d.unattended != portable {
				t.Fatalf("bundle confirmation policy changed: %v", err)
			}
			// Generated custom bindings still validate their migration graph.
			if err := os.WriteFile(d.Files[0], []byte(compose.GeneratedHeader+"services: ["), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := d.command(t.Context(), []string{"start", "app"}); (err != nil) != tc.generated {
				t.Fatalf("generated migration validation changed: %v", err)
			}
		})
	}
}

// TestNamedDeploymentModes keeps generated files from masquerading as custom
// targets and retains managed ownership when live bindings replace local data.
func TestNamedDeploymentModes(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.Mkdir("deploy", 0700); err != nil {
		t.Fatal(err)
	}
	for _, generated := range []bool{false, true} {
		raw := deploymentFixture
		if generated {
			raw = compose.GeneratedHeader + raw
		}
		if err := os.WriteFile("deploy/qa.yml", []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		d, err := customTarget("qa", []string{"ps"})
		if generated {
			if d != nil || err == nil || !strings.Contains(err.Error(), "is generated") {
				t.Fatalf("generated target became custom: %v, %v", d, err)
			}
		} else if err != nil || d == nil || d.mode != customDeployment || d.target != "qa" || d.prefix != "forj use qa" {
			t.Fatalf("custom target selection changed: %v, %v", d, err)
		}
	}
	for _, explicit := range []bool{false, true} {
		d := (destination{name: "qa", project: "shop-qa"}).managedCommand([]string{"up"}, explicit, true)
		d.composeDeployment = composeDeployment{Binding: compose.Binding{Files: []string{"compose.yaml"}}, generated: true}
		if d.mode != managedDeployment || d.validateOperation([]string{"deploy"}) == nil {
			t.Fatal("live binding changed managed deployment policy")
		}
		d.args = nil
		if slices.Contains(d.completions(), "deploy") {
			t.Fatal("managed runtime offered a source deployment")
		}
	}
}

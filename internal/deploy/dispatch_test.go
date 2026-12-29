package deploy

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"goforj.dev/internal/compose"
)

// fixtureContainerID exercises the full Docker ID check before an App receives arguments.
const fixtureContainerID = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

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

// TestSavedInspectionAfterRender keeps the deployed App reachable when the
// next portable bundle drops it. Only Compose may read the saved manifest.
func TestSavedInspectionAfterRender(t *testing.T) {
	t.Setenv("DOCKER_CONTEXT", "fixture")
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	root := t.TempDir()
	t.Chdir(root)
	t.Setenv("PATH", root)
	for _, dir := range []string{"deploy", filepath.Dir(releaseHistoryPath)} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	const manifest = "services: {staff: {image: admin}}\n"
	release := deploymentRelease{Project: "shop-prod", Daemon: "prod", Manifest: manifest}
	if err := (deploymentHistory{}).record(release); err != nil {
		t.Fatal(err)
	}
	const docker = `#!/bin/sh
set -eu
case "$1" in
  info) echo prod;;
  compose)
    case "$*" in *"--file - --file production.yml "*) ;; *) exit 11;; esac
    read -r line
    test "$line" = 'services: {staff: {image: admin}}'
    ;;
  ps) echo '{"Project":"shop-prod","Service":"staff","State":"running","ID":"` + fixtureContainerID + `"}';;
  exec) test "$*" = "exec -i ` + fixtureContainerID + ` /admin about"; read -r input; echo "$input";;
  *) exit 12;;
esac`
	for path, data := range map[string]string{
		"docker":                docker,
		"deploy/production.yml": deploymentHeader + deploymentFixture,
		"compose.yml":           "services: {api: {image: next}}\n",
	} {
		if err := os.WriteFile(path, []byte(data), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"ps", "staff"}, {"logs", "staff"}, {"admin", "about"}} {
		cmd, handled, err := Dispatch(append([]string{"use", "production"}, args...), io.Discard)
		if err != nil || !handled || cmd == nil {
			t.Fatalf("%v: handled=%v, cmd=%v, error=%v", args, handled, cmd, err)
		}
		if args[0] == "admin" {
			if cmd.Stdin != nil {
				t.Fatal("Compose consumed the App's input")
			}
			cmd.Stdin = strings.NewReader("user input\n")
		}
		if out, err := cmd.Output(); err != nil || args[0] == "admin" && string(out) != "user input\n" {
			t.Errorf("%v: output=%q, error=%v", args, out, err)
		}
	}
}

// TestSavedInspectionDuringEdits keeps a healthy deployment observable while
// the operator replaces production settings or edits a Compose override.
func TestSavedInspectionDuringEdits(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	root := t.TempDir()
	t.Chdir(root)
	t.Setenv("PATH", root)
	t.Setenv("DOCKER_HOST", "tcp://unrelated")
	for _, dir := range []string{deploymentDir, filepath.Dir(releaseHistoryPath)} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	const docker = `#!/bin/sh
set -eu
test -z "${DOCKER_HOST:-}"
test "$1 $2" = "--host ssh://deploy@host"
shift 2
case "$*" in
  "info --format {{.ID}}") echo prod;;
  "ps -a --filter label=com.docker.compose.project=shop "*"--no-trunc --filter label=com.docker.compose.service=app")
    echo '{"Project":"shop","Service":"app","State":"running","ID":"` + fixtureContainerID + `"}';;
  *) exit 11;;
esac`
	write := func(path, data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0700); err != nil {
			t.Fatal(err)
		}
	}
	write("docker", docker)
	write(deploymentDir+"/.env", "DB_HOST=db\n")
	write(deploymentDir+"/compose.override.yaml", "services: {}\n")
	stack := newDeploymentStack("shop")
	stack.Apps["app"] = map[string]string{"service": "app", "binary": "/app"}
	stack.Migrations = []string{"migrate_app"}
	if err := stack.bindSource("deploy@host"); err != nil {
		t.Fatal(err)
	}
	inputs, err := releaseInputs()
	if err != nil {
		t.Fatal(err)
	}
	release := deploymentRelease{Project: "shop", Daemon: "prod", Inputs: inputs, Manifest: deploymentHeader + "DB_HOST: " + compose.FileValue("DB_HOST")}
	if err := (deploymentHistory{}).record(release); err != nil {
		t.Fatal(err)
	}
	cmd, handled, err := Dispatch([]string{"use", "production", "ps"}, io.Discard)
	if err != nil || !handled || cmd == nil {
		t.Fatalf("ps: handled=%v, cmd=%v, error=%v", handled, cmd, err)
	}
	if cmd.Stdin == nil || !strings.Contains(strings.Join(cmd.Args, " "), "--file - --file "+deploymentDir+"/compose.override.yaml") {
		t.Fatalf("matching inputs lost Compose service validation: %v", cmd.Args)
	}
	check := func() {
		t.Helper()
		for _, args := range [][]string{{"ps", "--all"}, {"logs", "companion"}, {"about"}} {
			cmd, handled, err := Dispatch(append([]string{"use", "production"}, args...), io.Discard)
			if err != nil || !handled || cmd == nil {
				t.Fatalf("%v: handled=%v, cmd=%v, error=%v", args, handled, cmd, err)
			}
			want := "compose --project-name shop --env-file /dev/null " + strings.Join(args, " ")
			if args[0] == "about" {
				want = "exec -i " + fixtureContainerID + " /app about"
			}
			if cmd.Stdin != nil || strings.Join(cmd.Args[1:], " ") != "--host ssh://deploy@host "+want {
				t.Errorf("%v read local configuration: %v", args, cmd.Args)
			}
		}
	}
	write(deploymentDir+"/compose.override.yaml", "services: [")
	check()
	if err := os.Remove(deploymentDir + "/compose.override.yaml"); err != nil {
		t.Fatal(err)
	}
	check()
	write(deploymentDir+"/compose.override.yaml", "services: {}\n")
	if err := os.Remove(deploymentDir + "/.env"); err != nil {
		t.Fatal(err)
	}
	check()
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
	cmd, _, err := Dispatch([]string{"use", "prod", "deploy"}, io.Discard)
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
	d := selectedDeployment{saved: true}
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

// TestSavedAppSnapshot keeps writes on the saved release while allowing inspection of a newer one.
func TestSavedAppSnapshot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	root := t.TempDir()
	t.Chdir(root)
	t.Setenv("PATH", root)
	t.Setenv("DOCKER_CONTEXT", "fixture")
	if err := os.Mkdir("deploy", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("deploy/production.yml", []byte(deploymentHeader+deploymentFixture), 0600); err != nil {
		t.Fatal(err)
	}
	const docker = `#!/bin/sh
case "$1" in
  info) echo lab ;;
  ps)
    printf '%s\n' "$*" >>queries
    printf '{"project":"shop-prod","service":"api","state":"running","id":"` + fixtureContainerID + `","build":"%s"}\n' "$BUILD"
    printf '{"project":"shop-prod","service":"staff","state":"running","build":"%s"}\n' "$STAFF"
    ;;
  *) exit 1 ;;
esac`
	if err := os.WriteFile("docker", []byte(docker), 0700); err != nil {
		t.Fatal(err)
	}
	write := []string{"use", "production", "migrate"}
	if cmd, _, err := Dispatch(write, io.Discard); cmd != nil || err == nil || !strings.Contains(err.Error(), "no matching release") {
		t.Fatalf("write without a release: %v, %v", cmd, err)
	}
	build := strings.Repeat("b", 64)
	if err := os.MkdirAll(filepath.Dir(releaseHistoryPath), 0700); err != nil {
		t.Fatal(err)
	}
	release := deploymentRelease{Project: "shop-prod", Daemon: "lab", Apps: []string{"api", "staff"}, ID: buildSetID(map[string]string{"api": build, "staff": build})}
	if err := (deploymentHistory{}).record(release); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BUILD", build)
	t.Setenv("STAFF", strings.Repeat("c", 64))
	if cmd, _, err := Dispatch(write, io.Discard); cmd != nil || err == nil || !strings.Contains(err.Error(), "host is running") {
		t.Fatalf("stale write: %v, %v", cmd, err)
	}
	if cmd, _, err := Dispatch([]string{"use", "production", "about"}, io.Discard); err != nil || cmd == nil {
		t.Fatalf("inspect newer release: %v, %v", cmd, err)
	}
	t.Setenv("STAFF", build)
	cmd, _, err := Dispatch(write, io.Discard)
	if err != nil || cmd == nil || !reflect.DeepEqual(cmd.Args[1:], []string{"exec", "-i", fixtureContainerID, "/app", "migrate"}) {
		t.Fatalf("write to current release: %v, %v", cmd, err)
	}
	queries, err := os.ReadFile("queries")
	if err != nil || strings.Count(string(queries), "--no-trunc") != 3 || strings.Count(string(queries), "--filter label=com.docker.compose.service=") != 1 {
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
	for _, selection := range [][]string{nil, {"use", "production"}} {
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
 *"ps --all --quiet migrate_app") [ "$MODE" != missingID ] || exit 1; echo container ;;
 "wait container") [ "$MODE" != wait ] || exit 1; if [ "$MODE" = migrate ]; then echo 23; else echo 0; fi ;;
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
		{"wait", "api migrate_app", "wait for migration"},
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

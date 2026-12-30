package deploy

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"goforj.dev/internal/compose"
	"goforj.dev/internal/deploy/hoststate"
	"goforj.dev/internal/deploy/targets"
)

// fakeHost serves one host record through the Docker CLI protocol, so command
// tests exercise the same destination checks and host lock as a fresh clone.
func fakeHost(t *testing.T, extra string) *hostDeployment {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("PATH", dir)
	t.Setenv("FORJ_CONFIG_DIR", filepath.Join(dir, "user"))
	t.Setenv("CI", "")
	t.Setenv("DOCKER_CONTEXT", "")
	t.Setenv("DOCKER_HOST", "")
	t.Setenv("FORJ_FAKE_DAEMON", "prod")
	t.Setenv("FORJ_FAKE_DIR", dir)
	t.Setenv("FORJ_FAKE_SAVE_FAIL", "")
	script := `#!/bin/sh
set -eu
cd "${0%/*}"
printf '%s\n' "$*" >>docker.log
if [ "$1" = "--context" ]; then test "$2" = fixture;shift 2;fi
if [ "$1" = "--host" ]; then test "$2" = ssh://ops@fixture;shift 2;fi
case "$1 $2" in
"context show") echo fixture; exit 0;;
"info --format") case "$3" in *Architecture*) echo "x86_64 $FORJ_FAKE_DAEMON";; *) echo "$FORJ_FAKE_DAEMON";; esac; exit 0;;
"volume ls") case "$*" in *dev.goforj.deploy.state*) echo 'forj-deploy-state-shop-production|1|shop-production';exit 0;; esac;;
"volume create") test ! -e owner; echo "${4#*=}" >owner;exit 0;;
"volume inspect") /bin/cat owner;exit 0;;
"volume rm") /bin/rm owner;exit 0;;
"run --rm") case "$*" in *state.json*) printf 'present\n';/bin/cat host.state;; *'dd iflag=fullblock'*) while IFS= read -r digest; do printf '%s 3\napp' "$digest"; done;; esac;exit 0;;
"create --pull=missing") echo 'BBBB';exit 0;;
"start --attach") test -f owner;test "$FORJ_FAKE_SAVE_FAIL" != 1;/bin/cat >host.state;exit 0;;
"rm --force") exit 0;;
esac
case "$1 $2" in
` + extra + `
"ps -a") echo '{"project":"shop-production","id":"BBBB","service":"app","state":"running","status":"Up 1 minute (healthy)","build":"AAAA"}';;
"ps -aq"|"volume ls"|"ps --no-trunc") ;;
"compose --project-name") echo "$*" >>changes;;
*) exit 72;;
esac
`
	build := strings.Repeat("a", 64)
	script = strings.ReplaceAll(strings.ReplaceAll(script, "AAAA", build), "BBBB", strings.Repeat("b", 64))
	for path, body := range map[string]string{"docker": script, ".goforj.yml": "project_name: shop\nmodule_name: example.com/shop\n", "deploy.yaml": "targets:\n  production:\n    context: fixture\n"} {
		if err := os.WriteFile(path, []byte(body), 0700); err != nil {
			t.Fatal(err)
		}
	}
	d := destination{name: "production", project: "shop-production", module: "example.com/shop", shared: targets.Target{Context: "fixture"}, configured: true}
	image := fmt.Sprintf("image-%x", sha256.Sum256([]byte("FROM scratch\napp")))
	a := artifact{Binary: fmt.Sprintf("%x", sha256.Sum256([]byte("app"))), Dockerfile: "FROM scratch\n"}
	env := []byte("APP_KEY=fixture\n")
	active := deploymentRelease{ID: buildSetID(map[string]string{"app": build}), Daemon: "prod", Project: d.project, Apps: []string{"app"}, Ingress: "loopback", Generation: "fixture",
		Inputs:   fmt.Sprintf("%x", sha256.Sum256(fmt.Appendf(nil, ".env:%d:%s", len(env), env))),
		Manifest: deploymentHeader + "name: shop-production\nservices:\n  app:\n    build: ./" + image + "\n    labels:\n      dev.goforj.build: " + build + "\n",
		Binding:  compose.GeneratedHeader + "project: shop-production\nfiles: [compose.yaml]\nenv_file: .env\napps:\n  app:\n    service: app\n    binary: /app\n",
	}
	h := &hostDeployment{destination: d, engine: deploymentEngine{id: "prod", arch: "amd64"}, store: hoststate.Store{Project: d.project},
		record: hostRecord{Version: 1, Project: d.project, Target: d.name, Module: d.module, Daemon: "prod", Environment: env, Artifacts: map[string]artifact{image: a}, History: deploymentHistory{Active: active}}}
	writeFakeHost(t, h)
	return h
}

// writeFakeHost models an atomic update by a second operator.
func writeFakeHost(t *testing.T, h *hostDeployment) {
	t.Helper()
	data, err := json.Marshal(h.record)
	if err != nil {
		t.Fatal(err)
	}
	h.snapshot = sha256.Sum256(data)
	response := fmt.Appendf(nil, "%d %x\n", len(data), h.snapshot)
	if err := os.WriteFile(filepath.Join(os.Getenv("FORJ_FAKE_DIR"), "host.state"), append(response, data...), 0600); err != nil {
		t.Fatal(err)
	}
}

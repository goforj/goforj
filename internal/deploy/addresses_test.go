package deploy

import (
	"encoding/json"
	"os"
	"runtime"
	"strings"
	"testing"

	"goforj.dev/internal/testkit"
)

// TestDeploymentAddresses covers multi-App discovery with one remote query despite local Compose settings.
func TestDeploymentAddresses(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("PATH", dir)
	t.Setenv("COMPOSE_PROJECT_NAME", "dev")
	t.Setenv("DOCKER_CONTEXT", "dev")
	if err := os.MkdirAll(deploymentDir, 0700); err != nil {
		t.Fatal(err)
	}
	const script = `#!/bin/sh
echo called >> calls
test "$*" = "--host ssh://remote compose --project-name shop ps --format json" || exit 2
test -z "$COMPOSE_PROJECT_NAME$DOCKER_CONTEXT" || exit 3
case "$MODE" in
bad) echo broken; exit 0;;
fail) exit 4;;
database) test "$ADMIN_DB_HOST" = production-db || exit 5;;
esac
echo warning >&2
echo '{"Project":"other","Service":"app","State":"running","Publishers":[{"URL":"wrong","Protocol":"tcp","PublishedPort":1,"TargetPort":3000}]}'
echo '{"Project":"shop","Service":"admin","State":"exited"}'
echo '{"Project":"shop","Service":"unknown","State":"running"}'
echo '{"Project":"shop","Service":"app","ID":"web-id","State":"running","Publishers":[{"Protocol":"udp","PublishedPort":2,"TargetPort":3000},{"Protocol":"tcp","TargetPort":3333,"PublishedPort":3},{"Protocol":"tcp","TargetPort":3000,"PublishedPort":41000,"URL":"127.0.0.1"}]}'
echo '{"Project":"shop","Service":"admin","State":"running","Publishers":[{"Protocol":"tcp","TargetPort":3001,"PublishedPort":41001,"URL":"::1"}]}'
`
	if err := os.WriteFile("docker", []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	s := newDeploymentStack("shop")
	args := []string{"--host", "ssh://remote"}
	if _, _, err := s.addresses(t.Context(), args); err != nil {
		t.Fatal(err)
	}
	s.HTTPApps = []string{"app", "admin"}
	for name, port := range map[string]string{"app": "3000", "admin": "3001"} {
		s.Services[name] = map[string]any{"environment": map[string]string{"API_HTTP_PORT": port}}
	}
	s.Ingress = "external"
	if _, _, err := s.addresses(t.Context(), args); err != nil {
		t.Fatal(err)
	}
	s.Ingress = "loopback"
	t.Setenv("MODE", "ready")
	got, web, err := s.addresses(t.Context(), args)
	if err != nil || len(web) != 1 || web[0] != "web-id" || len(got) != 2 || got["app"] != "127.0.0.1:41000" || got["admin"] != "[::1]:41001" {
		t.Fatalf("%+v %v", got, err)
	}
	if calls, err := os.ReadFile(deploymentDir + "/calls"); err != nil || string(calls) != "called\n" {
		t.Fatalf("%s %v", calls, err)
	}
	t.Run("next steps", func(t *testing.T) {
		for _, name := range s.HTTPApps {
			s.Apps[name] = map[string]string{"service": name}
			s.Roles[name] = deploymentAppReport{Roles: []string{"http"}}
		}
		plan := &deploymentPlan{deploymentStack: &s, apps: s.HTTPApps}
		host := &hostDeployment{engine: deploymentEngine{args: args}, destination: destination{configured: true}}
		report := func(cmd Cmd) string {
			t.Helper()
			cmd.Target = "stage-east"
			return testkit.CaptureStdout(t, func() {
				if err := cmd.report(t.Context(), plan, host); err != nil {
					t.Fatal(err)
				}
			})
		}
		const next = "Select   forj use stage-east\nStatus   forj deploy:status --target stage-east\n"
		if got := report(Cmd{}); !strings.HasSuffix(got, next) || strings.Contains(got, "ssh ") {
			t.Fatalf("local report: %s", got)
		}
		remote := report(Cmd{Host: "remote"})
		var data deploymentReport
		raw := report(Cmd{Host: "remote", JSON: true})
		if err := json.Unmarshal([]byte(raw), &data); err != nil || data.Target != "stage-east" || !strings.Contains(data.Tunnel, "ExitOnForwardFailure=yes") {
			t.Fatalf("JSON report: %s (%v)", raw, err)
		}
		if !strings.HasSuffix(remote, next) || !strings.Contains(remote, "another terminal\n  "+data.Tunnel+"\n") {
			t.Fatalf("remote report: %s", remote)
		}
		host.selected.Name = "stage-east"
		if got := report(Cmd{}); strings.Contains(got, "Select") || !strings.HasSuffix(got, "Status   forj deploy:status\n") {
			t.Fatalf("already selected: %s", got)
		}
		host.selected.Name, host.configured = "", false
		if got := report(Cmd{}); strings.Contains(got, "Select") || !strings.Contains(got, "Add targets.stage-east to deploy.yaml") {
			t.Fatalf("unsaved target: %s", got)
		}
	})
	for mode, want := range map[string]string{"bad": "read published ports", "fail": "list published ports"} {
		t.Setenv("MODE", mode)
		if _, _, err := s.addresses(t.Context(), args); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%s: %v", mode, err)
		}
	}
	s.Migrations = []string{"migrate_admin"}
	t.Setenv("MODE", "database")
	t.Setenv("ADMIN_DB_HOST", "workstation")
	if _, _, err := s.addresses(t.Context(), args); !os.IsNotExist(err) {
		t.Fatalf("missing manifest: %v", err)
	}
	if err := os.WriteFile(deploymentDir+"/compose.yaml", []byte(deploymentHeader+"DB_HOST: ${ADMIN_DB_HOST:?missing ADMIN_DB_HOST}"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(deploymentDir+"/.env", []byte("DB_SERVER=production-db\nADMIN_DB_HOST=${DB_SERVER}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DB_SERVER", "workstation-db")
	if _, _, err := s.addresses(t.Context(), args); err != nil {
		t.Fatal(err)
	}
}

package forj

import (
	"os"
	"runtime"
	"strings"
	"testing"
)

// TestDeploymentHistory preserves an actual rollback target when the same revision is redeployed.
func TestDeploymentHistory(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.MkdirAll("_data/forj", 0700); err != nil {
		t.Fatal(err)
	}
	cmd := DeployRollbackCmd{}
	if err := os.WriteFile(".goforj.yml", nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Run(t.Context()); err == nil || !strings.Contains(err.Error(), "no compatible") {
		t.Fatalf("empty history: %v", err)
	}
	first := deploymentRelease{Project: "shop", Daemon: "daemon", Manifest: deploymentHeader + "first", Binding: deploymentHeader + "binding", Apps: []string{"app"}}
	second := first
	second.Manifest = deploymentHeader + "second"
	for _, next := range []deploymentRelease{first, second, second} {
		h, err := readDeploymentHistory()
		if err != nil {
			t.Fatal(err)
		}
		if err := h.record(next); err != nil {
			t.Fatal(err)
		}
	}
	h, err := readDeploymentHistory()
	if err != nil || h.Previous.Manifest != first.Manifest || !h.Active.compatible(h.Previous) {
		t.Fatalf("unexpected history: %v", err)
	}
	for _, change := range []func(*deploymentRelease){
		func(r *deploymentRelease) { r.Daemon = "other" },
		func(r *deploymentRelease) { r.Migrates = true },
		func(r *deploymentRelease) { r.Project = "other" },
		func(r *deploymentRelease) { r.Domain = "other.example" },
		func(r *deploymentRelease) { r.Inputs = "updated" },
		func(r *deploymentRelease) { r.Apps = []string{"other"} },
		func(r *deploymentRelease) { r.Manifest = "user-defined" },
		func(r *deploymentRelease) { r.Binding = "user-defined" },
	} {
		candidate := first
		change(&candidate)
		if candidate.compatible(second) {
			t.Fatal("accepted incompatible rollback")
		}
	}
	if err := os.WriteFile(releaseHistoryPath, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readDeploymentHistory(); err == nil {
		t.Fatal("accepted corrupt release history")
	}
}

// TestDeploymentReleaseInputs ensures rollback state excludes raw production values.
func TestDeploymentReleaseInputs(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.MkdirAll(deploymentDir, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := releaseInputs(); err == nil {
		t.Fatal("accepted missing .env")
	}
	stack := newDeploymentStack("shop")
	stack.Services["migrate_app"] = map[string]any{}
	if err := stack.publish(deploymentDir); err != nil {
		t.Fatal(err)
	}
	first, err := stack.release("daemon")
	if err != nil || !first.Migrates {
		t.Fatalf("migration missing: %v", err)
	}
	if err := os.WriteFile(deploymentDir+"/compose.override.yaml", []byte("services: {}"), 0600); err != nil {
		t.Fatal(err)
	}
	if value, err := releaseInputs(); err != nil || value == first.Inputs {
		t.Fatalf("missed updated override: %v", err)
	}
}

// TestDeploymentRollbackRoute ensures only the main service can be restored behind managed HTTPS.
func TestDeploymentRollbackRoute(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell fixture")
	}
	root := t.TempDir()
	t.Chdir(root)
	t.Setenv("PATH", root)
	target := deploymentTarget{Project: "shop"}
	if err := target.verifyRollbackRoute(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	target.Domain = "shop.example.com"
	const docker = `#!/bin/sh
case "$*" in
"exec forj-ingress ingress list")
  if [ "$ROUTE" = error ]; then exit 1; fi
  echo "$ROUTE";;
"inspect "*forj-proxy) echo "$OWNER";;
*) exit 2;;
esac`
	if err := os.WriteFile("docker", []byte(docker), 0700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ route, owner, want string }{
		{`[{"project":"shop","domain":"shop.example.com","upstream":"shop-web:3000"}]`, "", ""},
		{`[{"project":"shop","domain":"shop.example.com","upstream":"shop-handoff:3000"}]`, "", "run forj deploy"},
		{"[]", "", "run forj deploy"},
		{"error", "v1", ""},
		{"error", "", "cannot verify"},
	} {
		t.Setenv("ROUTE", tc.route)
		t.Setenv("OWNER", tc.owner)
		err := target.verifyRollbackRoute(t.Context(), nil)
		if (err != nil) != (tc.want != "") || err != nil && !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("route %s, owner %q: %v", tc.route, tc.owner, err)
		}
	}
}

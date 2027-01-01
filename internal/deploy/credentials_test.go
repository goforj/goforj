package deploy

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// offlineFixture renders through the same environment and volume code as deploy:render.
func offlineFixture(t *testing.T, components, env string) *deploymentPlan {
	t.Helper()
	writePreviewFixture(t, components)
	if err := os.MkdirAll(deploymentDir, 0700); err != nil {
		t.Fatal(err)
	}
	if env != "" {
		if err := os.WriteFile(deploymentDir+"/.env", []byte(env), 0600); err != nil {
			t.Fatal(err)
		}
	}
	plan, err := planDeployment()
	if err != nil {
		t.Fatal(err)
	}
	plan.offline = true
	if err := plan.render(); err != nil {
		t.Fatal(err)
	}
	again, err := planDeployment()
	if err != nil {
		t.Fatal(err)
	}
	return again
}

// TestOfflineEnvironment follows a fresh render through repeated renders, edits and restoration.
func TestOfflineEnvironment(t *testing.T) {
	p := offlineFixture(t, "cli, web_api, database_sqlite", "")
	read := func(name string) []byte {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(deploymentDir, name))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	file := read(".env")
	manifest := read("compose.yaml")
	id := p.volumeIDs["all"]
	if id == "" || !bytes.Contains(file, []byte(offlineMarker+" all "+id)) || !bytes.Contains(manifest, []byte(volumeOwnerLabel+": "+id)) ||
		bytes.Contains(read(".env.example"), []byte(id)) || bytes.Contains(read("forj.deploy.yml"), []byte(id)) {
		t.Fatal("missing ownership check or public example included the identifier")
	}
	var saved struct{ Volumes map[string]deploymentVolume }
	if err := yaml.Unmarshal(manifest, &saved); err != nil {
		t.Fatal(err)
	}
	if len(saved.Volumes) != len(p.Volumes) {
		t.Fatal("missing volume")
	}
	for name, v := range saved.Volumes {
		if v.Labels[volumeOwnerLabel] != id {
			t.Fatalf("missing %s label", name)
		}
	}
	p.offline = true
	if err := p.render(); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(file, read(".env")) || !bytes.Equal(manifest, read("compose.yaml")) {
		t.Fatal("repeat render changed keys or volume labels")
	}
	if err := os.WriteFile(deploymentDir+"/.env", append(file, []byte("APP_DEBUG=false\n")...), 0600); err != nil {
		t.Fatal(err)
	}
	modified, err := planDeployment()
	if err != nil || modified.checkVolumeCredentials("app-data", "") == nil {
		t.Fatalf("an unrelated edit disabled the check: %v", err)
	}
	if err := os.WriteFile(deploymentDir+"/.env", []byte("APP_KEY=original\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := p.render(); err == nil || !strings.Contains(err.Error(), "changed during the build") {
		t.Fatalf("ignored concurrent restore: %v", err)
	}
	restored, err := planDeployment()
	if err != nil || restored.checkVolumeCredentials("app-data", "") != nil {
		t.Fatalf("failed after restoring original settings: %v", err)
	}
	if err := restored.render(); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(read("compose.yaml"), []byte(volumeOwnerLabel)) {
		t.Fatal("kept the offline label after restoring the original settings")
	}
}

// TestOfflineNewDatabase scopes an added password to the database that will consume it.
func TestOfflineNewDatabase(t *testing.T) {
	p := offlineFixture(t, "cli, web_api, database_postgres, docker", "APP_KEY=original\n")
	id := p.volumeID("database_app")
	if id == "" || p.volumeID("app-data") != "" || p.checkVolumeCredentials("app-data", "") != nil ||
		p.checkVolumeCredentials("database_app", id) != nil || p.checkVolumeCredentials("database_app", "") == nil {
		t.Fatal("offline database identity did not protect the right volumes")
	}
	if err := p.render(); err != nil {
		t.Fatal(err)
	}
	if err := p.prepareOfflineCredentials(deploymentDir); err != nil {
		t.Fatal(err)
	}
	p.newPasswordKeys = map[string]string{"database_app": "FORJ_APP_APP_DB_PASSWORD"}
	if err := p.prepareOfflineCredentials(deploymentDir); err == nil || !strings.Contains(err.Error(), "Restore FORJ_APP_APP_DB_PASSWORD") {
		t.Fatalf("replaced missing password for marked database: %v", err)
	}
}

// TestOfflineVolumeMarkers rejects damaged provenance without echoing environment values.
func TestOfflineVolumeMarkers(t *testing.T) {
	p := offlineFixture(t, "cli,web_api", "")
	path := deploymentDir + "/.env"
	for _, value := range []string{"", "all bad", "wrong " + p.volumeIDs["all"], "all " + p.volumeIDs["all"] + "\n" + offlineMarker + " all " + p.volumeIDs["all"]} {
		if err := os.WriteFile(path, []byte("APP_KEY=private-value\n"+offlineMarker+" "+value+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := planDeployment(); err == nil || !strings.Contains(err.Error(), "volume marker") || strings.Contains(err.Error(), "private-value") {
			t.Fatalf("unsafe error: %v", err)
		}
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := readVolumeIDs(deploymentDir); !os.IsNotExist(err) {
		t.Fatalf("missing file: %v", err)
	}
}

// TestOfflineHostChecks exercises a repeat deployment and the restored-volume fallback in both CLI contexts.
func TestOfflineHostChecks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	plan := offlineFixture(t, "cli,web_api,database_sqlite", "")
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	const docker = `#!/bin/sh
case "$1 $2 $3" in
"volume ls --format") printf '%s' "$LABELED";;
"volume ls --filter") printf '%s' "$NAMES";;
*) exit 7;;
esac`
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(docker), 0700); err != nil {
		t.Fatal(err)
	}
	name := plan.Name + "_app-data"
	for _, tc := range []struct {
		name, labels, names string
		refuse              bool
	}{
		{"empty", "", "", false},
		{"restored", "", name, true},
		{"restored with original identifier", "", name + "|" + plan.volumeID("app-data"), false},
		{"restored with different identifier", "", name + "|other", true},
		{"old", name + " app-data|", name, true},
		{"other", name + " app-data|other", name, true},
		{"same", name + " app-data|" + plan.volumeID("app-data"), name, false},
		{"mixed", name + " app-data|" + plan.volumeID("app-data"), name + "\n" + plan.Name + "_invoices-data", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("LABELED", tc.labels)
			t.Setenv("NAMES", tc.names)
			for _, err := range []error{plan.checkExistingVolumes(t.Context(), nil), checkBundleVolumes(t.Context(), nil, plan.Name, deploymentDir, "")} {
				if (err != nil) != tc.refuse || err != nil && !strings.Contains(err.Error(), "Restore deploy/production/.env") {
					t.Fatalf("volume check: %v", err)
				}
			}
		})
	}
	for _, tc := range []struct{ manifest, want string }{{"volumes: {app-data: {}}", "labels differ"}, {"volumes: [", "read bundle volumes"}} {
		if err := os.WriteFile(deploymentDir+"/compose.yaml", []byte(tc.manifest), 0600); err != nil {
			t.Fatal(err)
		}
		if err := checkBundleVolumes(t.Context(), nil, plan.Name, deploymentDir, ""); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("unexpected manifest outcome: %v", err)
		}
	}
	if err := os.Remove(deploymentDir + "/compose.yaml"); err != nil {
		t.Fatal(err)
	}
	if err := checkBundleVolumes(t.Context(), nil, plan.Name, deploymentDir, ""); !os.IsNotExist(err) {
		t.Fatalf("missing manifest: %v", err)
	}
}

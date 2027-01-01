package deploy

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestDatabaseVolumeCompatibility exercises source and portable deployments with original passwords.
func TestDatabaseVolumeCompatibility(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("PATH", dir)
	const docker = `#!/bin/sh
test "$1 $2" = "--host ssh://deploy@example.test" || exit 9
shift 2
case "$1 $2 $3" in
"volume ls --format") printf '%s' "$LABELED";;
"volume ls --filter") printf '%s' "$NAMES";;
"run --rm --network")
  test "$4 $5 $6 $7 $8 $9" = "none --read-only --mount type=volume,source=shop-production_database_app,target=/data,readonly,volume-nocopy --entrypoint /bin/sh" || exit 8
  case "${10}" in postgres:*|mariadb:*) ;; *) exit 9;; esac
  test "$PROBE" != fail || exit 7
  printf '%s' "$PROBE";;
*) exit 7;;
esac`
	for name, value := range map[string]string{"docker": docker, ".env": "FORJ_APP_APP_DB_PASSWORD=original\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name, wanted, probe, wantErr string
		restored, absent             bool
	}{
		{name: "repeat postgres", wanted: "postgres", probe: "postgres"},
		{name: "repeat MariaDB", wanted: "mariadb", probe: "mysql"},
		{name: "postgres after down", wanted: "mysql", probe: "postgres", wantErr: "cannot be started with mysql"},
		{name: "restored mysql", wanted: "postgres", probe: "mysql", restored: true, wantErr: "cannot be started with postgres"},
		{name: "unused empty volume", wanted: "postgres"},
		{name: "no volume", wanted: "mysql", probe: "fail", absent: true},
		{name: "unknown data", wanted: "postgres", probe: "unknown", wantErr: "unrecognized or mixed"},
		{name: "mixed data", wanted: "mysql", probe: "postgres\nmysql", wantErr: "unrecognized or mixed"},
		{name: "probe failed", wanted: "mysql", probe: "fail", wantErr: "Check image access"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stack := newDeploymentStack("shop-production")
			stack.Volumes["database_app"] = deploymentVolume{}
			stack.Services["database_app"] = map[string]any{"image": "mirror.example.test/" + tc.wanted + ":latest@sha256:123"}
			plan := deploymentPlan{deploymentStack: &stack}
			data, err := yaml.Marshal(stack)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile("compose.yaml", data, 0600); err != nil {
				t.Fatal(err)
			}
			name := stack.Name + "_database_app"
			labeled, names := name+" database_app|", name+"|"
			if tc.restored || tc.absent {
				labeled = ""
			}
			if tc.absent {
				names = ""
			}
			t.Setenv("LABELED", labeled)
			t.Setenv("NAMES", names)
			t.Setenv("PROBE", tc.probe)
			args := []string{"--host", "ssh://deploy@example.test"}
			for _, err := range []error{plan.checkExistingVolumes(t.Context(), args), checkBundleVolumes(t.Context(), args, stack.Name, ".", "")} {
				if (err != nil) != (tc.wantErr != "") || err != nil && !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("want %q, got %v", tc.wantErr, err)
				}
			}
			// A portable render for a different host must never replace the saved release's checks.
			if err := os.Remove("compose.yaml"); err != nil {
				t.Fatal(err)
			}
			err = checkBundleVolumes(t.Context(), args, stack.Name, ".", string(data))
			if (err != nil) != (tc.wantErr != "") || err != nil && !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("saved manifest: want %q, got %v", tc.wantErr, err)
			}
		})
	}
}

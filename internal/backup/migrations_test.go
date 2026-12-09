package backup

import (
	"os"
	"path/filepath"
	"testing"
)

// TestTypedBackupIdentitySurvivesStreamRelocation covers converted seeds and stream relocation.
func TestTypedBackupIdentitySurvivesStreamRelocation(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "migrations")
	if err := os.MkdirAll(filepath.Join(dir, "analytics"), 0755); err != nil {
		t.Fatal(err)
	}
	id := "2026_04_09_000002_auth_sessions"
	for _, path := range []string{id + ".go", id + "_test.go", "helper.go", "migration_catalog_gen.go", "analytics/2026_01_01_000001_metrics.go"} {
		if err := os.WriteFile(filepath.Join(dir, path), nil, 0644); err != nil {
			t.Fatal(err)
		}
	}
	want := MigrationFingerprint([]string{id, "analytics/2026_01_01_000001_metrics"})
	for _, expanded := range []bool{false, true} {
		if expanded {
			if err := os.MkdirAll(filepath.Join(dir, "app", "default"), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(filepath.Join(dir, "analytics"), filepath.Join(dir, "app", "analytics")); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(filepath.Join(dir, id+".go"), filepath.Join(dir, "app", "default", id+".go")); err != nil {
				t.Fatal(err)
			}
		}
		got, err := ProjectMigrationFingerprint(root)
		if err != nil || got != want {
			t.Fatal(got, err)
		}
	}
}

package resourceenv

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"goforj.dev/project"
)

// TestReadProjectEnvironmentAppliesOwnerPrecedence verifies concrete project values override checked-in defaults without consulting the process environment.
func TestReadProjectEnvironmentAppliesOwnerPrecedence(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".env.example"), []byte("DB_DRIVER=sqlite\nAPP_KEY=example-secret\n"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, ".env"), []byte("DB_DRIVER=mysql\nAPP_KEY=owner-secret\n"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	values, err := ReadProjectEnvironment(root)
	if err != nil {
		t.Fatalf("ReadProjectEnvironment() error = %v", err)
	}
	if want := map[string]string{"DB_DRIVER": "mysql", "APP_KEY": "owner-secret"}; !maps.Equal(values, want) {
		t.Fatalf("ReadProjectEnvironment() = %#v, want %#v", values, want)
	}
}

// TestReadProjectEnvironmentHandlesMissingLayers verifies a new or partially initialized checkout remains readable.
func TestReadProjectEnvironmentHandlesMissingLayers(t *testing.T) {
	t.Parallel()
	values, err := ReadProjectEnvironment(t.TempDir())
	if err != nil {
		t.Fatalf("ReadProjectEnvironment() error = %v", err)
	}
	if len(values) != 0 {
		t.Fatalf("ReadProjectEnvironment() = %#v, want empty map", values)
	}
}

// TestReadProjectEnvironmentRejectsMalformedOwnerSource verifies malformed dotenv content cannot be interpreted as topology.
func TestReadProjectEnvironmentRejectsMalformedOwnerSource(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".env"), []byte("BROKEN=\"unterminated\n"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	if _, err := ReadProjectEnvironment(root); err == nil || !strings.Contains(err.Error(), ".env") || strings.Contains(err.Error(), "unterminated") {
		t.Fatalf("expected a file-specific error without the assignment: %v", err)
	}
}

// TestProjectEnvironmentSnapshot ensures an editor save cannot change the driver
// inventory after the service planner has already read the same inputs.
func TestProjectEnvironmentSnapshot(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	example := filepath.Join(root, ".env.example")
	owner := filepath.Join(root, ".env")
	if err := os.WriteFile(example, []byte("DB_DRIVER=sqlite"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(owner, []byte("DB_DRIVER=postgres\nPROFILE=redis\nCOMPOSE_PROFILES=${PROFILE}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	snapshot, err := ReadProjectEnvironment(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(owner, []byte("DB_DRIVER=mysql\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if snapshot["DB_DRIVER"] != "postgres" {
		t.Fatalf("effective driver changed after capture: %v", snapshot)
	}
	if mode, ok := snapshot.ServiceIntent().Mode(project.ServiceRedis); !ok || mode != project.LocalServiceModeLocal {
		t.Fatalf("expanded profile missing from snapshot: %q", mode)
	}
	if fresh, err := ReadProjectEnvironment(root); err != nil || fresh["DB_DRIVER"] != "mysql" {
		t.Fatalf("subsequent read missed the change: %v, %v", fresh, err)
	}
}

// TestDotenvLayerReadError keeps missing files optional but unreadable input visible.
func TestDotenvLayerReadError(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, ".env"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadProjectEnvironment(root); err == nil {
		t.Fatal("accepted an unreadable owner file")
	}
}

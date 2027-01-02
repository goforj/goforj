package ormtool

import (
	"os"
	"path/filepath"
	"testing"
)

// TestSessionCleanup verifies a nested CLI restores its parent and removes only its own checks.
func TestSessionCleanup(t *testing.T) {
	t.Setenv(SessionEnv, "parent")
	done, err := StartSession()
	if err != nil {
		t.Fatal(err)
	}
	dir := os.Getenv(SessionEnv)
	done()
	if os.Getenv(SessionEnv) != "parent" {
		t.Fatal("lost parent session")
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("left %s: %v", dir, err)
	}
}

// TestForProject matches both maker and dev binaries to the package owning the models.
func TestForProject(t *testing.T) {
	for _, tc := range []struct{ name, requirement, want string }{
		{"legacy", "goforj.dev/orm v0.14.1", "goforj.dev/orm/cmd/ormgen@v0.7.0"},
		{"database", "goforj.dev/database v0.1.0", "goforj.dev/database/cmd/ormgen@v0.1.0"},
		{"invalid", "(", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/app\nrequire "+tc.requirement+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			tool, err := ForProject(root)
			if (err != nil) != (tc.want == "") || (err == nil && tool.Module() != tc.want) {
				t.Fatalf("generator = %q, err = %v, want %q", tool.Module(), err, tc.want)
			}
		})
	}
}

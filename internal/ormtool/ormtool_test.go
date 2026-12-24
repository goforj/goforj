package ormtool

import (
	"os"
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

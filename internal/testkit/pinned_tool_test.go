package testkit

import (
	"debug/buildinfo"
	"os"
	"path/filepath"
	"testing"
)

// TestLinkPinnedTool uses the running test binary to exercise reuse without downloading a tool.
func TestLinkPinnedTool(t *testing.T) {
	source, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	info, err := buildinfo.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	target := info.Path + "@" + info.Main.Version
	dest := filepath.Join(t.TempDir(), filepath.Base(source))
	t.Setenv("PATH", t.TempDir())
	if linkPinnedTool(dest, target) {
		t.Fatal("reused a missing tool")
	}
	if err := os.WriteFile(filepath.Join(os.Getenv("PATH"), filepath.Base(source)), []byte("invalid"), 0755); err != nil {
		t.Fatal(err)
	}
	if linkPinnedTool(dest, target) {
		t.Fatal("reused a tool without Go build metadata")
	}
	t.Setenv("PATH", filepath.Dir(source))
	if linkPinnedTool(dest, target+".other") || linkPinnedTool(dest, "other/"+target) {
		t.Fatal("reused a different version or command")
	}
	if !linkPinnedTool(dest, target) {
		t.Fatal("did not reuse the pinned command")
	}
	if linkPinnedTool(dest, target) {
		t.Fatal("overwrote an existing destination")
	}
	if err := os.Remove(dest); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(source); err != nil {
		t.Fatal(err)
	}
}

package makecmd

import (
	"os"
	"strings"
	"testing"
)

// TestPolicyMaker preserves hand-written domain checks across repeated maker runs.
func TestPolicyMaker(t *testing.T) {
	t.Chdir(t.TempDir())
	const path = "internal/articles/publish_policy.go"
	c := PolicyCmd{Name: "articles:publish", Diff: true}
	if err := c.Run(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("preview wrote policy")
	}
	c.Diff = false
	for range 2 {
		if err := c.Run(); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(data), "return authz.ErrDenied") {
		t.Fatal(string(data), err)
	}
	if err := os.WriteFile(path, []byte("package articles\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := c.Run(); err == nil {
		t.Fatal("overwrote an edited policy")
	}
	for _, name := range []string{"publish", "articles:", ":publish", "../outside:publish", "resources:publish", "type:publish"} {
		c.Name = name
		if err := c.Run(); err == nil {
			t.Errorf("accepted %q", name)
		}
	}
}

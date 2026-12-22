package makecmd

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"goforj.dev/console"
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
	if err := os.MkdirAll("internal/articles", 0755); err != nil {
		t.Fatal(err)
	}
	c.Diff = false
	previous := console.Default()
	t.Cleanup(func() { console.SetDefault(previous) })
	var out bytes.Buffer
	console.SetDefault(console.New(console.Config{Stdout: &out, Color: console.ColorNever, Width: 100}))
	for _, action := range []string{"Created", "Unchanged"} {
		out.Reset()
		if err := c.Run(); err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{action, path, "Denies every request until you implement PublishPolicy."} {
			if !strings.Contains(out.String(), want) {
				t.Errorf("missing %q in %q", want, out.String())
			}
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

// TestPolicyDomainPackage keeps a custom domain import usable after adding a policy.
func TestPolicyDomainPackage(t *testing.T) {
	t.Chdir(t.TempDir())
	const dir = "internal/news/articles"
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir+"/article.go", []byte("package editorial\n"), 0644); err != nil {
		t.Fatal(err)
	}
	c := PolicyCmd{Name: "news:articles:publish-draft", DryRun: true}
	const path = dir + "/publish_draft_policy.go"
	if err := c.Run(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("dry run wrote a policy", err)
	}
	c.DryRun = false
	if err := c.Run(); err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(src), "package editorial\n") || !strings.Contains(string(src), "func PublishDraftPolicy(") {
		t.Fatal(string(src), err)
	}
	if err := os.WriteFile(dir+"/story.go", []byte("package stories\n"), 0644); err != nil {
		t.Fatal(err)
	}
	c.Name = "news:articles:read"
	if err := c.Run(); err == nil {
		t.Error("wrote into a directory containing multiple packages")
	}
}

// TestPolicyNormalizedNames catches keywords and numbers introduced by case conversion.
func TestPolicyNormalizedNames(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, name := range []string{"Type:publish", "ty-pe:read", "_1:read", "articles:_1", "resources:admin:read"} {
		if err := (&PolicyCmd{Name: name}).Run(); err == nil {
			t.Errorf("accepted %q", name)
		}
	}
}

package makecmd

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestNativeModeGuards protects model files even when the generated bindings are missing.
func TestNativeModeGuards(t *testing.T) {
	dir := t.TempDir()
	cmd := ModelCmd{Output: dir, Table: "posts", Native: true}
	for _, modify := range []func(*ModelCmd){
		func(c *ModelCmd) { c.Remove = true },
		func(c *ModelCmd) { c.Encrypt = []string{"title"} },
		func(c *ModelCmd) { c.Compress = []string{"body"} },
		func(c *ModelCmd) { c.Config = "custom.yaml" },
	} {
		copy := cmd
		modify(&copy)
		if err := copy.Run(); err == nil || !strings.Contains(err.Error(), "cannot be used") {
			t.Fatalf("incompatible options: %v", err)
		}
	}
	if err := cmd.Run(); err == nil || !strings.Contains(err.Error(), "database resource") {
		t.Fatalf("missing resource: %v", err)
	}
	want := errors.New("source unavailable")
	cmd.SetORMSource(func() (string, string, error) { return "", "", want })
	if err := cmd.Run(); !errors.Is(err, want) {
		t.Fatal(err)
	}
	write := func(file, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, file), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("post.go", "package blog\n//orm:columns\ntype Post struct{}\n")
	legacy := ModelCmd{Output: dir, Table: "posts", Remove: true}
	if err := legacy.Run(); err == nil || !strings.Contains(err.Error(), "ORM directives") {
		t.Fatalf("native removal: %v", err)
	}
	write("queries_gen.go", "package blog\n")
	if err := cmd.Run(); err == nil || !strings.Contains(err.Error(), "refusing") {
		t.Fatalf("unowned file: %v", err)
	}
	write("queries_gen.go", nativeHeader+"package blog\nimport \"goforj.dev/orm\"\n")
	if err := legacy.Run(); err == nil || !strings.Contains(err.Error(), "use --native") {
		t.Fatalf("mixed modes: %v", err)
	}
	if err := cmd.Run(); !errors.Is(err, want) {
		t.Fatal(err)
	}
}

// TestNativeStageGuards ensures a failed package sync never publishes a partial scaffold.
func TestNativeStageGuards(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "blog")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	cmd := ModelCmd{Output: dir, Table: "posts", Native: true}
	run := func(args ...string) error {
		if args[0] == "make:model" {
			return os.WriteFile(filepath.Join(args[4], "post.go"), []byte("package blog"), 0600)
		}
		return errors.New("sync failed")
	}
	var plan makerPlan
	if _, _, err := cmd.stageNative(&plan, "sqlite", run); err == nil || err.Error() != "sync failed" || len(plan.edits) != 0 {
		t.Fatalf("failed sync: %v", err)
	}
	file := filepath.Join(dir, "post.go")
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("unexpected model: %v", err)
	}
	for input, want := range map[string]string{
		"package blog\ntype Post struct{}\nfunc(Post) TableName()string{return \"archive\"}": "TableName mapping",
		"package blog\ntype Post struct{ ID int `gorm:\"column:id\"` }":                      "uses GORM",
		"package blog\nfunc(Post) TableName()string{return \"posts\"}":                       "sync failed",
	} {
		if err := os.WriteFile(file, []byte(input), 0600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := cmd.stageNative(&plan, "sqlite", run); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("expected %s: %v", want, err)
		}
	}
}

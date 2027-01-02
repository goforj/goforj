package makecmd

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"goforj.dev/internal/ormtool"
)

// TestNativeModeGuards protects model files even when the generated bindings are missing.
func TestNativeModeGuards(t *testing.T) {
	dir := t.TempDir()
	cmd := ModelCmd{Output: dir, Table: "posts"}
	if err := cmd.Run(); err == nil || !strings.Contains(err.Error(), "database resource") {
		t.Fatalf("missing resource: %v", err)
	}
	want := errors.New("source unavailable")
	cmd.ormSource = func() (string, string, error) { return "", "", want }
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
	write("queries_gen.go", "package blog\n")
	if err := cmd.Run(); err == nil || !strings.Contains(err.Error(), "refusing") {
		t.Fatalf("unowned file: %v", err)
	}
	write("queries_gen.go", nativeHeader+"package blog\nimport \"goforj.dev/orm\"\n")
	if err := cmd.Run(); !errors.Is(err, want) {
		t.Fatal(err)
	}
}

// TestNativeBindingHeaders limits updates to the schema formats supported by the pinned generator.
func TestNativeBindingHeaders(t *testing.T) {
	const model = "package blog\nimport \"goforj.dev/orm\"\n"
	for _, tc := range []struct {
		name  string
		data  string
		owned bool
	}{
		{"schema", nativeHeader + model, true},
		{"model SQL", nativeModelSQLHeader + model, true},
		{"future format", strings.Replace(nativeModelSQLHeader, "v2", "v3", 1) + model, false},
		{"partial marker", strings.TrimSuffix(nativeModelSQLHeader, "\n") + model, false},
		{"missing native import", nativeModelSQLHeader + "package blog\n", false},
		{"GORM bindings", nativeModelSQLHeader + model + "import \"gorm.io/gorm\"\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := checkNativeBindings("queries_gen.go", []byte(tc.data))
			if (err == nil) != tc.owned {
				t.Fatalf("owned = %t, error = %v", tc.owned, err)
			}
		})
	}
}

// TestNativeStageGuards ensures a failed package sync never publishes a partial scaffold.
func TestNativeStageGuards(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "blog")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	cmd := ModelCmd{Output: dir, Table: "posts"}
	const sql = "-- name: AllPosts :many\nSELECT * FROM posts;"
	if err := os.WriteFile(filepath.Join(dir, "post.sql"), []byte(sql), 0600); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) error {
		if args[0] == "make:model" {
			return os.WriteFile(filepath.Join(args[4], "post.go"), []byte("package blog"), 0600)
		}
		got, err := os.ReadFile(filepath.Join(args[len(args)-1], "post.sql"))
		if err != nil || string(got) != sql {
			t.Fatalf("staged SQL = %q, %v", got, err)
		}
		return errors.New("sync failed")
	}
	var plan makerPlan
	if _, _, err := cmd.stageNative(&plan, "sqlite", run); err == nil || err.Error() != "sync failed" || len(plan.edits) != 0 {
		t.Fatalf("failed sync: %v", err)
	}
	bindings := filepath.Join(dir, "queries_gen.go")
	if err := os.WriteFile(bindings, []byte("package blog"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := cmd.stageNative(&plan, "sqlite", run); err == nil || !strings.Contains(err.Error(), "refusing") {
		t.Fatalf("staged unowned bindings: %v", err)
	}
	if err := os.Remove(bindings); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "post.go")
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("unexpected model: %v", err)
	}
	for input, want := range map[string]string{
		"package blog\ntype Post struct{}\nfunc(Post) TableName()string{return \"archive\"}":              "TableName mapping",
		"package blog\ntype Post struct{ ID int `gorm:\"column:id\"` }":                                   "uses GORM",
		"package blog\nfunc(Post) TableName()string{return \"posts\"}":                                    "lacks the //orm:columns",
		"package blog\n//orm:columns\ntype Post struct{}\nfunc(Post) TableName()string{return \"posts\"}": "sync failed",
	} {
		if err := os.WriteFile(file, []byte(input), 0600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := cmd.stageNative(&plan, "sqlite", run); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("expected %s: %v", want, err)
		}
	}
}

// TestNativeRemoval protects custom methods and removes stale bindings with the last scaffold.
func TestNativeRemoval(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "blog")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	cmd := ModelCmd{Output: dir, Table: "posts", Remove: true}
	model := filepath.Join(dir, "post.go")
	queries := filepath.Join(dir, "queries_gen.go")
	if err := os.WriteFile(queries, []byte(nativeHeader+"package blog\nimport \"goforj.dev/orm\"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) error {
		if args[0] != "sync" {
			t.Fatalf("unexpected call %v", args)
		}
		return os.Remove(filepath.Join(args[5], "queries_gen.go"))
	}
	const scaffold = "package blog\n//orm:columns\ntype Post struct{}\nfunc(Post) TableName()string{return \"posts\"}\n"
	for _, extra := range []string{"func(PostQuery) Published() {}\n", ""} {
		if err := os.WriteFile(model, []byte(scaffold+extra), 0600); err != nil {
			t.Fatal(err)
		}
		var plan makerPlan
		_, path, err := cmd.stageNative(&plan, "sqlite", run)
		if extra != "" {
			if err == nil || !strings.Contains(err.Error(), "custom declarations") {
				t.Fatalf("custom method: %v", err)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if err := plan.finishRemoval(path, false); err != nil {
			t.Fatal(err)
		}
		for _, file := range []string{model, queries} {
			if _, err := os.Stat(file); !os.IsNotExist(err) {
				t.Fatalf("%s survived removal: %v", file, err)
			}
		}
	}
}

// TestORMGenModuleResolution requires an explicit nested module download before running the tool.
func TestORMGenModuleResolution(t *testing.T) {
	const standalone = "goforj.dev/orm/cmd/ormgen@v0.7.0"
	if runtime.GOOS == "windows" {
		t.Skip("POSIX command fixture")
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("TRACE_FILE", filepath.Join(dir, "calls"))
	t.Setenv("ORM_DATABASE", "")
	script := `#!/bin/sh
printf '%s %s %s %s\n' "$1" "$2" "$3" "$ORM_DATABASE" >> "$TRACE_FILE"
if [ "$1" = mod ]; then exit "$DOWNLOAD_STATUS"; fi
echo "$TOOL_ERROR"
exit 1
`
	if err := os.WriteFile(filepath.Join(dir, "go"), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	c := NewModelCmd(func() (string, string, error) { return "sqlite", "fixture.db", nil })
	c.Table = "posts"
	c.Output = filepath.Join(dir, "blog")
	t.Setenv("DOWNLOAD_STATUS", "1")
	if err := c.Run(); err == nil || !strings.Contains(err.Error(), "download "+standalone) {
		t.Fatalf("missing download error: %v", err)
	}
	t.Setenv("DOWNLOAD_STATUS", "0")
	if err := c.Run(); err == nil || !strings.Contains(err.Error(), "ormgen make:model") {
		t.Fatalf("expected fixture stop: %v", err)
	}
	got, err := os.ReadFile(os.Getenv("TRACE_FILE"))
	if err != nil {
		t.Fatal(err)
	}
	const download = "mod download " + standalone + " \n"
	if string(got) != download+download+"run "+standalone+" make:model fixture.db\n" {
		t.Fatalf("unexpected tool sequence: %q", got)
	}
	t.Setenv("TOOL_ERROR", `sqlc generate: exec: "sqlc": executable file not found`)
	tool, err := ormtool.ForProject(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := tool.Run(dir, "postgres", "fixture", os.Environ(), "sync"); err == nil || !strings.Contains(err.Error(), "install sqlc") {
		t.Fatalf("missing sqlc guidance: %v", err)
	}
}

// TestNativeRemovalConcurrentEdit keeps both files when the owner edits a model during sync.
func TestNativeRemovalConcurrentEdit(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "blog")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	model := filepath.Join(dir, "post.go")
	queries := filepath.Join(dir, "queries_gen.go")
	const scaffold = "package blog\n//orm:columns\ntype Post struct{}\nfunc(Post) TableName()string{return \"posts\"}\n"
	const edited = scaffold + "func(PostQuery) Published() {}\n"
	const bindings = nativeHeader + "package blog\nimport \"goforj.dev/orm\"\n"
	for path, data := range map[string]string{model: scaffold, queries: bindings} {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	cmd := ModelCmd{Output: dir, Table: "posts", Remove: true}
	var plan makerPlan
	_, path, err := cmd.stageNative(&plan, "sqlite", func(args ...string) error {
		if err := os.WriteFile(model, []byte(edited), 0600); err != nil {
			return err
		}
		return os.Remove(filepath.Join(args[5], "queries_gen.go"))
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := plan.finishRemoval(path, false); err == nil || !strings.Contains(err.Error(), "changed during generation") {
		t.Fatalf("expected stale model error, got %v", err)
	}
	for file, want := range map[string]string{model: edited, queries: bindings} {
		if got, err := os.ReadFile(file); err != nil || string(got) != want {
			t.Fatalf("%s changed after rejected removal: %v", file, err)
		}
	}
}

// TestDatabaseMakerBindings keeps hooks and generated model methods on the same runtime.
func TestDatabaseMakerBindings(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	write := func(name, source string) {
		t.Helper()
		if err := os.WriteFile(name, []byte(source), 0600); err != nil {
			t.Fatal(err)
		}
	}
	const unified = "package catalog\nimport \"goforj.dev/database/orm\"\n"
	const legacy = "package catalog\nimport \"goforj.dev/orm\"\n"
	write("go.mod", "module example.com/shop\nrequire goforj.dev/database v0.1.0\n")
	if err := checkNativeBindings("queries_gen.go", []byte(nativeModelSQLHeader+unified)); err != nil {
		t.Fatal(err)
	}
	if err := checkNativeBindings("queries_gen.go", []byte(nativeHeader+legacy)); err == nil {
		t.Fatal("accepted bindings from the standalone ORM")
	}
	const model = "package catalog\ntype Widget struct { Note string }\n"
	write("widget.go", model)
	cmd := ModelCmd{Table: "widgets", Compress: []string{"note"}}
	if err := cmd.addTransforms("widget.go"); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile("widget.go")
	if err != nil || !strings.Contains(string(body), `"goforj.dev/database/orm"`) || strings.Contains(string(body), `"goforj.dev/orm"`) {
		t.Fatalf("hooks use a different package: %s, %v", body, err)
	}
	write("go.mod", "module example.com/shop\nrequire (\n")
	write("widget.go", model)
	if err := cmd.addTransforms("widget.go"); err == nil {
		t.Fatal("generated hooks with an invalid module")
	}
	if err := checkNativeBindings("queries_gen.go", []byte(nativeHeader+unified)); err == nil {
		t.Fatal("accepted bindings with an invalid module")
	}
	cmd.ormSource = func() (string, string, error) { return "sqlite", "fixture.db", nil }
	if _, _, err := cmd.runNative(nil); err == nil || !strings.Contains(err.Error(), "go.mod") {
		t.Fatalf("started the generator without a valid module: %v", err)
	}
}

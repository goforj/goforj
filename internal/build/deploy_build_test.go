package build

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"goforj.dev/internal/apiindex"
	"goforj.dev/internal/logger"
	"goforj.dev/templates"
)

// TestDeploymentBuildUsesTransientAPIIndex verifies the real build command carries the compiler overlay through the pipeline.
func TestDeploymentBuildUsesTransientAPIIndex(t *testing.T) {
	t.Setenv(DeployBuildEnv, "1")
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("TMP", tmp)
	t.Setenv("TEMP", tmp)
	root := t.TempDir()
	declaration, err := templates.FS.ReadFile("cmd/app/openapi_gen.go.tmpl")
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"go.mod":                 "module example.com/test\n\ngo 1.27.0\n",
		".goforj.yml":            "render:\n  components:\n    cli: true\n    web_api: true\n",
		"app/routes.go":          "package app\n",
		"internal/http/embed.go": "package http\nvar EmbeddedOpenAPI []byte\n",
		"cmd/app/openapi_gen.go": strings.ReplaceAll(string(declaration), "{{.GoModuleName}}", "example.com/test"),
		"cmd/app/openapi.json":   "uncommitted user document\n",
		"cmd/app/main.go":        "package main\nimport \"os\"\nfunc main() { os.Stdout.Write(openAPI) }\n",
	}
	for name, body := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	binary := filepath.Join(t.TempDir(), "app.exe")
	build := NewCmd(logger.NewSilentLogger(), apiindex.NewRunner(ActiveApp))
	build.Root = root
	build.Args = []string{"-o", binary, "-tags=timetzdata"}
	if err := build.Run(); err != nil {
		t.Fatal(err)
	}
	embedded, err := exec.Command(binary).Output()
	if err != nil || !json.Valid(embedded) {
		t.Fatalf("embedded document = %s: %v", embedded, err)
	}
	original, err := os.ReadFile(filepath.Join(root, "cmd/app/openapi.json"))
	if err != nil || !bytes.Equal(original, []byte(files["cmd/app/openapi.json"])) {
		t.Fatalf("source changed: %q: %v", original, err)
	}
	if _, err := os.Stat(filepath.Join(root, "build")); !os.IsNotExist(err) {
		t.Fatalf("deployment created build output in source: %v", err)
	}
	if paths, err := filepath.Glob(filepath.Join(tmp, "forj-api-index-build-*")); err != nil || len(paths) != 0 {
		t.Fatalf("temporary compiler overlay remains: %v, %v", paths, err)
	}
}

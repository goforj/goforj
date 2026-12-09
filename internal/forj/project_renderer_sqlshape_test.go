package forj

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/goforj/goforj/internal/generate"
	"github.com/goforj/goforj/project"
	"gopkg.in/yaml.v3"
)

// TestRenderSQLShapeAdapters migrates pristine helpers in place and keeps rerenders repeatable.
func TestRenderSQLShapeAdapters(t *testing.T) {
	root := t.TempDir()
	repoRoot, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	config := project.Config{
		ProjectName: "SQL Shapes", GoModuleName: "example.com/sql-shapes",
		Render: project.RenderConfig{Components: project.Components{CLI: true, DatabaseSQLite: true, Metrics: true}, ModuleReplaces: map[string]string{"github.com/goforj/goforj": repoRoot}},
	}
	data, err := yaml.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	writeProjectRendererTestFile(t, filepath.Join(root, ".goforj.yml"), string(data))
	for _, name := range []string{"fingerprinting.go", "fingerprinting_test.go"} {
		legacy, err := templatesFS.ReadFile("internal/resources/database/" + name + ".tmpl")
		if err != nil {
			t.Fatal(err)
		}
		if !generate.IsLegacyResourceArtifact("internal/database/"+name, legacy) {
			t.Fatalf("legacy migration no longer recognizes %s", name)
		}
		writeProjectRendererTestFile(t, filepath.Join(root, "internal/database", name), string(legacy))
	}
	if _, err := stageResourceMigration(root, config); err != nil {
		t.Fatalf("migrate legacy SQL helpers: %v", err)
	}
	owner := "package database\n\n// ownerQuery identifies application query policy.\nconst ownerQuery = \"SELECT 1\"\n"
	ownerPath := filepath.Join(root, "internal/resources/database/owner_query.go")
	writeProjectRendererTestFile(t, ownerPath, owner)
	renderer := unitProjectRenderer(t)
	first := make(map[string][]byte)
	for attempt := range 2 {
		if err := renderer.Render(ComponentRenderInput{renderAll: true, root: root}); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"fingerprinting.go", "fingerprinting_test.go"} {
			path := filepath.Join(root, "internal/resources/database", name)
			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Contains(got, []byte(`"github.com/goforj/goforj/sqlshape"`)) || bytes.Contains(got, []byte("regexp.MustCompile")) {
				t.Fatalf("expected shared adapter at %s", path)
			}
			if attempt == 0 {
				first[name] = got
			} else if !bytes.Equal(first[name], got) {
				t.Fatalf("rerender changed %s", name)
			}
		}
		if got, err := os.ReadFile(ownerPath); err != nil || string(got) != owner {
			t.Fatalf("owner query changed: %s, %v", got, err)
		}
	}
}

// TestSQLShapeAdaptersPreserveCustomizations keeps both helpers when either member belongs to the application.
func TestSQLShapeAdaptersPreserveCustomizations(t *testing.T) {
	for _, name := range []string{"fingerprinting.go", "fingerprinting_test.go"} {
		for _, variant := range []string{"owner", "modified adapter", "crlf adapter"} {
			t.Run(name+"/"+variant, func(t *testing.T) {
				root := t.TempDir()
				path := filepath.Join(root, "internal/resources/database", name)
				source := []byte("package database\n// Application customization.\n")
				if variant != "owner" {
					var err error
					source, err = templatesFS.ReadFile("internal/resources/database/" + name + ".tmpl")
					if err != nil {
						t.Fatal(err)
					}
					if variant == "crlf adapter" {
						source = bytes.ReplaceAll(source, []byte("\n"), []byte("\r\n"))
					} else {
						source = append(source, []byte("\n// Application customization.\n")...)
					}
				}
				writeProjectRendererTestFile(t, path, string(source))
				workspace, err := resolveProjectRenderWorkspace(root)
				if err != nil {
					t.Fatal(err)
				}
				renderer := &ProjectRenderer{workspace: workspace, config: &project.Config{}, stats: &renderStats{}}
				if err := renderer.renderSQLShapeAdapters(); err != nil {
					t.Fatal(err)
				}
				got, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if variant != "crlf adapter" {
					if !bytes.Equal(got, source) {
						t.Fatal("owner source changed")
					}
					other := "fingerprinting.go"
					if name == other {
						other = "fingerprinting_test.go"
					}
					if _, err := os.Stat(filepath.Join(filepath.Dir(path), other)); !os.IsNotExist(err) {
						t.Fatalf("matching helper was rendered: %v", err)
					}
				} else if bytes.Contains(got, []byte("\r\n")) {
					t.Fatal("pristine adapter was not reconciled")
				}
			})
		}
	}
}

// TestSQLShapeAdaptersReadFailure leaves other destinations untouched when a helper cannot be read.
func TestSQLShapeAdaptersReadFailure(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "internal/resources/database/fingerprinting_test.go")
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	workspace, err := resolveProjectRenderWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	renderer := &ProjectRenderer{workspace: workspace, config: &project.Config{}, stats: &renderStats{}}
	if err := renderer.renderSQLShapeAdapters(); err == nil {
		t.Fatal("expected a read error for a directory")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(path), "fingerprinting.go")); !os.IsNotExist(err) {
		t.Fatalf("other helper was rendered: %v", err)
	}
}

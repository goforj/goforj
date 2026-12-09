package forj

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/goforj/goforj/internal/generate"
	"github.com/goforj/goforj/internal/testkit"
	"github.com/goforj/goforj/project"
	"gopkg.in/yaml.v3"
)

// TestRenderFingerprintAdapters migrates pristine helpers in place and keeps rerenders repeatable.
func TestRenderFingerprintAdapters(t *testing.T) {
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
			if !bytes.Contains(got, []byte(`"github.com/goforj/goforj/fingerprint"`)) || bytes.Contains(got, []byte("regexp.MustCompile")) {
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

// TestFingerprintAdaptersPreserveCustomizations keeps both helpers when either member belongs to the application.
func TestFingerprintAdaptersPreserveCustomizations(t *testing.T) {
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
				if err := renderer.renderFingerprintAdapters(); err != nil {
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

// TestFingerprintAdaptersReadFailure leaves other destinations untouched when a helper cannot be read.
func TestFingerprintAdaptersReadFailure(t *testing.T) {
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
	if err := renderer.renderFingerprintAdapters(); err == nil {
		t.Fatal("expected a read error for a directory")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(path), "fingerprinting.go")); !os.IsNotExist(err) {
		t.Fatalf("other helper was rendered: %v", err)
	}
}

// TestFingerprintAdaptersCompileOwnerConsumers protects stock upgrades and names shared with retired helpers.
func TestFingerprintAdaptersCompileOwnerConsumers(t *testing.T) {
	released, err := os.ReadFile("testdata/fingerprint/released_fingerprinting.go.txt")
	if err != nil {
		t.Fatal(err)
	}
	if !matchesReleasedResourceFile(released, "example.com/sql-shapes", "01fca9c2906cd6ce698059ffc477951fa62a8d3a76f74371acef6cfe7b996526") {
		t.Fatal("released helper fixture no longer matches the migration fingerprint")
	}
	for _, tc := range []struct {
		name, ownerFile, owner string
		stock, preserve        bool
	}{
		{"stock", "owner.go", "package database\nconst ownerQuery = \"SELECT 1\"\n", true, false},
		{"stock caller", "owner.go", "package database\nfunc ownerQuery() string { return normalizeDBSQL(\" SELECT 1 \") }\n", true, true},
		{"stock constant caller", "owner.go", "package database\nconst ownerLimit = dbMaxQueryShapeLength\n", true, true},
		{"stock pattern caller", "owner.go", "package database\nvar ownerPattern = dbUUIDPattern\n", true, true},
		{"owner test declaration", "owner_test.go", "package database\nimport \"testing\"\nfunc TestNormalizeDBQueryFingerprint(t *testing.T) {}\n", true, true},
		{"stock map key", "owner.go", "package database\nvar ownerLabels = map[int]string{dbMaxQueryShapeLength: \"owner\"}\n", true, true},
		{"stock named map key", "owner.go", "package database\ntype ownerLabels map[int]string\nvar ownerLabel = ownerLabels{dbMaxQueryShapeLength: \"owner\"}\n", true, true},
		{"stock array index", "owner.go", "package database\nvar ownerOffsets = [...]int{dbMaxQueryShapeLength: 1}\n", true, true},
		{"local map key", "owner.go", "package database\nfunc ownerQuery() { dbMaxQueryShapeLength := 1; _ = map[int]string{dbMaxQueryShapeLength: \"owner\"} }\n", true, false},
		{"embedded type array bound", "owner.go", "package database\ntype ownerArray[T any] struct{}\ntype ownerQuery struct { ownerArray[[dbMaxQueryShapeLength]byte] }\n", true, true},
		{"embedded retired name", "owner.go", "package database\ntype normalizeDBSQL struct{}\ntype ownerQuery struct { normalizeDBSQL }\n", false, false},
		{"dot prefixed invalid leftover", ".owner.go", "not a Go source file\n", false, false},
		{"underscore prefixed invalid leftover", "_owner.go", "not a Go source file\n", false, false},
		{"stock function value", "owner.go", "package database\nvar ownerNormalize = normalizeDBQueryFingerprint\n", true, true},
		{"stock test caller", "owner_test.go", "package database\nimport \"testing\"\nfunc TestOwner(t *testing.T) { if normalizeDBInspectQuery(\"SELECT 1\") == \"\" { t.Fatal(\"empty shape\") } }\n", true, true},
		{"import collision", "owner.go", "package database\nvar fingerprint = \"owner\"\n", true, true},
		{"adapter collision", "owner.go", "package database\nfunc fingerprintDBQuery(string) string { return \"owner\" }\nfunc dbQueryShapeLabel(string) string { return \"owner\" }\nfunc dbQueryInspectShape(string) string { return \"owner\" }\n", false, true},
		{"local and method names", "owner.go", "package database\ntype ownerSQL struct{}\nfunc (ownerSQL) normalizeDBSQL() string { return \"owner\" }\nfunc ownerQuery() string { normalizeDBSQL := func() string { return \"local\" }; return normalizeDBSQL() + (ownerSQL{}).normalizeDBSQL() }\n", true, false},
		{"struct field name", "owner.go", "package database\ntype ownerSQL struct { normalizeDBSQL string }\nvar ownerRecord = ownerSQL{normalizeDBSQL: \"owner\"}\n", true, false},
		{"retained private helper", "owner.go", "package database\nfunc normalizeDBSQL(query string) string { return query }\nvar ownerNormalize = normalizeDBSQL\n", false, false},
		{"external test collision", "owner_test.go", "package database_test\nimport \"testing\"\nfunc TestNormalizeDBQueryFingerprint(t *testing.T) {}\n", true, false},
		{"ignored invalid owner", "owner.go", "//go:build ignore\n\npackage database\nfunc ownerQuery(\n", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			directory := filepath.Join(root, "internal/resources/database")
			implementation := filepath.Join(directory, "fingerprinting.go")
			if tc.stock {
				writeProjectRendererTestFile(t, implementation, string(released))
			}
			ownerPath := filepath.Join(directory, tc.ownerFile)
			writeProjectRendererTestFile(t, ownerPath, tc.owner)
			workspace, err := resolveProjectRenderWorkspace(root)
			if err != nil {
				t.Fatal(err)
			}
			renderer := &ProjectRenderer{workspace: workspace, config: &project.Config{GoModuleName: "example.com/sql-shapes"}, stats: &renderStats{}}
			for range 2 {
				if err := renderer.renderFingerprintAdapters(); err != nil {
					t.Fatal(err)
				}
				got, err := os.ReadFile(implementation)
				switch {
				case tc.preserve && !tc.stock:
					if !os.IsNotExist(err) {
						t.Fatalf("owner adapters received a duplicate implementation: %v", err)
					}
				case tc.preserve:
					if err != nil || !bytes.Equal(got, released) {
						t.Fatalf("stock helpers needed by owner code changed: %v", err)
					}
				default:
					if err != nil || !bytes.Contains(got, []byte(`fingerprint.SQL(sql)`)) {
						t.Fatalf("stock pair did not convert: %v", err)
					}
				}
				if got, err := os.ReadFile(ownerPath); err != nil || string(got) != tc.owner {
					t.Fatalf("owner source changed: %v", err)
				}
			}
			repoRoot, err := filepath.Abs("../..")
			if err != nil {
				t.Fatal(err)
			}
			manifest := "module example.com/sql-shapes\n\ngo 1.27.0\n\nrequire (\n github.com/goforj/goforj v0.0.0\n github.com/goforj/str/v2 v2.0.1\n)\n\nreplace github.com/goforj/goforj => " + strconv.Quote(filepath.ToSlash(repoRoot)) + "\n"
			writeProjectRendererTestFile(t, filepath.Join(root, "go.mod"), manifest)
			command := exec.Command("go", "test", "-mod=mod", "./...")
			command.Dir = root
			command.Env = testkit.BuildEnv()
			if output, err := command.CombinedOutput(); err != nil {
				t.Fatalf("compile migrated SQL helper consumer: %v\n%s", err, output)
			}
		})
	}
}

// TestFingerprintAdaptersPreserveSymlinks prevents pristine external files from being overwritten through a link.
func TestFingerprintAdaptersPreserveSymlinks(t *testing.T) {
	for _, name := range []string{"fingerprinting.go", "fingerprinting_test.go"} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			external := filepath.Join(t.TempDir(), name)
			source, err := templatesFS.ReadFile("internal/resources/database/" + name + ".tmpl")
			if err != nil {
				t.Fatal(err)
			}
			writeProjectRendererTestFile(t, external, string(source))
			directory := filepath.Join(root, "internal/resources/database")
			if err := os.MkdirAll(directory, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(external, filepath.Join(directory, name)); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}
			workspace, err := resolveProjectRenderWorkspace(root)
			if err != nil {
				t.Fatal(err)
			}
			renderer := &ProjectRenderer{workspace: workspace, config: &project.Config{}, stats: &renderStats{}}
			if err := renderer.renderFingerprintAdapters(); err != nil {
				t.Fatal(err)
			}
			if got, err := os.ReadFile(external); err != nil || !bytes.Equal(got, source) {
				t.Fatalf("external source changed: %v", err)
			}
			other := "fingerprinting.go"
			if name == other {
				other = "fingerprinting_test.go"
			}
			if _, err := os.Stat(filepath.Join(directory, other)); !os.IsNotExist(err) {
				t.Fatalf("counterpart rendered for a symlink: %v", err)
			}
		})
	}
}

// TestFingerprintAdaptersOwnerReadFailure leaves both adapter destinations untouched on an incomplete ownership check.
func TestFingerprintAdaptersOwnerReadFailure(t *testing.T) {
	root := t.TempDir()
	directory := filepath.Join(root, "internal/resources/database")
	if err := os.MkdirAll(directory, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "missing-owner.go"), filepath.Join(directory, "owner.go")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	workspace, err := resolveProjectRenderWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	renderer := &ProjectRenderer{workspace: workspace, config: &project.Config{}, stats: &renderStats{}}
	if err := renderer.renderFingerprintAdapters(); err == nil {
		t.Fatal("unreadable owner source did not stop adapter publication")
	}
	for _, name := range []string{"fingerprinting.go", "fingerprinting_test.go"} {
		if _, err := os.Stat(filepath.Join(directory, name)); !os.IsNotExist(err) {
			t.Fatalf("adapter %s was published: %v", name, err)
		}
	}
}

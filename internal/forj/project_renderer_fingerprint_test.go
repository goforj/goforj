package forj

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/goforj/goforj/project"
)

// TestDatabaseFingerprintImports exercises fresh renders, owner customizations, and removal of legacy helpers.
func TestDatabaseFingerprintImports(t *testing.T) {
	root := t.TempDir()
	database := filepath.Join(root, "internal/resources/database")
	config := &project.Config{
		ProjectName: "Store", GoModuleName: "example.com/store",
		Render: project.RenderConfig{Components: project.Components{CLI: true, DatabaseSQLite: true, Metrics: true}},
	}
	if err := writeProjectConfig(filepath.Join(root, ".goforj.yml"), config); err != nil {
		t.Fatal(err)
	}
	render := func() {
		t.Helper()
		if err := unitProjectRenderer(t).Render(ComponentRenderInput{renderAll: true, root: root}); err != nil {
			t.Fatal(err)
		}
	}
	checkShared := func() {
		t.Helper()
		for _, name := range []string{"fingerprinting.go", "fingerprinting_test.go"} {
			if _, err := os.Lstat(filepath.Join(database, name)); !os.IsNotExist(err) {
				t.Fatalf("expected %s to be absent, got %v", name, err)
			}
		}
		assertProjectRendererFileContains(t, filepath.Join(database, "metrics_logger.go"),
			"fingerprint.SQL(sql)", "fingerprint.Label(sql)", "fingerprint.Inspect(sql)")
		assertProjectRendererFileContains(t, filepath.Join(database, "connections_test.go"), "fingerprint.SQL(sql)")
	}
	render()
	checkShared()

	ownerFiles := map[string]string{
		"fingerprinting.go":      "package database\nfunc fingerprintDBQuery(string) string { return \"owner-id\" }\n",
		"custom_shapes.go":       "package database\nvar fingerprint = \"owner\"\nfunc dbQueryShapeLabel(string) string { return \"owner-label\" }\n",
		"fingerprinting_test.go": "package database\n// Owner regression tests.\n",
	}
	for name, source := range ownerFiles {
		writeProjectRendererTestFile(t, filepath.Join(database, name), source)
	}
	render()
	assertProjectRendererFileContains(t, filepath.Join(database, "metrics_logger.go"),
		"fingerprintDBQuery(sql)", "dbQueryShapeLabel(sql)", "fingerprintpkg.Inspect(sql)")
	assertProjectRendererFileContains(t, filepath.Join(database, "connections_test.go"), "fingerprintDBQuery(sql)")
	for name, source := range ownerFiles {
		path := filepath.Join(database, name)
		if got, err := os.ReadFile(path); err != nil || string(got) != source {
			t.Fatalf("render modified %s: %v", name, err)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		render()
		checkShared()
	}
}

// TestDatabaseFingerprintSourceError reports unreadable helper declarations while rendering their consumer.
func TestDatabaseFingerprintSourceError(t *testing.T) {
	root := t.TempDir()
	writeProjectRendererTestFile(t, filepath.Join(root, "internal/resources/database/invalid.go"), "package database\nfunc (")
	renderer := unitProjectRenderer(t)
	renderer.workspace = projectRenderWorkspace{root: root}
	_, err := renderer.prepareTemplateData("internal/resources/database/metrics_logger.go.tmpl", &project.Config{})
	if err == nil {
		t.Fatal("expected an error for invalid database source")
	}
}

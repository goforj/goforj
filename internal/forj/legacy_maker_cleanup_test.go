package forj

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/goforj/goforj/project"
)

// TestLegacyMakerCleanup preserves customized or referenced packages and retires verified stock files.
func TestLegacyMakerCleanup(t *testing.T) {
	const module = "example.com/store"
	const name = "make_command_cmd.go"
	for _, action := range []string{"stock", "modified", "extra", "reference", "changed after inspection", "symlink"} {
		t.Run(action, func(t *testing.T) {
			root := t.TempDir()
			dir := filepath.Join(root, "internal", "makecmd")
			if err := os.MkdirAll(dir, 0755); err != nil {
				t.Fatal(err)
			}
			content, err := renderResourceMigrationTemplate("legacy/makecmd/"+name+".tmpl", &project.Config{GoModuleName: module})
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, name)
			if action == "modified" {
				content = append(content, "// Project customization.\n"...)
			}
			if err := os.WriteFile(path, content, 0644); err != nil {
				t.Fatal(err)
			}
			switch action {
			case "extra":
				if err := os.WriteFile(filepath.Join(dir, "custom.go"), []byte("package makecmd"), 0644); err != nil {
					t.Fatal(err)
				}
			case "symlink":
				if err := os.Symlink(path, filepath.Join(dir, "local.go")); err != nil {
					t.Skipf("symlink unavailable: %v", err)
				}
			case "reference":
				if err := os.WriteFile(filepath.Join(root, "custom.go"), []byte("package app\nimport _ \""+module+"/internal/makecmd\""), 0644); err != nil {
					t.Fatal(err)
				}
			}
			files, err := inspectLegacyMakers(root, module)
			if slices.Contains([]string{"modified", "extra", "symlink"}, action) {
				if err == nil || !strings.Contains(err.Error(), "preserving") {
					t.Fatalf("custom package accepted: %v", err)
				}
			} else {
				if err != nil || len(files) != 1 {
					t.Fatalf("inspect: %v, %v", files, err)
				}
				if action == "changed after inspection" {
					if err := os.WriteFile(path, []byte("package makecmd"), 0644); err != nil {
						t.Fatal(err)
					}
				}
				err = removeUnusedLegacyMakers(root, module, files)
				if (err != nil) != (action == "changed after inspection") {
					t.Fatal(err)
				}
			}
			_, err = os.Stat(path)
			if action == "stock" && !os.IsNotExist(err) || action != "stock" && err != nil {
				t.Fatalf("stat after cleanup: %v", err)
			}
		})
	}
}

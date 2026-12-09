package forj

import (
	"os"
	"path/filepath"
	"testing"
)

// TestLocalPackageDeclares distinguishes owner APIs from remnants without relying on the renderer platform.
func TestLocalPackageDeclares(t *testing.T) {
	for _, test := range []struct {
		name      string
		files     map[string]string
		want      bool
		wantError bool
	}{
		{name: "missing"},
		{name: "package only", files: map[string]string{"doc.go": "// Package owner documents local helpers.\npackage owner\n"}},
		{name: "renamed function", files: map[string]string{"owner.go": "package owner\nfunc New() {}\n"}, want: true},
		{name: "split type", files: map[string]string{"type.go": "package owner\ntype Client struct{}\n", "new.go": "package owner\nvar New = func() {}\n"}, want: true},
		{name: "alias", files: map[string]string{"alias.go": "package owner\ntype Client = int\n"}, want: true},
		{name: "constant", files: map[string]string{"value.go": "package owner\nconst New = 1\n"}, want: true},
		{name: "generator main", files: map[string]string{"generator.go": "package main\nfunc New() {}\n"}},
		{name: "method only", files: map[string]string{"owner.go": "package owner\ntype Owner struct{}\nfunc (Owner) New() {}\n"}},
		{name: "test only", files: map[string]string{"owner_test.go": "package owner\nfunc New() {}\n"}},
		{name: "ignored filenames", files: map[string]string{"_owner.go": "package owner\nfunc New() {}\n", ".owner.go": "package owner\nfunc New() {}\n"}},
		{name: "ignore tag", files: map[string]string{"owner.go": "//go:build ignore\n\npackage owner\nfunc New() {}\n"}},
		{name: "legacy ignore tag", files: map[string]string{"owner.go": "// +build ignore\n\npackage owner\nfunc New() {}\n"}},
		{name: "block comment example", files: map[string]string{"owner.go": "/*\n//go:build ignore\n*/\npackage owner\nfunc New() {}\n"}, want: true},
		{name: "modern tag precedence", files: map[string]string{"owner.go": "//go:build linux\n// +build ignore\n\npackage owner\nfunc New() {}\n"}, want: true},
		{name: "legacy package doc", files: map[string]string{"owner.go": "// +build ignore\npackage owner\nfunc New() {}\n"}, want: true},
		{name: "linux source", files: map[string]string{"owner_linux.go": "//go:build linux && owner\n\npackage owner\nfunc New() {}\n"}, want: true},
		{name: "windows source", files: map[string]string{"owner_windows.go": "//go:build windows\n\npackage owner\nfunc New() {}\n"}, want: true},
		{name: "negated tag", files: map[string]string{"owner.go": "//go:build !owner\n\npackage owner\nfunc New() {}\n"}, want: true},
		{name: "malformed companion", files: map[string]string{"a.go": "package owner\nfunc New() {}\n", "z.go": "package owner\nfunc Broken(\n"}, wantError: true},
		{name: "broken package", files: map[string]string{"owner.go": "not Go source"}, wantError: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			for name, source := range test.files {
				writeProjectRendererTestFile(t, filepath.Join(root, "internal/owner", name), source)
			}
			workspace := projectRenderWorkspace{root: root}
			got, err := workspace.localPackageDeclares("internal/owner", "Client", "New")
			if got != test.want || (err != nil) != test.wantError {
				t.Fatalf("localPackageDeclares() = %t, %v; want %t, error=%t", got, err, test.want, test.wantError)
			}
		})
	}
}

// TestLocalPackageDeclaresSourceBoundaries rejects unreadable targets without following directories as source.
func TestLocalPackageDeclaresSourceBoundaries(t *testing.T) {
	for _, kind := range []string{"directory", "broken symlink", "regular symlink", "special symlink", "package is file"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			workspace := projectRenderWorkspace{root: root}
			path := filepath.Join(root, "internal/owner")
			if kind == "package is file" {
				writeProjectRendererTestFile(t, path, "owner source")
			} else {
				if err := os.MkdirAll(path, 0o755); err != nil {
					t.Fatal(err)
				}
				switch kind {
				case "directory":
					if err := os.Mkdir(filepath.Join(path, "owner.go"), 0o755); err != nil {
						t.Fatal(err)
					}
				case "regular symlink":
					writeProjectRendererTestFile(t, filepath.Join(root, "original.go"), "package owner\nfunc New() {}\n")
					if err := os.Symlink(filepath.Join(root, "original.go"), filepath.Join(path, "owner.go")); err != nil {
						t.Skipf("symlink unavailable: %v", err)
					}
				case "special symlink":
					if _, err := os.Stat("/dev/null"); err != nil {
						t.Skip("special file unavailable")
					}
					if err := os.Symlink("/dev/null", filepath.Join(path, "owner.go")); err != nil {
						t.Skipf("symlink unavailable: %v", err)
					}
				case "broken symlink":
					if err := os.Symlink(filepath.Join(root, "missing.go"), filepath.Join(path, "owner.go")); err != nil {
						t.Skipf("symlink unavailable: %v", err)
					}
				}
			}
			got, err := workspace.localPackageDeclares("internal/owner", "New")
			wantError := kind == "broken symlink" || kind == "special symlink" || kind == "package is file"
			if got != (kind == "regular symlink") || (err != nil) != wantError {
				t.Fatalf("got %t, %v", got, err)
			}
		})
	}
}

// TestLocalPackageMarker keeps legacy marker semantics limited to importable owner sources.
func TestLocalPackageMarker(t *testing.T) {
	for _, test := range []struct {
		name      string
		source    string
		want      bool
		wantError bool
	}{
		{name: "missing"},
		{name: "owner marker", source: "package owner\n", want: true},
		{name: "command marker", source: "package main\nfunc New() {}\n"},
		{name: "ignored marker", source: "//go:build ignore\n\npackage owner\nfunc New() {}\n"},
		{name: "ignored invalid marker", source: "//go:build ignore\n\nnot Go source"},
		{name: "invalid marker", source: "not Go source", wantError: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			if test.source != "" {
				writeProjectRendererTestFile(t, filepath.Join(root, "owner.go"), test.source)
			}
			got, err := (projectRenderWorkspace{root: root}).localPackageMarker("owner.go")
			if got != test.want || (err != nil) != test.wantError {
				t.Fatalf("localPackageMarker() = %t, %v; want %t, error=%t", got, err, test.want, test.wantError)
			}
		})
	}
	t.Run("directory marker", func(t *testing.T) {
		root := t.TempDir()
		if err := os.Mkdir(filepath.Join(root, "owner.go"), 0o755); err != nil {
			t.Fatal(err)
		}
		got, err := (projectRenderWorkspace{root: root}).localPackageMarker("owner.go")
		if got || err != nil {
			t.Fatalf("directory marker = %t, %v", got, err)
		}
	})
}

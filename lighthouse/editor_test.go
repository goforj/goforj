package lighthouse

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestEditorSymbolSources ensures the active build wins over an earlier file with the same method.
func TestEditorSymbolSources(t *testing.T) {
	t.Setenv("GOWORK", "off")
	root := t.TempDir()
	dir := filepath.Join(root, "handlers")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	for name, source := range map[string]string{
		"go.mod":             "module example.org/test\n\ngo 1.25\n",
		"handlers/a.go":      "//go:build ignore\n\npackage api\nfunc (Controller) Show() {}\nfunc Hidden() {}\n",
		"handlers/b.go":      "package api\ntype Controller struct{}\nfunc (*Controller) Show() {}\nfunc Index() {}\n",
		"handlers/c_test.go": "package api\nfunc TestOnly() {}\n",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(source), 0600); err != nil {
			t.Fatal(err)
		}
	}
	service := &editorService{projectRoot: root, symbolCache: make(map[string]editorSymbolLocation)}
	for _, tc := range []struct {
		symbol, file string
		line         int
	}{
		{"api.Controller.Show", "b.go", 3},
		{"handlers.Controller.Show", "b.go", 3},
		{"api.Index", "b.go", 4},
		{"api.Hidden", "a.go", 5},
		{"api.TestOnly", "c_test.go", 2},
	} {
		path, line, err := service.resolveSymbolLocation(tc.symbol, service.listPackages)
		if err != nil || path != filepath.Join(dir, tc.file) || line != tc.line {
			t.Errorf("%s = %s:%d, %v, want %s:%d", tc.symbol, path, line, err, tc.file, tc.line)
		}
	}
	for _, symbol := range []string{"", "api.Other.Show", "other.Index", "api.Missing", "unqualified"} {
		if _, _, err := service.resolveSymbolLocation(symbol, service.listPackages); err == nil {
			t.Errorf("unexpected match for %s", symbol)
		}
	}
}

// TestEditorPackageErrors distinguishes broken tooling from a missing symbol.
func TestEditorPackageErrors(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	service := &editorService{projectRoot: t.TempDir(), symbolCache: make(map[string]editorSymbolLocation)}
	if _, _, err := service.resolveSymbolLocation("api.Show", service.listPackages); err == nil || !strings.Contains(err.Error(), "unable to load packages") {
		t.Fatalf("missing Go executable returned %v", err)
	}
	if len(service.symbolCache) != 0 {
		t.Fatal("package listing failure cached as a missing symbol")
	}
	if _, err := activeSymbolLocation([]byte(`{"Name":`), "api", "", "Show"); err == nil {
		t.Fatal("accepted an incomplete go list record")
	}
}

// TestEditorSymbolBatch checks that a temporary tooling failure cannot poison later editor links.
func TestEditorSymbolBatch(t *testing.T) {
	t.Setenv("GOWORK", "off")
	root := t.TempDir()
	for name, source := range map[string]string{
		"go.mod": "module example.org/api\n\ngo 1.25\n",
		"api.go": "package api\nfunc Show() {}\nfunc List() {}\n",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(source), 0600); err != nil {
			t.Fatal(err)
		}
	}
	service := &editorService{projectRoot: root, symbolCache: make(map[string]editorSymbolLocation)}
	symbols := []string{"#api.Show", "api.Show", "", "api.List", "api.Absent"}
	path := os.Getenv("PATH")
	t.Setenv("PATH", t.TempDir())
	for _, status := range service.validateSymbols(symbols) {
		if status.Exists {
			t.Fatalf("unexpected result without Go: %v", status)
		}
	}
	t.Setenv("PATH", path)
	want := []editorSymbolStatus{{"api.Show", true}, {"api.List", true}, {"api.Absent", false}}
	if got := service.validateSymbols(symbols); !slices.Equal(got, want) {
		t.Fatalf("retry returned %v, want %v", got, want)
	}
	t.Setenv("PATH", t.TempDir())
	if got := service.validateSymbols(symbols); !slices.Equal(got, want) {
		t.Fatalf("cached results = %v, want %v", got, want)
	}
}

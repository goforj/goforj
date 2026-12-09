package testkit

import (
	"os"
	"path/filepath"
	"testing"
)

// TestFindRepoRootDistinguishesFrameworkCheckout prevents a Project with a cmd/forj binary from replacing the framework module.
func TestFindRepoRootDistinguishesFrameworkCheckout(t *testing.T) {
	root := t.TempDir()
	consumer := filepath.Join(root, "consumer")
	for _, dir := range []string{root, consumer} {
		if err := os.MkdirAll(filepath.Join(dir, "cmd", "forj"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(consumer, "go.mod"), []byte("module example.com/consumer\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, ok := findRepoRoot(consumer); ok {
		t.Fatalf("selected the consumer as a framework checkout: %q", got)
	}
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module github.com/goforj/goforj\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, ok := findRepoRoot(consumer); !ok || got != root {
		t.Fatalf("framework checkout = %q, %t, want %q", got, ok, root)
	}
}

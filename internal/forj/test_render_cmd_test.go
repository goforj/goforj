package forj

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestCompleteRenderMigration protects both directions even though the health test only runs Up.
func TestCompleteRenderMigration(t *testing.T) {
	dir := t.TempDir()
	pattern := filepath.Join(dir, "*_create_sessions.go")
	path := filepath.Join(dir, "001_create_sessions.go")
	const up = "func (CreateSessions) Up(s *schema.Editor) {\n}\n"
	const down = "func (CreateSessions) Down(s *schema.Editor) {\n}\n"
	if err := completeRenderMigration(pattern); err == nil {
		t.Fatal("accepted a missing migration")
	}
	for _, source := range []string{up, down, up + up + down, up + down + down} {
		if err := os.WriteFile(path, []byte(source), 0644); err != nil {
			t.Fatal(err)
		}
		if err := completeRenderMigration(pattern); err == nil {
			t.Fatalf("accepted malformed scaffold %s", source)
		}
	}
	if err := os.WriteFile(path, []byte(up+down), 0644); err != nil {
		t.Fatal(err)
	}
	if err := completeRenderMigration(pattern); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `s.CreateTable("smoke_sessions", schema.ID("id"))`) ||
		!strings.Contains(string(body), `s.DropTable("smoke_sessions")`) {
		t.Fatalf("incomplete migration:\n%s", body)
	}
	if err := os.WriteFile(filepath.Join(dir, "002_create_sessions.go"), []byte(up+down), 0644); err != nil {
		t.Fatal(err)
	}
	if err := completeRenderMigration(pattern); err == nil {
		t.Fatal("accepted multiple migrations")
	}
}

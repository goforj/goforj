package makecmd

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "github.com/glebarez/go-sqlite"
	"github.com/goforj/goforj/makecmd/internal/makertest"
)

// TestModelCmdOpensDatabaseOnRun keeps App construction independent of database availability.
func TestModelCmdOpensDatabaseOnRun(t *testing.T) {
	want := errors.New("connection unavailable")
	calls := 0
	cmd := NewModelCmd(func() (*sql.DB, string, error) {
		calls++
		return nil, "", want
	})
	if calls != 0 {
		t.Fatal("creating the command opened a database connection")
	}
	if err := cmd.Run(); !errors.Is(err, want) || calls != 1 {
		t.Fatalf("Run() returned %v after %d connection attempts", err, calls)
	}
}

// TestModelCmdRequiresCurrentScaffoldForNewRepositories preserves source and wiring during partial upgrades.
func TestModelCmdRequiresCurrentScaffoldForNewRepositories(t *testing.T) {
	t.Chdir(t.TempDir())
	sqlDB, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if _, err := sqlDB.Exec("CREATE TABLE widgets (id INTEGER PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	makertest.WriteFile(t, "go.mod", "module example.com/shop\n")
	cmd := NewModelCmd(func() (*sql.DB, string, error) { return sqlDB, "sqlite", nil })
	cmd.Table = "widgets"
	cmd.Output = filepath.Join("internal", "models")
	path := filepath.Join("internal", "resources", "database", "connections.go")
	for _, tc := range []struct{ source, want string }{
		{"", "forj render"},
		{"package database\ntype Connections struct{}\n", "forj render"},
		{"package", "inspect database scaffold"},
	} {
		if tc.source != "" {
			makertest.WriteFile(t, path, tc.source)
		}
		if err := cmd.Run(); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("Run() = %v, want %q", err, tc.want)
		}
		makertest.AssertMissing(t, filepath.Join("internal", "models", "widget.go"))
		makertest.AssertMissing(t, filepath.Join("app", "wire", "inject_repositories_app.go"))
	}
}

// writeTempConfig writes config content and returns the file path.
func writeTempConfig(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, ".db-relationships.yaml")
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return path
}

func TestParseRelationshipConfigInvalidArrow(t *testing.T) {
	path := writeTempConfig(t, "posts:\n  - \"1-many id posts:user_id\"\n")
	cmd := &ModelCmd{Config: path}
	if _, err := cmd.parseRelationshipConfig(); err == nil {
		t.Fatalf("expected invalid arrow error")
	}
}

func TestParseRelationshipConfigInvalidPolyKeys(t *testing.T) {
	path := writeTempConfig(t, "posts:\n  - \"poly commentable_id->comments:id as Commentable\"\n")
	cmd := &ModelCmd{Config: path}
	if _, err := cmd.parseRelationshipConfig(); err == nil {
		t.Fatalf("expected invalid polymorphic keys error")
	}
}

func TestParseRelationshipConfigInvalidVia(t *testing.T) {
	path := writeTempConfig(t, "users:\n  - \"many-many id->roles:id via user_roles\"\n")
	cmd := &ModelCmd{Config: path}
	if _, err := cmd.parseRelationshipConfig(); err == nil {
		t.Fatalf("expected invalid join clause error")
	}
}

func TestModelPackageNamesUseCompactLowercaseSegments(t *testing.T) {
	cmd := &ModelCmd{Package: "BillingPortal"}
	if got := cmd.outputDir(); got != filepath.Join("internal", "billingportal") {
		t.Fatalf("model output dir = %q, want internal/billingportal", got)
	}
	if got := cmd.packageName(); got != "billingportal" {
		t.Fatalf("model package name = %q, want billingportal", got)
	}
}

func TestModelCmdRemoveDeletesFileAndRepositoryWiring(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)

	makertest.WriteFile(t, "go.mod", "module example.com/testapp\n\ngo 1.24\n")
	makertest.WriteFile(t, filepath.Join("internal", "models", "widget.go"), `package models

type Widget struct{}

func NewWidgetRepo() *WidgetRepo {
	return &WidgetRepo{}
}

type WidgetRepo struct{}
`)
	if err := writeRepositorySetFile(filepath.Join("wire", "inject_repositories_app.go"), map[string]string{
		"github.com/goforj/wire":              "",
		"example.com/testapp/internal/models": "",
	}, []string{"models.NewWidgetRepo"}, true); err != nil {
		t.Fatalf("write repository set: %v", err)
	}

	cmd := &ModelCmd{Table: "widgets", Output: "./internal/models", Remove: true}
	if err := cmd.remove(); err != nil {
		t.Fatalf("remove model: %v", err)
	}

	makertest.AssertMissing(t, filepath.Join("internal", "models", "widget.go"))
	makertest.AssertNotContains(t, filepath.Join("wire", "inject_repositories_app.go"), []string{
		`"example.com/testapp/internal/models"`,
		"models.NewWidgetRepo",
	})
}

func TestModelCmdUsesActiveAppForRepositoryWiring(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	t.Setenv("FORJ_APP", "reporting")

	makertest.WriteFile(t, "go.mod", "module example.com/testapp\n\ngo 1.24\n")
	if err := writeRepositorySetFile(filepath.Join("app", "wire", "inject_repositories_app.go"), map[string]string{
		"github.com/goforj/wire": "",
	}, nil, true); err != nil {
		t.Fatalf("write default repository set: %v", err)
	}
	if err := writeRepositorySetFile(filepath.Join("app", "reporting", "wire", "inject_repositories_app.go"), map[string]string{
		"github.com/goforj/wire": "",
	}, nil, true); err != nil {
		t.Fatalf("write target repository set: %v", err)
	}

	cmd := &ModelCmd{Table: "widgets", Output: "./internal/models"}
	if err := cmd.ensureRepositoryProvider("Widget"); err != nil {
		t.Fatalf("ensure targeted repository provider: %v", err)
	}

	makertest.AssertContains(t, filepath.Join("app", "reporting", "wire", "inject_repositories_app.go"), []string{
		`"example.com/testapp/internal/models"`,
		"models.NewWidgetRepo",
	})
	makertest.AssertNotContains(t, filepath.Join("app", "wire", "inject_repositories_app.go"), []string{
		`"example.com/testapp/internal/models"`,
		"models.NewWidgetRepo",
	})
}

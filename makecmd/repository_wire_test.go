package makecmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUpdateRepositorySetAddsRepo(t *testing.T) {
	src := `package wire

import "github.com/goforj/wire"

var repositorySet = wire.NewSet()
`
	dir := t.TempDir()
	path := filepath.Join(dir, "inject_repositories_app.go")
	if err := os.WriteFile(path, []byte(src), 0644); err != nil {
		t.Fatalf("write failed: %v", err)
	}

	changed, err := updateRepositorySet(path, "example.com/test/internal/models", "models", "NewUserRepo")
	if err != nil {
		t.Fatalf("update failed: %v", err)
	}
	if !changed {
		t.Fatalf("expected repositorySet to be updated")
	}

	changed, err = updateRepositorySet(path, "example.com/test/internal/models", "models", "NewUserRepo")
	if err != nil {
		t.Fatalf("second update failed: %v", err)
	}
	if changed {
		t.Fatalf("expected idempotent update to be a no-op")
	}

	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read failed: %v", err)
	}
	if string(contents) == src {
		t.Fatalf("expected repositorySet to be updated")
	}
	if !containsRepoCtor(string(contents), "models.NewUserRepo") {
		t.Fatalf("expected models.NewUserRepo to be present")
	}
	if !strings.Contains(string(contents), "repositorySetPlaceholder") {
		t.Fatalf("expected placeholder to be present")
	}
}

func TestUpdateRepositorySetCreatesFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "wire", "inject_repositories_app.go")

	changed, err := updateRepositorySet(path, "example.com/test/internal/models", "models", "NewUserRepo")
	if err != nil {
		t.Fatalf("update failed: %v", err)
	}
	if !changed {
		t.Fatalf("expected repositorySet to be created")
	}

	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read failed: %v", err)
	}
	if !containsRepoCtor(string(contents), "models.NewUserRepo") {
		t.Fatalf("expected models.NewUserRepo to be present")
	}
	if !strings.Contains(string(contents), "repositorySetPlaceholder") {
		t.Fatalf("expected placeholder to be present")
	}
}

// containsRepoCtor checks whether the generated Wire set still includes a repository.
func containsRepoCtor(src, ctor string) bool {
	return strings.Contains(src, ctor)
}

// updateRepositorySet exercises publication as well as the repository planner.
func updateRepositorySet(path, repoImportPath, repoPackage, repoCtor string) (bool, error) {
	var plan makerPlan
	changed, err := plan.updateRepositorySet(path, repoImportPath, repoPackage, repoCtor, false)
	if err != nil {
		return false, err
	}
	return changed, plan.apply()
}

// updateModelFile applies planned model edits before the existing source assertions.
func updateModelFile(path string, def ModelDefinition) error {
	var plan makerPlan
	if err := plan.updateModelFile(path, def); err != nil {
		return err
	}
	return plan.apply()
}

// TestRepositoryPlanPreservesOwnerCode checks that custom providers and aliases survive both operations.
func TestRepositoryPlanPreservesOwnerCode(t *testing.T) {
	t.Chdir(t.TempDir())
	const path = "repositories.go"
	const source = `package wire
import (
 "github.com/goforj/wire"
 blog "example.com/test/internal/models"
)
// Keep this custom set.
var repositorySet = wire.NewSet(
 customProvider,
 blog.NewAuthorRepo,
 wire.Value("custom"),
)
func customProvider() int { return 1 }
`
	if err := os.WriteFile(path, []byte(source), 0644); err != nil {
		t.Fatal(err)
	}
	for _, remove := range []bool{false, true} {
		var plan makerPlan
		changed, err := plan.updateRepositorySet(path, "example.com/test/internal/models", "models", "NewPostRepo", remove)
		if err != nil || !changed {
			t.Fatalf("plan: %v, %v", changed, err)
		}
		if err := plan.apply(); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "blog.NewPostRepo") == remove {
			t.Fatal(string(data))
		}
		for _, want := range []string{"// Keep this custom set.", "customProvider,", "blog.NewAuthorRepo", `wire.Value("custom")`, "func customProvider() int"} {
			if !strings.Contains(string(data), want) {
				t.Fatalf("lost %q in %s", want, data)
			}
		}
	}
}

// TestRepositorySetLayout keeps repeated model generation readable, including sets written by older makers.
func TestRepositorySetLayout(t *testing.T) {
	const importPath = "example.com/test/internal/lantern"
	const packed = `package wire

import (
	"github.com/goforj/wire"
	"example.com/test/internal/lantern"
)

var other = wire.NewSet(first, second)
var repositorySet = wire.NewSet(
	wire.Value("keep, this"), // custom provider
	lantern.NewTicketRepo, lantern.NewDepartmentRepo)
`
	for _, tc := range []struct {
		name, source, prefix string
	}{
		{"new", emptyRepositorySet, "\twire.Value(repositorySetPlaceholder{}),\n"},
		{"empty", "package wire\nimport \"github.com/goforj/wire\"\nvar repositorySet = wire.NewSet()\n", "\twire.Value(repositorySetPlaceholder{}),\n"},
		{"packed", packed, "\twire.Value(\"keep, this\"), // custom provider\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "repositories.go")
			if err := os.WriteFile(path, []byte(tc.source), 0644); err != nil {
				t.Fatal(err)
			}
			if tc.source == packed {
				changed, err := updateRepositorySet(path, importPath, "lantern", "NewTicketRepo")
				if err != nil || !changed {
					t.Fatalf("regenerating a packed provider should repair its layout: %v", err)
				}
			}
			for _, name := range []string{"Ticket", "Department", "Staff", "Membership", "Entry", "Attachment", "Delivery", "Export"} {
				if _, err := updateRepositorySet(path, importPath, "lantern", "New"+name+"Repo"); err != nil {
					t.Fatal(err)
				}
			}
			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			want := "var repositorySet = wire.NewSet(\n" + tc.prefix + `	lantern.NewTicketRepo,
	lantern.NewDepartmentRepo,
	lantern.NewStaffRepo,
	lantern.NewMembershipRepo,
	lantern.NewEntryRepo,
	lantern.NewAttachmentRepo,
	lantern.NewDeliveryRepo,
	lantern.NewExportRepo,
)`
			if !strings.Contains(string(got), want) || (tc.source == packed && !strings.Contains(string(got), "wire.NewSet(first, second)")) {
				t.Fatalf("unexpected provider layout:\n%s", got)
			}
		})
	}
}

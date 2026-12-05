package forj

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/goforj/goforj/project"
)

// TestResourceMigrationSeparatesMixedEventsAndMail protects owner imports and in-package references.
func TestResourceMigrationSeparatesMixedEventsAndMail(t *testing.T) {
	const module = "example.com/shop"
	const eventbus = module + "/internal/resources/eventbus"
	eventNames := map[string]bool{"Manager": true, "Bus": true, "NewManager": true, "DriverInproc": true}
	moves := resourceImportMoves(module, []string{"events", "mail", "caches"}, eventNames)
	for _, test := range []struct {
		name, source, fallback string
		want                   []string
	}{
		{
			name: "mixed events and existing alias",
			source: `package billing
import record "example.com/shop/internal/events"
import "example.com/shop/internal/eventbus"
func observe(v *record.Manager, payload record.Payment, a eventbus.App) record.Bus { return v.Default() }
`,
			want: []string{`record "example.com/shop/internal/events"`, `eventbus2 "example.com/shop/internal/resources/eventbus"`, "payload record.Payment", "*eventbus2.Manager", "eventbus2.Bus"},
		},
		{
			name: "same package references",
			source: `package events
func owner(manager *Manager) Bus { return manager.Default() }
var _ = Bus.Start
`,
			fallback: eventbus,
			want:     []string{`"example.com/shop/internal/resources/eventbus"`, "*eventbus.Manager", "eventbus.Bus.Start"},
		},
		{
			name: "tagged map keys and struct fields",
			source: `//go:build integrationprobe

package events

type config struct{ DriverInproc int }
type namedMap map[int]int

var _ = map[int]int{DriverInproc: 1}
var _ = namedMap{DriverInproc: 2}
var _ = []int{DriverInproc: 3}
var _ = config{DriverInproc: 4}
`,
			fallback: eventbus,
			want: []string{"//go:build integrationprobe", "eventbus.DriverInproc: 1",
				"eventbus.DriverInproc: 2", "eventbus.DriverInproc: 3", "config{DriverInproc: 4}"},
		},
		{
			name: "auth and resource mail",
			source: `package wire
import "example.com/shop/internal/auth"
import "example.com/shop/internal/mail"
func register(manager *mail.Manager) auth.Delivery { return mail.NewAuthDelivery(manager) }
`,
			want: []string{`"example.com/shop/internal/resources/mail"`, "*mail.Manager", "auth.NewAuthDelivery(manager)"},
		},
		{
			name: "owner shadowing",
			source: `package billing
import "example.com/shop/internal/events"
func record(payload events.Payment) {}
func owner(events Custom) { events.Manager() }
`,
			want: []string{`"example.com/shop/internal/events"`, "events.Manager()"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			result, err := rewriteResourceImports("owner.go", []byte(test.source), moves, test.fallback, eventNames)
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range test.want {
				if !bytes.Contains(result, []byte(want)) {
					t.Errorf("missing %q in:\n%s", want, result)
				}
			}
			if strings.Count(string(result), `"example.com/shop/internal/auth"`) > 1 {
				t.Fatalf("rewriting added a duplicate auth import:\n%s", result)
			}
		})
	}
}

// TestResourceMigrationDeclinesAmbiguousImports verifies uncertainty produces a reviewable conflict.
func TestResourceMigrationDeclinesAmbiguousImports(t *testing.T) {
	moves := resourceImportMoves("example.com/shop", []string{"events"}, nil)
	for _, name := range []string{".", "_"} {
		source := []byte("package app\nimport " + name + " \"example.com/shop/internal/events\"\n")
		if _, err := rewriteResourceImports("app.go", source, moves, "", nil); err == nil {
			t.Fatalf("accepted %q import of the mixed package", name)
		}
	}
}

// TestResourceMigrationDeclinesAmbiguousLiteralKeys prevents publishing an unresolved tagged package reference.
func TestResourceMigrationDeclinesAmbiguousLiteralKeys(t *testing.T) {
	source := []byte("package events\nvar _ = externalType{DriverInproc: 1}\n")
	_, err := rewriteResourceImports("owner.go", source, nil, "example.com/shop/internal/resources/eventbus", map[string]bool{"DriverInproc": true})
	if err == nil || !strings.Contains(err.Error(), "cannot classify literal key DriverInproc") {
		t.Fatalf("ambiguous literal key: %v", err)
	}
}

// TestRenameMigratedEventPackage preserves source outside of the package clause.
func TestRenameMigratedEventPackage(t *testing.T) {
	for _, test := range []struct {
		old, new string
	}{
		{"events", "eventbus"},
		{"events_test", "eventbus_test"},
		{"unrelated", ""},
		{"", ""},
	} {
		source := []byte("//go:build smoke\n\npackage " + test.old + "\n\n// Owner extension.\n")
		got, err := renameMigratedEventPackage("bus_transport.go", source)
		if test.new == "" {
			if err == nil {
				t.Fatalf("accepted invalid package clause %q", source)
			}
			continue
		}
		want := bytes.Replace(source, []byte("package "+test.old), []byte("package "+test.new), 1)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("package rename = %q, %v; want %q", got, err, want)
		}
	}
}

// TestRefreshMigratedEventReadme updates stock examples and keeps owner edits.
func TestRefreshMigratedEventReadme(t *testing.T) {
	const template = "internal/resources/eventbus/README.md.tmpl"
	config := project.Config{ResourceLayout: project.FlatResourceLayout}
	stock, err := renderResourceMigrationTemplate(template, &config)
	if err != nil {
		t.Fatal(err)
	}
	for _, customized := range []bool{false, true} {
		source := bytes.Clone(stock)
		if customized {
			source = append(source, []byte("\nApplication notes.\n")...)
		}
		destination := filepath.Join(t.TempDir(), "README.md")
		if err := os.WriteFile(destination, source, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := refreshMigratedEventReadme(destination, template, config); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(destination)
		if err != nil {
			t.Fatal(err)
		}
		if customized && !bytes.Equal(got, source) {
			t.Fatal("customized README changed")
		}
		if !customized && (!bytes.Contains(got, []byte("eventbus.NewManager()")) ||
			!bytes.Contains(got, []byte("internal/resources/eventbus/manager_gen.go"))) {
			t.Fatal("generated README still references the legacy bus")
		}
	}
}

// TestResourceMigrationMarkerPreservesOwnerYAML verifies both legacy identities round-trip with owner settings intact.
func TestResourceMigrationMarkerPreservesOwnerYAML(t *testing.T) {
	tests := []struct{ before, after string }{
		{"{render: {components: []}}\n", "{resource_layout: resources-v1, render: {components: []}}\n"},
		{"# Owner note\nrender: {components: []}\n", "# Owner note\nresource_layout: resources-v1\nrender: {components: []}\n"},
		{"---\r\nrender: {components: []}\r\n", "---\r\nresource_layout: resources-v1\r\nrender: {components: []}\r\n"},
		{"resource_layout: 'flat' # retained\nrender: {components: []}\n", "resource_layout: 'resources-v1' # retained\nrender: {components: []}\n"},
	}
	for _, test := range tests {
		got, err := replaceResourceLayoutYAML([]byte(test.before))
		if err != nil || string(got) != test.after {
			t.Fatalf("marker rewrite = %q, %v; want %q", got, err, test.after)
		}
	}
}

// TestResourceMigrationRejectsSymlinkedGoSource verifies staging cannot hide live Go source.
func TestResourceMigrationRejectsSymlinkedGoSource(t *testing.T) {
	root := t.TempDir()
	const config = "render: {components: []}\n"
	writeResourceMigrationFixture(t, root, ".goforj.yml", config)
	writeResourceMigrationFixture(t, root, "owner.txt", "package shop\n")
	if err := os.Symlink("owner.txt", filepath.Join(root, "owner.go")); err != nil {
		t.Skipf("cannot create symlinks: %v", err)
	}
	err := migrateResourceLayout(root, true, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "symlinked Go source owner.go") {
		t.Fatalf("migration of symlinked Go source: %v", err)
	}
	source, err := os.ReadFile(filepath.Join(root, ".goforj.yml"))
	if err != nil || string(source) != config {
		t.Fatalf("project configuration after rejected migration = %q, %v", source, err)
	}
	if err := project.CheckResourceMigration(root); err != nil {
		t.Fatal(err)
	}
}

// TestResourceMigrationKeepsStorageForData verifies the excluded directory cannot hide build inputs.
func TestResourceMigrationKeepsStorageForData(t *testing.T) {
	for _, test := range []struct {
		name, contents string
		reject         bool
	}{
		{"storage/uploads/example.txt", "application data", false},
		{"storage/tooling/main.go", "package tooling\n", true},
		{"storage/tooling/go.mod", "module example.com/tooling\n", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			root, stage := t.TempDir(), t.TempDir()
			writeResourceMigrationFixture(t, root, test.name, test.contents)
			initial, err := copyResourceMigrationProject(root, stage)
			if test.reject {
				if err == nil || !strings.Contains(err.Error(), test.name) {
					t.Fatalf("staging accepted a build input outside validation: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(initial) != 0 {
				t.Fatalf("staging copied application data: %v", initial)
			}
			if _, err := os.Stat(filepath.Join(stage, "storage")); !os.IsNotExist(err) {
				t.Fatalf("staging retained the application data directory: %v", err)
			}
		})
	}
}

// TestStageResourceMigrationUpdatesMakerDatabaseStubs keeps tagged model tests usable after migration.
func TestStageResourceMigrationUpdatesMakerDatabaseStubs(t *testing.T) {
	root := t.TempDir()
	writeResourceMigrationFixture(t, root, ".goforj.yml", "render: {components: []}\n")
	const legacy = `package makecmd

import "path/filepath"

// Owner test note.
func stub(dir string) string {
	return filepath.Join(dir, "internal", "database", "connections.go")
}
`
	var fixtures []string
	for _, driver := range []string{"mysql", "postgres", "sqlite"} {
		name := filepath.Join("internal", "makecmd", "make_model_"+driver+"_integration_test.go")
		fixtures = append(fixtures, name)
		writeResourceMigrationFixture(t, root, name, legacy)
	}
	changed, err := stageResourceMigration(root, project.Config{GoModuleName: "example.com/shop"})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range fixtures {
		source, err := os.ReadFile(filepath.Join(root, name))
		want := strings.Replace(legacy, `"internal", "database"`, `"internal", "resources", "database"`, 1)
		if err != nil || string(source) != want || !changed[name] {
			t.Errorf("migrated %s = %q, %v, changed = %v", name, source, err, changed[name])
		}
	}
}

// TestResourceMigrationPublicationChecksConcurrentEdits checks that a stale plan cannot advance the identity.
func TestResourceMigrationPublicationChecksConcurrentEdits(t *testing.T) {
	live, stage := t.TempDir(), t.TempDir()
	writeResourceMigrationFixture(t, live, ".goforj.yml", "render: {components: []}\n")
	writeResourceMigrationFixture(t, live, "app.go", "package shop\n")
	initial, err := copyResourceMigrationProject(live, stage)
	if err != nil {
		t.Fatal(err)
	}
	writeResourceMigrationFixture(t, stage, "app.go", "package shop\nvar Staged = true\n")
	if err := writeResourceLayoutMarker(stage); err != nil {
		t.Fatal(err)
	}
	changes, err := resourceMigrationChanges(stage, initial, map[string]bool{"app.go": true, ".goforj.yml": true})
	if err != nil {
		t.Fatal(err)
	}
	writeResourceMigrationFixture(t, live, "app.go", "package shop\nvar Owner = true\n")
	if err := publishResourceMigration(live, stage, changes); err == nil {
		t.Fatal("published an obsolete migration")
	}
	config, err := project.LoadProjectConfigAt(live)
	if err != nil || config.ResourceLayout != "" {
		t.Fatalf("layout advanced without publication: %v, %v", config, err)
	}
	source, err := os.ReadFile(filepath.Join(live, "app.go"))
	if err != nil || !strings.Contains(string(source), "Owner = true") {
		t.Fatalf("owner edit lost: %s, %v", source, err)
	}
	if err := project.CheckResourceMigration(live); err != nil {
		t.Fatal(err)
	}
}

// writeResourceMigrationFixture creates only the files owned by a test Project.
func writeResourceMigrationFixture(t *testing.T, root, name, contents string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestResourceMigrationRecoveryRestoresModesAndIdentity simulates a process interruption after publication.
func TestResourceMigrationRecoveryRestoresModesAndIdentity(t *testing.T) {
	live, stage := t.TempDir(), t.TempDir()
	const owner = "package shop\nconst Local = true\n"
	writeResourceMigrationFixture(t, live, ".goforj.yml", "render: {components: []}\n")
	writeResourceMigrationFixture(t, live, "app.go", owner)
	initial, err := copyResourceMigrationProject(live, stage)
	if err != nil {
		t.Fatal(err)
	}
	writeResourceMigrationFixture(t, stage, "app.go", "package shop\nconst Moved = true\n")
	if err := writeResourceLayoutMarker(stage); err != nil {
		t.Fatal(err)
	}
	changes, err := resourceMigrationChanges(stage, initial, map[string]bool{"app.go": true, ".goforj.yml": true})
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := json.Marshal(changes)
	if err != nil {
		t.Fatal(err)
	}
	for index, change := range changes {
		before, err := os.ReadFile(filepath.Join(live, change.Path))
		if err != nil {
			t.Fatal(err)
		}
		writeResourceMigrationFixture(t, live, resourceJournalFile("before", index), string(before))
		after, err := os.ReadFile(filepath.Join(stage, change.Path))
		if err != nil {
			t.Fatal(err)
		}
		writeResourceMigrationFixture(t, live, change.Path, string(after))
	}
	writeResourceMigrationFixture(t, live, filepath.Join(project.ResourceMigrationJournal, "manifest.json"), string(manifest))
	writeResourceMigrationFixture(t, live, filepath.Join(project.ResourceMigrationJournal, "pid"), strconv.Itoa(os.Getpid()))
	if err := recoverResourceMigration(live); err == nil {
		t.Fatal("recovery raced the applying process")
	}
	if err := os.Remove(filepath.Join(live, project.ResourceMigrationJournal, "pid")); err != nil {
		t.Fatal(err)
	}
	if err := recoverResourceMigration(live); err != nil {
		t.Fatal(err)
	}
	restored, err := os.ReadFile(filepath.Join(live, "app.go"))
	if err != nil || string(restored) != owner {
		t.Fatalf("restored %q, %v", restored, err)
	}
	config, err := project.LoadProjectConfigAt(live)
	if err != nil || config.ResourceLayout != "" {
		t.Fatalf("layout was not restored: %v, %v", config, err)
	}
}

// TestValidateStagedResourcesCompilesOwnerTests prevents publishing a migration with broken tests.
func TestValidateStagedResourcesCompilesOwnerTests(t *testing.T) {
	stage := t.TempDir()
	writeResourceMigrationFixture(t, stage, ".goforj.yml", "resource_layout: resources-v1\nrender: {components: []}\n")
	writeResourceMigrationFixture(t, stage, "go.mod", "module example.com/shop\n\ngo 1.27.0\n")
	writeResourceMigrationFixture(t, stage, "app.go", "package shop\n")
	writeResourceMigrationFixture(t, stage, "app_test.go", "package shop\nvar _ = Unresolved\n")
	err := validateStagedResources(stage, stage, map[string]bool{})
	if err == nil || !strings.Contains(err.Error(), "go test -mod=readonly -c") || !strings.Contains(err.Error(), "undefined: Unresolved") {
		t.Fatalf("staged test compilation: %v", err)
	}
}

// TestResourceMigrationRecoveryHandlesReservationAndCleanup covers absent manifests before and after publication.
func TestResourceMigrationRecoveryHandlesReservationAndCleanup(t *testing.T) {
	for _, published := range []bool{false, true} {
		root := t.TempDir()
		active := filepath.Join(root, project.ResourceMigrationJournal)
		if err := os.Mkdir(active, 0o700); err != nil {
			t.Fatal(err)
		}
		layout := "render: {components: []}\n"
		if published {
			writeResourceMigrationFixture(t, root, resourceJournalFile("before", 0), layout)
			layout = "resource_layout: resources-v1\n" + layout
		}
		writeResourceMigrationFixture(t, root, ".goforj.yml", layout)
		for range 2 {
			if err := recoverResourceMigration(root); err != nil {
				t.Fatal(err)
			}
			if err := project.CheckResourceMigration(root); err != nil {
				t.Fatal(err)
			}
		}
		source, err := os.ReadFile(filepath.Join(root, ".goforj.yml"))
		if err != nil || string(source) != layout {
			t.Fatalf("layout after journal cleanup = %q, %v", source, err)
		}
	}
}

// TestNamespacedDisabledResourceResidueRefusesBeforeMutation keeps disabled facilities from silently retaining source.
func TestNamespacedDisabledResourceResidueRefusesBeforeMutation(t *testing.T) {
	root := t.TempDir()
	writeResourceMigrationFixture(t, root, ".goforj.yml", "resource_layout: resources-v1\nrender: {components: [cli]}\n")
	writeResourceMigrationFixture(t, root, "internal/resources/mail/manager_gen.go", "package mail\n")
	renderer := unitProjectRenderer(t)
	err := renderer.Render(ComponentRenderInput{root: root, renderAll: true})
	if err == nil || !strings.Contains(err.Error(), "cannot disable Mail while generated resource artifact internal/resources/mail/manager_gen.go exists") {
		t.Fatalf("disabled Mail transition: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); !os.IsNotExist(err) {
		t.Fatalf("renderer wrote go.mod before rejecting stale resources: %v", err)
	}
}

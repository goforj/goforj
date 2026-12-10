package forj

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"go/format"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/goforj/goforj/internal/generate"
	"github.com/goforj/goforj/internal/testkit"
	"github.com/goforj/goforj/project"
)

// TestResourceMigrationSeparatesMixedEventsAndMail protects owner imports and in-package references.
func TestResourceMigrationSeparatesMixedEventsAndMail(t *testing.T) {
	const module = "example.com/shop"
	const eventbus = module + "/internal/resources/eventbus"
	eventNames := map[string]string{"Manager": eventbus, "Bus": eventbus, "NewManager": eventbus, "DriverInproc": eventbus}
	moves := map[string]resourceImportMove{
		module + "/internal/events": {resource: module + "/internal/events", splitNames: eventNames},
		module + "/internal/mail": {resource: module + "/internal/resources/mail", splitNames: map[string]string{
			"AuthDelivery": module + "/internal/auth", "NewAuthDelivery": module + "/internal/auth",
		}},
	}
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
			var samePackageNames map[string]string
			if test.fallback != "" {
				samePackageNames = eventNames
			}
			result, err := rewriteResourceImports("owner.go", []byte(test.source), moves, samePackageNames)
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
	const events = "example.com/shop/internal/events"
	moves := map[string]resourceImportMove{events: {
		resource: events, splitNames: map[string]string{"Manager": "example.com/shop/internal/resources/eventbus"},
	}}
	for _, name := range []string{".", "_"} {
		source := []byte("package app\nimport " + name + " \"example.com/shop/internal/events\"\n")
		if _, err := rewriteResourceImports("app.go", source, moves, nil); err == nil {
			t.Fatalf("accepted %q import of the mixed package", name)
		}
	}
}

// TestResourceMigrationDeclinesAmbiguousLiteralKeys prevents publishing an unresolved tagged package reference.
func TestResourceMigrationDeclinesAmbiguousLiteralKeys(t *testing.T) {
	source := []byte("package events\nvar _ = externalType{DriverInproc: 1}\n")
	_, err := rewriteResourceImports("owner.go", source, nil, map[string]string{"DriverInproc": "example.com/shop/internal/resources/eventbus"})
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

// TestResourceMigrationMarkerPreservesOwnerYAML keeps owner settings when the redundant key is removed.
func TestResourceMigrationMarkerPreservesOwnerYAML(t *testing.T) {
	tests := []struct{ before, after string }{
		{"{render: {components: []}}\n", "{render: {components: []}}\n"},
		{"{resource_layout: resources-v1, render: {components: []}}\n", "{render: {components: []}}\n"},
		{"{render: {components: []}, resource_layout: flat}\n", "{render: {components: []}}\n"},
		{"{project_name: Café, resource_layout: \"resources-v1\", render: {components: []}}\n", "{project_name: Café, render: {components: []}}\n"},
		{"{resource_layout: flat # Owner note\n  , render: {components: []}}\n", "{# Owner note\n  render: {components: []}}\n"},
		{"{project_name: Original, resource_layout: resources-v1 # Owner note\n}\n", "{project_name: Original # Owner note\n}\n"},
		{"---\r\nresource_layout: resources-v1\r\nrender: {components: []}\r\n", "---\r\nrender: {components: []}\r\n"},
		{"resource_layout: 'flat' # Owner note\nrender: {components: []}\n", "# Owner note\nrender: {components: []}\n"},
		{"resource_layout:\n  flat\nrender: {components: []}\n", "render: {components: []}\n"},
		{"resource_layout: # Key note\r\n  # Owner note\r\n  'resources-v1' # Value note\r\nrender: {components: []}\r\n",
			"# Key note\r\n  # Owner note\r\n  # Value note\r\nrender: {components: []}\r\n"},
		{"resource_layout: >- # Owner note\n  resources-v1\n\nrender: {components: []}\n", "# Owner note\n\nrender: {components: []}\n"},
		{"resource_layout: !!str >- # Owner note\n  resources-v1\nproject_name: Example\n", "# Owner note\nproject_name: Example\n"},
		{"resource_layout: !!str |-\r\n  resources-v1\r\nrender: {components: []}\r\n", "render: {components: []}\r\n"},
		{"{resource_layout: # Owner note\n  flat, render: {components: []}}\n", "{ # Owner note\n  render: {components: []}}\n"},
		{"---\r\nresource_layout:\r\n  flat\r\n...\r\n", "---\r\n{}\r\n...\r\n"},
	}
	for _, test := range tests {
		got, err := removeResourceLayoutYAML([]byte(test.before))
		if err != nil || string(got) != test.after {
			t.Fatalf("marker rewrite = %q, %v; want %q", got, err, test.after)
		}
	}
}

// TestResourceMigrationRejectsSymlinkedGoSource verifies staging cannot hide live Go source.
func TestResourceMigrationRejectsSymlinkedGoSource(t *testing.T) {
	root := t.TempDir()
	const config = "resource_layout: flat\nrender: {components: []}\n"
	writeResourceMigrationFixture(t, root, ".goforj.yml", config)
	writeResourceMigrationFixture(t, root, "owner.txt", "package shop\n")
	if err := os.Symlink("owner.txt", filepath.Join(root, "owner.go")); err != nil {
		t.Skipf("cannot create symlinks: %v", err)
	}
	err := migrateResourceLayout(root, true, false, io.Discard)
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
		{"_data/sqlite/app.db", "database bytes", false},
		{"_data/tool/main.go", "package main\n", true},
		{"bin/app", "compiled binary", false},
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
			directory, _, _ := strings.Cut(test.name, "/")
			if _, err := os.Stat(filepath.Join(stage, directory)); !os.IsNotExist(err) {
				t.Fatalf("staging retained the application data directory: %v", err)
			}
		})
	}
}

// TestStageResourceMigrationUpdatesMakerDatabaseStubs keeps tagged model tests usable after migration.
func TestStageResourceMigrationUpdatesMakerDatabaseStubs(t *testing.T) {
	root := t.TempDir()
	writeResourceMigrationFixture(t, root, ".goforj.yml", "render: {components: []}\n")
	writeResourceMigrationFixture(t, root, "internal/database/connections.go", "// Code generated by GoForj CLI. DO NOT EDIT.\npackage database\n")
	writeResourceMigrationFixture(t, root, "internal/database/connections_gen.go",
		"// Code generated by forj generate --db. DO NOT EDIT.\npackage database\n")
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
	writeResourceMigrationFixture(t, live, ".goforj.yml", "resource_layout: flat\nrender: {components: []}\n")
	writeResourceMigrationFixture(t, live, "app.go", "package shop\n")
	initial, err := copyResourceMigrationProject(live, stage)
	if err != nil {
		t.Fatal(err)
	}
	writeResourceMigrationFixture(t, stage, "app.go", "package shop\nvar Staged = true\n")
	if err := removeResourceLayoutMarker(stage); err != nil {
		t.Fatal(err)
	}
	changes, err := resourceMigrationChanges(stage, initial, map[string]bool{"app.go": true, ".goforj.yml": true})
	if err != nil {
		t.Fatal(err)
	}
	writeResourceMigrationFixture(t, live, "app.go", "package shop\nvar Owner = true\n")
	verify := func(root *os.Root) error {
		return verifyResourceMigrationInputs(root, initial)
	}
	if err := publishResourceMigration(live, stage, changes, verify); err == nil {
		t.Fatal("published an obsolete migration")
	}
	config, err := project.LoadProjectConfigAt(live)
	if err != nil || config.ResourceLayout != project.FlatResourceLayout {
		t.Fatalf("layout marker changed without publication: %v, %v", config, err)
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
	writeResourceMigrationFixture(t, live, ".goforj.yml", "resource_layout: flat\nrender: {components: []}\n")
	writeResourceMigrationFixture(t, live, "app.go", owner)
	initial, err := copyResourceMigrationProject(live, stage)
	if err != nil {
		t.Fatal(err)
	}
	writeResourceMigrationFixture(t, stage, "app.go", "package shop\nconst Moved = true\n")
	if err := removeResourceLayoutMarker(stage); err != nil {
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
	if err != nil || config.ResourceLayout != project.FlatResourceLayout {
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

// TestResourceMigrationFromCleanCheckout preserves mixed packages and prepares frontend embeds only in staging.
func TestResourceMigrationFromCleanCheckout(t *testing.T) {
	root := t.TempDir()
	const config = "module_name: example.com/shop\nrender: {components: [web_api, web_ui, notification]}\n"
	writeResourceMigrationFixture(t, root, ".goforj.yml", config)
	writeResourceMigrationFixture(t, root, "go.mod", "module example.com/shop\n\ngo 1.27.0\n")
	writeResourceMigrationFixture(t, root, "cmd/app/main.go", `package main
import "embed"
//go:embed all:frontend/dist/*
var page embed.FS
func main() {}
`)
	writeResourceMigrationFixture(t, root, "internal/notifications/manager_gen.go", `// Copyright Example
// Code generated by forj generate --notification. DO NOT EDIT.
package notifications
type Manager struct{}
`)
	writeResourceMigrationFixture(t, root, "internal/notifications/welcome.go", `package notifications
func Welcome(*Manager) string { return "Welcome" }
`)
	writeResourceMigrationFixture(t, root, "internal/billing/send.go", `package billing
import "example.com/shop/internal/notifications"
func Send(manager *notifications.Manager) string { return notifications.Welcome(manager) }
`)
	const frontend = "cmd/app/frontend/dist/index.html"
	const retired = "internal/notifications/manager_gen.go"
	const resource = "internal/resources/notifications/manager_gen.go"
	var preview bytes.Buffer
	if err := migrateResourceLayout(root, false, true, &preview); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, retired)); err != nil {
		t.Fatalf("preview modified the source tree: %v", err)
	}
	for _, want := range []string{"+\tnotifications2 \"example.com/shop/internal/resources/notifications\"", "notifications.Welcome(manager)", "Staged build"} {
		if !strings.Contains(preview.String(), want) {
			t.Errorf("preview is missing %q:\n%s", want, &preview)
		}
	}
	if err := migrateResourceLayout(root, true, false, io.Discard); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{retired, frontend} {
		if _, err := os.Stat(filepath.Join(root, name)); !os.IsNotExist(err) {
			t.Fatalf("%s should be absent after migration: %v", name, err)
		}
	}
	for _, name := range []string{resource, "internal/notifications/welcome.go"} {
		if _, err := os.Stat(filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}
	assertResourceBoundaryFile(t, root, ".goforj.yml", config)
	preview.Reset()
	if err := migrateResourceLayout(root, true, false, &preview); err != nil {
		t.Fatalf("reapplying migration: %v", err)
	}
	if !strings.Contains(preview.String(), "Project already uses internal/resources.") {
		t.Fatalf("reapplied migration changed the Project: %s", &preview)
	}
}

// TestResourceMigrationRemovesCurrentMarker preserves files that already use the latest layout.
func TestResourceMigrationRemovesCurrentMarker(t *testing.T) {
	root := t.TempDir()
	const config = "module_name: example.com/shop\nrender: {components: [notification]}\n"
	const marker = "resource_layout: resources-v1\n"
	const resource = "internal/resources/notifications/manager_gen.go"
	const owner = "internal/notifications/manager_gen.go"
	const makerTest = "internal/makecmd/make_model_sqlite_integration_test.go"
	const ownerTest = `//go:build integration

package makecmd

import "path/filepath"

func stub(dir string) string {
	return filepath.Join(dir, "internal", "database", "connections.go")
}
`
	writeResourceMigrationFixture(t, root, ".goforj.yml", marker+config)
	writeResourceMigrationFixture(t, root, "go.mod", "module example.com/shop\n\ngo 1.27.0\n")
	writeResourceMigrationFixture(t, root, resource, "package notifications\n")
	writeResourceMigrationFixture(t, root, owner, "package notifications\nconst Owner = true\n")
	writeResourceMigrationFixture(t, root, makerTest, ownerTest)
	var preview bytes.Buffer
	if err := migrateResourceLayout(root, false, true, &preview); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(preview.String(), "-"+marker) {
		t.Fatalf("preview omitted the marker removal: %s", &preview)
	}
	assertResourceBoundaryFile(t, root, ".goforj.yml", marker+config)
	if err := migrateResourceLayout(root, true, false, io.Discard); err != nil {
		t.Fatal(err)
	}
	assertResourceBoundaryFile(t, root, ".goforj.yml", config)
	assertResourceBoundaryFile(t, root, resource, "package notifications\n")
	assertResourceBoundaryFile(t, root, owner, "package notifications\nconst Owner = true\n")
	var retry bytes.Buffer
	if err := migrateResourceLayout(root, true, false, &retry); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(retry.String(), "Project already uses internal/resources.") {
		t.Fatalf("reapplied migration changed the Project: %s", &retry)
	}
	assertResourceBoundaryFile(t, root, makerTest, ownerTest)
}

// TestResourceMigrationCurrentProjectIgnoresUnrelatedGoSymlinks exercises config-only cleanup and its no-op retry.
func TestResourceMigrationCurrentProjectIgnoresUnrelatedGoSymlinks(t *testing.T) {
	root := t.TempDir()
	const config = "module_name: example.com/shop\nrender: {components: []}\n"
	const marker = "resource_layout:\n  resources-v1\n"
	writeResourceMigrationFixture(t, root, ".goforj.yml", marker+config)
	writeResourceMigrationFixture(t, root, "owner.txt", "package shop\n")
	link := filepath.Join(root, "owner.go")
	if err := os.Symlink("owner.txt", link); err != nil {
		t.Skipf("cannot create symlinks: %v", err)
	}
	var preview bytes.Buffer
	if err := migrateResourceLayout(root, false, true, &preview); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(preview.String(), "-resource_layout:\n-  resources-v1\n") {
		t.Fatalf("preview omitted the marker: %s", &preview)
	}
	assertResourceBoundaryFile(t, root, ".goforj.yml", marker+config)
	if err := migrateResourceLayout(root, true, false, io.Discard); err != nil {
		t.Fatal(err)
	}
	assertResourceBoundaryFile(t, root, ".goforj.yml", config)
	preview.Reset()
	if err := migrateResourceLayout(root, true, false, &preview); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(preview.String(), "Project already uses internal/resources.") {
		t.Fatalf("reapplied migration changed the Project: %s", &preview)
	}
	if target, err := os.Readlink(link); err != nil || target != "owner.txt" {
		t.Fatalf("owner symlink = %q, %v", target, err)
	}
}

// TestResourceMigrationRestoresDatabaseAccessors migrates the last flat database scaffold without a derived companion.
func TestResourceMigrationRestoresDatabaseAccessors(t *testing.T) {
	root := t.TempDir()
	writeResourceBoundaryFixture(t, root, "[database_sqlite]")
	writeResourceMigrationFixture(t, root, ".env.example", "DB_DRIVER=sqlite\n")
	config, err := project.LoadProjectConfigAt(root)
	if err != nil {
		t.Fatal(err)
	}
	const current = "internal/resources/database/connections.go"
	const flat = "internal/database/connections.go"
	// The database scaffold bytes in this template are identical to the last flat release.
	template, err := templatesFS.ReadFile(current + ".tmpl")
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := parseProjectTemplate(current+".tmpl", template)
	if err != nil {
		t.Fatal(err)
	}
	var rendered bytes.Buffer
	if err := parsed.Execute(&rendered, struct {
		GoModuleName string
		Components   project.Components
	}{config.GoModuleName, config.Render.Components}); err != nil {
		t.Fatal(err)
	}
	scaffold, err := maybeFormatGoSource(current, rendered.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	writeResourceMigrationFixture(t, root, flat, string(scaffold))
	if err := generate.ValidateResourceLayout(root, config.ResourceLayout); err == nil || !strings.Contains(err.Error(), flat) {
		t.Fatalf("render accepted the legacy scaffold: %v", err)
	}
	const app = "package shop\n\nimport \"example.com/shop/internal/database\"\n\nvar _ *database.Connections\n"
	writeResourceMigrationFixture(t, root, "app.go", app)
	changed, err := stageResourceMigration(root, *config)
	if err != nil {
		t.Fatal(err)
	}
	name := filepath.FromSlash(generate.DatabaseConnectionsPath)
	source, err := os.ReadFile(filepath.Join(root, name))
	if err != nil || !changed[name] || !bytes.Contains(source, []byte("Code generated by forj generate --db")) {
		t.Fatalf("database accessors were not staged: changed = %v, err = %v", changed[name], err)
	}
	assertResourceBoundaryFile(t, root, current, string(scaffold))
	assertResourceBoundaryFile(t, root, "app.go", strings.Replace(app, "/internal/database", "/internal/resources/database", 1))
	if _, err := os.Stat(filepath.Join(root, flat)); !os.IsNotExist(err) {
		t.Fatalf("legacy scaffold still exists: %v", err)
	}
}

// TestMatchesReleasedResourceFileIgnoresCheckoutLineEndings still rejects actual edits to released files.
func TestMatchesReleasedResourceFileIgnoresCheckoutLineEndings(t *testing.T) {
	source := "package mail\n\nfunc NewAuthDelivery() {}\n"
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(source)))
	for _, input := range []string{source, strings.ReplaceAll(source, "\n", "\r\n")} {
		if !matchesReleasedResourceFile([]byte(input), "example.com/shop", digest) {
			t.Fatal("unchanged generated file did not match")
		}
	}
	if matchesReleasedResourceFile([]byte(source+"// Owner customization.\r\n"), "example.com/shop", digest) {
		t.Fatal("accepted customized source as stock")
	}
}

// TestResourceMigrationDeclinesOverlappingDeclarations covers platform-specific files with different ownership.
func TestResourceMigrationDeclinesOverlappingDeclarations(t *testing.T) {
	stage := t.TempDir()
	writeResourceMigrationFixture(t, stage, "internal/notifications/owner_windows.go", "package notifications\ntype Manager struct{}\n")
	_, err := resourceImportMoves(stage, "example.com/shop", map[string]map[string]string{
		"notifications": {"Manager": "example.com/shop/internal/resources/notifications"},
	})
	if err == nil || !strings.Contains(err.Error(), "Manager is also declared in a moved file") {
		t.Fatalf("overlapping declarations: %v", err)
	}
}

// TestStageResourceModuleNormalizesCRLF keeps tidy validation independent of checkout line endings.
func TestStageResourceModuleNormalizesCRLF(t *testing.T) {
	stage := t.TempDir()
	files := map[string]string{
		"go.mod": "module example.com/shop\r\n\r\ngo 1.27.0\r\n",
		"go.sum": "example.com/library v1.0.0 h1:checksum\r\n",
	}
	for name, source := range files {
		writeResourceMigrationFixture(t, stage, name, source)
	}
	if err := stageRelativeModuleReplacements(t.TempDir(), stage, "."); err != nil {
		t.Fatal(err)
	}
	for name, source := range files {
		got, err := os.ReadFile(filepath.Join(stage, name))
		if err != nil || string(got) != strings.ReplaceAll(source, "\r\n", "\n") {
			t.Fatalf("staged %s = %q, %v", name, got, err)
		}
	}
}

// TestRemoveLastMailAppPreservesSharedResourceFiles keeps App removal independent of shared package ownership.
func TestRemoveLastMailAppPreservesSharedResourceFiles(t *testing.T) {
	usePrimitiveRendererRoot(t)
	app := project.DefaultNamedApp("sender")
	config := &project.Config{
		GoModuleName:   "example.com/shop",
		ResourceLayout: project.NamespacedResourceLayout,
		Render:         project.RenderConfig{Components: project.Components{CLI: true}},
		Apps:           map[string]project.AppConfig{"sender": {Components: project.Components{CLI: true, Mail: true}}},
	}
	if err := writeProjectConfig(".goforj.yml", config); err != nil {
		t.Fatal(err)
	}
	testkit.WriteAppLauncher(t, app.Entrypoint)
	const manager = "internal/resources/mail/manager_gen.go"
	const source = "// Code generated by forj generate --mail. DO NOT EDIT.\npackage mail\n"
	writePrimitiveRendererFile(t, manager, source)
	if _, err := unitProjectRenderer(t).RemoveApp(app); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(app.Entrypoint); !os.IsNotExist(err) {
		t.Fatalf("removed App launcher still exists: %v", err)
	}
	if got := readPrimitiveRendererFile(t, manager); got != source {
		t.Fatalf("shared Mail manager changed: %q", got)
	}
}

// TestResourceMigrationPreservesShadowedDestinationAlias runs the owner test before and after migration.
func TestResourceMigrationPreservesShadowedDestinationAlias(t *testing.T) {
	root := t.TempDir()
	writeResourceMigrationFixture(t, root, ".goforj.yml", "module_name: example.com/shop\nrender: {components: [notification]}\n")
	writeResourceMigrationFixture(t, root, "go.mod", "module example.com/shop\n\ngo 1.27.0\n")
	writeResourceMigrationFixture(t, root, "internal/notifications/manager_gen.go", `// Code generated by forj generate --notification. DO NOT EDIT.
package notifications
const Value = "configured"
const Other = "other"
`)
	writeResourceMigrationFixture(t, root, "internal/notifications/owner.go", `package notifications
const Owner = "owner"
`)
	writeResourceMigrationFixture(t, root, "internal/resources/notifications/anchor.go", `package notifications
const Anchor = "anchor"
`)
	writeResourceMigrationFixture(t, root, "app.go", `package shop
import legacy "example.com/shop/internal/notifications"
import current "example.com/shop/internal/resources/notifications"
func pick() string {
	current := struct{ Value, Other string }{"local", "local"}
	return current.Value + legacy.Value + legacy.Other
}
func preserved() string { return current.Anchor + legacy.Owner }
`)
	writeResourceMigrationFixture(t, root, "app_test.go", `package shop
import "testing"
func TestPick(t *testing.T) {
	if got := pick(); got != "localconfiguredother" { t.Errorf("pick = %q", got) }
	if got := preserved(); got != "anchorowner" { t.Errorf("preserved = %q", got) }
}
`)
	for _, step := range []string{"before migration", "after migration"} {
		if step == "after migration" {
			if err := migrateResourceLayout(root, true, false, io.Discard); err != nil {
				t.Fatal(err)
			}
		}
		command := exec.Command("go", "test", "./...")
		command.Dir = root
		command.Env = append(os.Environ(), "GOWORK=off")
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", step, err, output)
		}
	}
}

// resourceMigrationTestWriter changes a fixture after the staged build and before publication.
type resourceMigrationTestWriter func()

// Write triggers the test's edit at the first operation listed in the migration plan.
func (write resourceMigrationTestWriter) Write(source []byte) (int, error) {
	write()
	return len(source), nil
}

// TestResourceMigrationRejectsDriftInUnchangedInputs checks edits beyond the files scheduled for publication.
func TestResourceMigrationRejectsDriftInUnchangedInputs(t *testing.T) {
	for _, operation := range []string{"added", "edited", "deleted"} {
		t.Run(operation, func(t *testing.T) {
			root := t.TempDir()
			writeResourceMigrationFixture(t, root, ".goforj.yml", "module_name: example.com/shop\nrender: {components: [notification]}\n")
			writeResourceMigrationFixture(t, root, "go.mod", "module example.com/shop\n\ngo 1.27.0\n")
			writeResourceMigrationFixture(t, root, "app.go", "package shop\n")
			const oldResource = "internal/notifications/manager_gen.go"
			writeResourceMigrationFixture(t, root, oldResource, "// Code generated by forj generate --notification. DO NOT EDIT.\npackage notifications\nconst Value = true\n")
			if operation != "added" {
				writeResourceMigrationFixture(t, root, "owner.go", "package shop\n")
			}
			edited := false
			writer := resourceMigrationTestWriter(func() {
				if edited {
					return
				}
				edited = true
				if operation == "deleted" {
					if err := os.Remove(filepath.Join(root, "owner.go")); err != nil {
						t.Fatal(err)
					}
					return
				}
				writeResourceMigrationFixture(t, root, "owner.go", "package shop\nimport \"example.com/shop/internal/notifications\"\nvar _ = notifications.Value\n")
			})
			err := migrateResourceLayout(root, true, false, writer)
			if !edited || err == nil || !strings.Contains(err.Error(), "owner.go changed while validating") {
				t.Fatalf("migration with %s input: %v", operation, err)
			}
			config, err := project.LoadProjectConfigAt(root)
			if err != nil || config.ResourceLayout.Namespaced() {
				t.Fatalf("migration advanced after a concurrent edit: %+v, %v", config, err)
			}
			if _, err := os.Stat(filepath.Join(root, oldResource)); err != nil {
				t.Fatal(err)
			}
			owner, err := os.ReadFile(filepath.Join(root, "owner.go"))
			if operation == "deleted" {
				if !os.IsNotExist(err) {
					t.Fatalf("deleted owner input was recreated: %v", err)
				}
			} else if err != nil || !bytes.Contains(owner, []byte("notifications.Value")) {
				t.Fatalf("owner input was overwritten: %s, %v", owner, err)
			}
		})
	}
}

// TestResourceMigrationUsesProjectWorkspace verifies workspace-only dependencies without rewriting live module metadata.
func TestResourceMigrationUsesProjectWorkspace(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	work := "go 1.27.0\n\nuse (\n\t.\n\t./utility\n)\n"
	module := "module example.com/shop\n\ngo 1.27.0\n"
	writeResourceMigrationFixture(t, root, ".goforj.yml", "module_name: example.com/shop\nrender: {components: [notification]}\n")
	writeResourceMigrationFixture(t, root, "go.mod", module)
	writeResourceMigrationFixture(t, root, "go.work", work)
	writeResourceMigrationFixture(t, root, "utility/go.mod", "module example.com/shop/utility\n\ngo 1.27.0\n")
	writeResourceMigrationFixture(t, root, "utility/utility.go", "package utility\nconst Value = true\n")
	writeResourceMigrationFixture(t, root, "internal/notifications/manager_gen.go", "// Code generated by forj generate --notification. DO NOT EDIT.\npackage notifications\nconst Value = true\n")
	writeResourceMigrationFixture(t, root, "app.go", `package shop
import "example.com/shop/internal/notifications"
import "example.com/shop/utility"
var _, _ = utility.Value, notifications.Value
`)
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOWORK", filepath.Join(t.TempDir(), "other.go.work"))
	for _, step := range []string{"before migration", "after migration"} {
		if step == "after migration" {
			if err := migrateResourceLayout(root, true, false, io.Discard); err != nil {
				t.Fatal(err)
			}
		}
		command := exec.Command("go", "build", "./...")
		command.Dir = root
		command.Env = append(os.Environ(), "GOWORK="+filepath.Join(root, "go.work"))
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", step, err, output)
		}
	}
	for name, want := range map[string]string{"go.mod": module, "go.work": work} {
		got, err := os.ReadFile(filepath.Join(root, name))
		if err != nil || string(got) != want {
			t.Fatalf("%s changed: %s, %v", name, got, err)
		}
	}
}

// TestReleasedMakerImportOrder recognizes a stock file across module paths with different sort positions.
func TestReleasedMakerImportOrder(t *testing.T) {
	raw := "package maker\nimport (\n\"fmt\"\n\"MODULE/internal/database\"\n)\n"
	formatted := func(module string) []byte {
		t.Helper()
		src, err := format.Source([]byte(strings.ReplaceAll(raw, "MODULE", module)))
		if err != nil {
			t.Fatal(err)
		}
		return src
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(formatted("example.invalid/project")))
	for _, module := range []string{"github.com/acme/shop", "app.local/site"} {
		if !matchesReleasedResourceFile(formatted(module), module, digest) {
			t.Fatalf("stock maker rejected for %s", module)
		}
	}
}

package generate

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	"goforj.dev/project"
	"goforj.dev/templates"
)

// ResourceArtifact maps a legacy framework-owned file to its canonical path.
type ResourceArtifact struct {
	Flat       string
	Namespaced string
	Template   string
}

var resourceArtifactCatalog = sync.OnceValue(collectResourceArtifacts)

var errResourceMigrationRequired = errors.New("run forj resources:migrate before rendering or generating")

// ResourceArtifacts returns a copy of the resource output inventory for inspection and migration.
func ResourceArtifacts() []ResourceArtifact {
	return append([]ResourceArtifact(nil), resourceArtifactCatalog()...)
}

// collectResourceArtifacts includes both current outputs and retired files that legacy Projects can still migrate.
func collectResourceArtifacts() []ResourceArtifact {
	selection := GenerationSelection{
		Feature: true, Search: true, Storage: true, Cache: true, Mail: true,
		Notification: true, Queue: true, Events: true, Database: true,
	}
	// Existing flat-layout Projects may still own these retired SQL helpers.
	artifacts := []ResourceArtifact{
		{Flat: "internal/database/gorm_log_writer.go", Namespaced: "internal/resources/database/gorm_log_writer.go"},
		{Flat: "internal/database/fingerprinting.go", Namespaced: "internal/resources/database/fingerprinting.go"},
		{Flat: "internal/database/fingerprinting_test.go", Namespaced: "internal/resources/database/fingerprinting_test.go"},
	}
	for _, canonical := range OutputPaths(selection) {
		flat := legacyResourceArtifactPath(canonical)
		if flat != canonical {
			artifacts = append(artifacts, ResourceArtifact{Flat: flat, Namespaced: canonical})
		}
	}
	err := fs.WalkDir(templates.FS, "internal/resources", func(source string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		switch source {
		case "internal/resources/database/README.md",
			"internal/resources/database/connections_integration_test.go.tmpl",
			"internal/resources/database/connections_generated_integration_test.go.tmpl":
			return nil
		}
		family, name, ok := strings.Cut(strings.TrimPrefix(source, "internal/resources/"), "/")
		if !ok || family == "" || path.Base(name) != name || !strings.HasSuffix(name, ".tmpl") {
			return fmt.Errorf("unclassified resource template %s", source)
		}
		namespaced := strings.TrimSuffix(source, ".tmpl")
		flat := legacyResourceArtifactPath(namespaced)
		if flat == namespaced {
			return fmt.Errorf("unknown resource family in template %s", source)
		}
		artifacts = append(artifacts, ResourceArtifact{Flat: flat, Namespaced: namespaced, Template: source})
		return nil
	})
	if err != nil {
		panic(err)
	}
	return artifacts
}

// legacyResourceArtifactPath maps a canonical template back to its migration input.
func legacyResourceArtifactPath(canonical string) string {
	relative, ok := strings.CutPrefix(canonical, "internal/resources/")
	if !ok {
		return canonical
	}
	family, name, _ := strings.Cut(relative, "/")
	for _, resource := range project.ResourceCatalog() {
		if project.ResourcePackageName(resource.PackageName) == family {
			return "internal/" + resource.PackageName + "/" + name
		}
	}
	return canonical
}

// ValidateResourceLayout accepts only the current generation contract.
func ValidateResourceLayout(root string, layout project.ResourceLayout) error {
	if err := layout.Validate(); err != nil {
		return err
	}
	if layout == project.FlatResourceLayout {
		return fmt.Errorf("legacy resource layout: %w", errResourceMigrationRequired)
	}
	return inspectResourceArtifacts(root, false)
}

// ResourceMigrationNeeded recognizes legacy resources without relying on a marker in current Projects.
func ResourceMigrationNeeded(root string, layout project.ResourceLayout) (bool, error) {
	err := ValidateResourceLayout(root, layout)
	if layout.Namespaced() || !errors.Is(err, errResourceMigrationRequired) {
		return false, err
	}
	return true, inspectResourceArtifacts(root, true)
}

// inspectResourceArtifacts protects destinations and distinguishes old generated files from app packages.
func inspectResourceArtifacts(root string, migrating bool) error {
	directories := make(map[string]bool)
	for _, artifact := range resourceArtifactCatalog() {
		active, other := artifact.Namespaced, artifact.Flat
		if migrating {
			active, other = other, active
		}
		exists, err := resourceDirectoryExists(root, path.Dir(active), directories)
		if err != nil {
			return err
		}
		if exists {
			current, err := os.Lstat(filepath.Join(root, filepath.FromSlash(active)))
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
			if current != nil && !current.Mode().IsRegular() {
				return fmt.Errorf("resource layout expects a regular file at %s", active)
			}
		}
		exists, err = resourceDirectoryExists(root, path.Dir(other), directories)
		if err != nil {
			return err
		}
		if !exists {
			continue
		}
		otherPath := filepath.Join(root, filepath.FromSlash(other))
		otherInfo, err := os.Lstat(otherPath)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if !migrating && otherInfo.Mode().IsRegular() {
			source, err := os.ReadFile(otherPath)
			if err != nil {
				return err
			}
			if !IsLegacyResourceArtifact(artifact.Flat, source) {
				continue
			}
			return fmt.Errorf("legacy resource artifact %s: %w", other, errResourceMigrationRequired)
		}
		return fmt.Errorf("resource layout conflicts with %s; reconcile the existing artifacts before migration", other)
	}
	return nil
}

// legacyResourceScaffoldDigests recognize unmarked GoForj v0.44.1 templates when their generated companions are absent.
var legacyResourceScaffoldDigests = map[string][]string{
	"internal/database/connections.go": {
		"83afc7f6077e58a4d8beddc23f3a6ab102d54f512eba0abbe17ed393bad942da",
		"b4b1f2523bd2e442fcf8ecc36c4d87f1979db05cec51e41aa4f969f0c216075f",
	},
	"internal/database/fingerprinting.go":      {"01fca9c2906cd6ce698059ffc477951fa62a8d3a76f74371acef6cfe7b996526"},
	"internal/database/gorm_log_writer.go":     {"7fbd65e14ea209d1b31b22a89f0fc0d2a24e4f970102aafd3e8365dc22e1d216"},
	"internal/database/metrics_logger.go":      {"565f4d8df6966e9232f98afd4f7e3d3689a6e61e57ada9a5159909a0372ea1d7"},
	"internal/database/fingerprinting_test.go": {"97458c9d034f381b9942b0770317be6e7b6b1e620a38a7f6cd4cbfe122d0e742"},
	"internal/events/event.go":                 {"13624fd70d17594f868a79acb4f5d50e51ef3da314eac4c195ea269c26c574a3"},
	"internal/events/bus_transport.go":         {"4315bf1247e835a331d40384ae95df57df054ba4109fd812817be814d1218935"},
	"internal/events/bus_integration_test.go":  {"74576ba4337b3cbd83750422f32da9147a1b479c8a4aa5d8c2ab1f815134f7c0"},
	"internal/events/README.md":                {"b97f9897fb544b6a9db1526686067bc7d473e04e7f0a826c18c11dd666ff4f84"},
	"internal/notifications/README.md":         {"77eed8aa419f46186ac6fa8b2f37e812cbea870e21a755bfa2d6b6b1f1c3d9cc"},
	"internal/queues/README.md":                {"3fb4a58ac0e0b76d6166e6d64599cb4f31c1ce78ff37e935ce4dbfc5a8d863bc"},
	"internal/storages/README.md":              {"5acd46bd7382963d81b17fd91128020ac29eaa33ca01fb0a8030c70edbf26070"},
}

// legacyResourceScaffoldImport normalizes variable Project module names in the released database templates.
var legacyResourceScaffoldImport = regexp.MustCompile(`(?m)^(\t(?:\w+ )?")[^"\s]+(/internal/(?:inspects|logger|metrics)")$`)

// IsLegacyResourceArtifact recognizes a flat resource file by its generator marker or released scaffold.
func IsLegacyResourceArtifact(name string, source []byte) bool {
	if hasLegacyResourceHeader(name, source) {
		return true
	}
	if digests := legacyResourceScaffoldDigests[name]; len(digests) > 0 {
		normalized := bytes.ReplaceAll(source, []byte("\r\n"), []byte("\n"))
		normalized = legacyResourceScaffoldImport.ReplaceAll(normalized, []byte("${1}example.invalid/project${2}"))
		if slices.Contains(digests, fmt.Sprintf("%x", sha256.Sum256(normalized))) {
			return true
		}
	}
	return hasLegacyScaffoldDeclarations(name, source)
}

// hasLegacyResourceHeader checks Go file headers so comments and strings in application code cannot claim ownership.
func hasLegacyResourceHeader(name string, source []byte) bool {
	const cliMarker = "Code generated by GoForj CLI. DO NOT EDIT."
	const generateMarker = "// Code generated by forj generate"
	if path.Ext(name) != ".go" {
		return bytes.Equal(bytes.TrimSpace(bytes.SplitN(source, []byte("\n"), 2)[0]), []byte("<!-- "+cliMarker+" -->"))
	}

	var header scanner.Scanner
	header.Init(token.NewFileSet().AddFile(name, -1, len(source)), source, nil, scanner.ScanComments)
	for {
		_, kind, comment := header.Scan()
		if kind != token.COMMENT {
			return false
		}
		if comment == "// "+cliMarker || comment == generateMarker || strings.HasPrefix(comment, generateMarker+" ") {
			return true
		}
		if strings.HasSuffix(name, "_gen.go") && strings.HasPrefix(comment, "// Run: forj generate --") {
			return true
		}
	}
}

// legacyScaffoldDeclarations identifies released Go scaffolds whose contents vary by configuration or local edits.
var legacyScaffoldDeclarations = map[string][]string{
	"internal/database/connections.go":         {"NewIsolatedSQLiteConnections", "openConfiguredConnection"},
	"internal/database/connections_test.go":    {"TestDatabaseEnvOrUsesNamedSQLiteSpecificPath", "TestGORMConfigUsesUTCClock"},
	"internal/database/fingerprinting.go":      {"normalizeDBQueryFingerprint", "dbQueryInspectShape"},
	"internal/database/fingerprinting_test.go": {"TestNormalizeDBQueryFingerprint", "TestDBQueryInspectShapeDoesNotFallBackForUnsafeShapes"},
	"internal/database/gorm_log_writer.go":     {"gormSingleLineWriter", "splitGORMMeta"},
	"internal/database/metrics_logger.go":      {"newMetricsQueryLogger", "sanitizeDBIdentifier"},
	"internal/events/event.go":                 {"EventPublishEvent", "EventSubscriptionEvent", "EventDeliveryEvent"},
	"internal/events/bus_transport.go":         {"newManagedBus", "newErrorBus", "normalizeEventsContext"},
	"internal/events/bus_integration_test.go":  {"TestInprocBusIntegration", "TestUnknownDriverReturnsErrorBus"},
	"internal/events/manager_gen.go":           {"newManagerFromEnv", "eventDriverCompiled"},
}

// hasLegacyScaffoldDeclarations distinguishes a customized scaffold from application code at the same path.
func hasLegacyScaffoldDeclarations(name string, source []byte) bool {
	names := legacyScaffoldDeclarations[name]
	if len(names) == 0 {
		return false
	}
	file, err := parser.ParseFile(token.NewFileSet(), name, source, parser.SkipObjectResolution)
	if err != nil {
		return false
	}
	found := make(map[string]bool, len(names))
	for _, declaration := range file.Decls {
		switch declaration := declaration.(type) {
		case *ast.FuncDecl:
			found[declaration.Name.Name] = true
		case *ast.GenDecl:
			for _, spec := range declaration.Specs {
				if typ, ok := spec.(*ast.TypeSpec); ok {
					found[typ.Name.Name] = true
				}
			}
		}
	}
	for _, name := range names {
		if !found[name] {
			return false
		}
	}
	return true
}

// resourceDirectoryExists caches ancestor checks and prevents publication through symlinked resource paths.
func resourceDirectoryExists(root, name string, directories map[string]bool) (bool, error) {
	if name == "." {
		return true, nil
	}
	if exists, known := directories[name]; known {
		return exists, nil
	}
	parent, err := resourceDirectoryExists(root, path.Dir(name), directories)
	if err != nil {
		return false, err
	}
	if !parent {
		directories[name] = false
		return false, nil
	}
	info, err := os.Lstat(filepath.Join(root, filepath.FromSlash(name)))
	if errors.Is(err, os.ErrNotExist) {
		directories[name] = false
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.IsDir() {
		return false, fmt.Errorf("resource layout expects a real directory at %s", name)
	}
	directories[name] = true
	return true, nil
}

package generate

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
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

	"github.com/goforj/goforj/project"
	"github.com/goforj/goforj/templates"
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

// collectResourceArtifacts inventories the focused generators and active resource template sources.
func collectResourceArtifacts() []ResourceArtifact {
	selection := GenerationSelection{
		Feature: true, Search: true, Storage: true, Cache: true, Mail: true,
		Notification: true, Queue: true, Events: true, Database: true,
	}
	var artifacts []ResourceArtifact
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
	"internal/database/fingerprinting.go":  {"01fca9c2906cd6ce698059ffc477951fa62a8d3a76f74371acef6cfe7b996526"},
	"internal/database/gorm_log_writer.go": {"7fbd65e14ea209d1b31b22a89f0fc0d2a24e4f970102aafd3e8365dc22e1d216"},
	"internal/database/metrics_logger.go":  {"565f4d8df6966e9232f98afd4f7e3d3689a6e61e57ada9a5159909a0372ea1d7"},
}

// legacyResourceScaffoldImport normalizes variable Project module names in the released database templates.
var legacyResourceScaffoldImport = regexp.MustCompile(`(?m)^(\t(?:\w+ )?")[^"\s]+(/internal/(?:inspects|metrics)")$`)

// IsLegacyResourceArtifact recognizes a flat resource file by its generator marker or released scaffold bytes.
func IsLegacyResourceArtifact(name string, source []byte) bool {
	if hasLegacyResourceHeader(name, source) {
		return true
	}
	digests := legacyResourceScaffoldDigests[name]
	if len(digests) == 0 {
		return false
	}
	source = bytes.ReplaceAll(source, []byte("\r\n"), []byte("\n"))
	source = legacyResourceScaffoldImport.ReplaceAll(source, []byte("${1}example.invalid/project${2}"))
	return slices.Contains(digests, fmt.Sprintf("%x", sha256.Sum256(source)))
}

// hasLegacyResourceHeader checks Go file headers so comments and strings in application code cannot claim ownership.
func hasLegacyResourceHeader(name string, source []byte) bool {
	const cliMarker = "Code generated by GoForj CLI. DO NOT EDIT."
	const generateMarker = "// Code generated by forj generate"
	if path.Ext(name) != ".go" {
		return bytes.Contains(source, []byte(cliMarker))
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
	}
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

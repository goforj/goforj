package generate

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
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
			if !IsGeneratedResourceArtifact(source) {
				continue
			}
			return fmt.Errorf("legacy resource artifact %s: %w", other, errResourceMigrationRequired)
		}
		return fmt.Errorf("resource layout conflicts with %s; reconcile the existing artifacts before migration", other)
	}
	return nil
}

// IsGeneratedResourceArtifact identifies the ownership markers used by GoForj resource generators.
func IsGeneratedResourceArtifact(source []byte) bool {
	return bytes.Contains(source, []byte("Code generated by GoForj CLI. DO NOT EDIT.")) ||
		bytes.HasPrefix(source, []byte("// Code generated by forj generate"))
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

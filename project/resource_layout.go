package project

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ResourceLayout identifies the package layout used by every App in a Project.
type ResourceLayout string

const (
	// FlatResourceLayout preserves the package paths used by existing Projects.
	FlatResourceLayout ResourceLayout = "flat"
	// NamespacedResourceLayout places configured families beneath internal/resources.
	NamespacedResourceLayout ResourceLayout = "resources-v1"
)

// Validate accepts the legacy omission and the explicitly supported identities.
func (layout ResourceLayout) Validate() error {
	switch layout {
	case "", FlatResourceLayout, NamespacedResourceLayout:
		return nil
	default:
		return fmt.Errorf("unsupported resource_layout %q (supported: %s, %s)", layout, FlatResourceLayout, NamespacedResourceLayout)
	}
}

// PackageName returns the Go package name for a configured resource family.
func (layout ResourceLayout) PackageName(family string) string {
	if family == "events" && layout.Namespaced() {
		return "eventbus"
	}
	return family
}

// PackagePath returns the slash-separated import suffix for a configured resource family.
func (layout ResourceLayout) PackagePath(family string) string {
	if layout.Namespaced() {
		return "internal/resources/" + layout.PackageName(family)
	}
	return "internal/" + family
}

// Namespaced reports whether generated resource packages share the resources namespace.
func (layout ResourceLayout) Namespaced() bool {
	return layout == NamespacedResourceLayout
}

// TemplateArtifactPath maps a resource template's namespaced output to the active layout.
func (layout ResourceLayout) TemplateArtifactPath(output string) string {
	if layout.Namespaced() {
		return output
	}
	relative, ok := strings.CutPrefix(output, "internal/resources/")
	if !ok {
		return output
	}
	name, artifact, ok := strings.Cut(relative, "/")
	if !ok {
		return output
	}
	for _, resource := range resourceCatalog {
		family := resource.PackageName
		if NamespacedResourceLayout.PackageName(family) == name {
			return layout.PackagePath(family) + "/" + artifact
		}
	}
	return output
}

// ArtifactPath resolves a known resource artifact while retaining paths owned by other packages.
func (layout ResourceLayout) ArtifactPath(flat string) string {
	if !layout.Namespaced() {
		return flat
	}
	relative, ok := strings.CutPrefix(flat, "internal/")
	if !ok {
		return flat
	}
	family, name, nested := strings.Cut(relative, "/")
	for _, resource := range resourceCatalog {
		if resource.PackageName == family {
			result := layout.PackagePath(family)
			if nested {
				return result + "/" + name
			}
			return result
		}
	}
	return flat
}

// ResourceMigrationJournal is reserved for an interrupted resource layout publication.
const ResourceMigrationJournal = ".goforj-resource-migration"

// CheckResourceMigration prevents Project mutations while a resource layout publication is pending.
func CheckResourceMigration(root string) error {
	_, err := os.Lstat(filepath.Join(root, ResourceMigrationJournal))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return fmt.Errorf("a resource layout migration is pending; run forj resources:migrate --recover after the applying process stops")
}

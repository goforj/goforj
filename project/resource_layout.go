package project

import (
	"fmt"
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

// PackagePath returns the slash-separated import suffix for a configured resource family.
func (layout ResourceLayout) PackagePath(family string) string {
	if layout.Namespaced() {
		return "internal/resources/" + family
	}
	return "internal/" + family
}

// Namespaced reports whether generated resource packages share the resources namespace.
func (layout ResourceLayout) Namespaced() bool {
	return layout == NamespacedResourceLayout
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

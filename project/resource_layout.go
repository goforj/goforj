package project

import "fmt"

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
	if layout == NamespacedResourceLayout {
		return "internal/resources/" + family
	}
	return "internal/" + family
}

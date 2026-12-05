package project

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// ResourceLayout identifies the package layout used by every App in a Project.
type ResourceLayout string

const (
	// FlatResourceLayout identifies Projects that require migration.
	FlatResourceLayout ResourceLayout = "flat"
	// NamespacedResourceLayout places configured families beneath internal/resources.
	NamespacedResourceLayout ResourceLayout = "resources-v1"
)

// Validate checks the layout marker before rendering or migration.
func (layout ResourceLayout) Validate() error {
	switch layout {
	case "", FlatResourceLayout, NamespacedResourceLayout:
		return nil
	default:
		return fmt.Errorf("unsupported resource_layout %q (supported: %s, %s)", layout, FlatResourceLayout, NamespacedResourceLayout)
	}
}

// ResourcePackageName returns the Go package name for a configured resource family.
func ResourcePackageName(family string) string {
	if family == "events" {
		return "eventbus"
	}
	return family
}

// ResourcePackagePath returns the canonical import suffix for a configured resource family.
func ResourcePackagePath(family string) string {
	return "internal/resources/" + ResourcePackageName(family)
}

// Namespaced reports whether the Project has recorded the current resource layout.
func (layout ResourceLayout) Namespaced() bool {
	return layout == NamespacedResourceLayout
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

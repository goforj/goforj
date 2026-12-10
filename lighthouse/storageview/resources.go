package storageview

import (
	"github.com/goforj/goforj/project/resource"
	"github.com/goforj/storage"
)

// Manager supplies the storage instances selected by the App.
type Manager interface {
	// Default returns the App's primary storage resource.
	Default() storage.Storage
	// Instances lists all configured storage resources, including named instances.
	Instances() []resource.Disk[storage.Storage]
}

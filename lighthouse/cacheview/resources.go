package cacheview

import (
	"goforj.dev/cache"
	"goforj.dev/project/resource"
)

// Manager supplies the cache instances selected by the App.
type Manager interface {
	// Default returns the App's primary cache resource.
	Default() *cache.Cache
	// Instances lists all configured cache resources, including named instances.
	Instances() []resource.Cache[*cache.Cache]
	// Named selects the store addressed by a cache command.
	Named(string) *cache.Cache
}

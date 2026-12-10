// Package resource describes the named resources of a GoForj Project independently of their drivers.
package resource

// Cache describes a generated cache store and its default selection.
type Cache[T any] struct {
	Name      string
	Store     T
	IsDefault bool
}

// Queue describes a logical queue instance and the physical queue that receives its jobs.
type Queue[T any] struct {
	Name      string
	QueueName string
	Queue     T
	Workers   int
	IsDefault bool
}

// Disk describes the driver and default selection for an App storage disk.
type Disk[T any] struct {
	Name, Driver string
	Disk         T
	IsDefault    bool
}

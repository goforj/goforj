package queueview

import (
	"goforj.dev/project/resource"
	"goforj.dev/queue"
)

// Manager supplies the queue instances selected by the App.
type Manager interface {
	// Default returns the App's primary queue resource.
	Default() *queue.Queue
	// Instances lists all configured queue resources, including named instances.
	Instances() []resource.Queue[*queue.Queue]
}

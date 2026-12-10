package queueview

import (
	"github.com/goforj/goforj/project/resource"
	"github.com/goforj/queue"
)

// Manager supplies the queue instances selected by the App.
type Manager interface {
	// Default returns the App's primary queue resource.
	Default() *queue.Queue
	// Instances lists all configured queue resources, including named instances.
	Instances() []resource.Queue[*queue.Queue]
}

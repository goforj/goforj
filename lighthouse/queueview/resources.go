package queueview

import (
	"context"
	"fmt"

	"goforj.dev/lighthouse"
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

// connection identifies a configured queue resource separately from its physical queues.
type connection struct {
	Name    string       `json:"name"`
	Driver  queue.Driver `json:"driver"`
	Default bool         `json:"default"`
	Queue   string       `json:"queue"`
	Workers int          `json:"workers"`
	Admin   bool         `json:"admin"`
	Pause   bool         `json:"pause"`
}

type inventory struct {
	list       []connection
	operations map[string]map[string]lighthouse.CommandHandler
}

// newInventory records only live resources, without opening or probing any driver.
func newInventory(ctx context.Context, m Manager) inventory {
	i := inventory{list: []connection{}, operations: make(map[string]map[string]lighthouse.CommandHandler)}
	for _, item := range m.Instances() {
		q := item.Queue
		if q == nil || item.Name == "" {
			continue
		}
		i.list = append(i.list, connection{
			Name:    item.Name,
			Driver:  q.Driver(),
			Default: item.IsDefault,
			Queue:   item.QueueName,
			Workers: item.Workers,
			Admin:   queue.SupportsQueueAdmin(q),
			Pause:   queue.SupportsPause(q),
		})
		i.operations[item.Name] = handlersFor(ctx, q)
	}
	return i
}

// run uses a distinct command so older agents reject named operations instead of applying them to the default.
func (i inventory) run(cmd lighthouse.Command) (any, error) {
	params, err := lighthouse.Decode[struct {
		Resource  string       `json:"resource"`
		Driver    queue.Driver `json:"driver"`
		Operation string       `json:"operation"`
	}](cmd)
	if err != nil {
		return nil, err
	}
	for _, c := range i.list {
		if c.Name != params.Resource || c.Driver != params.Driver {
			continue
		}
		handler := i.operations[c.Name][params.Operation]
		if handler == nil {
			return nil, fmt.Errorf("unknown queue operation %q", params.Operation)
		}
		return handler(cmd)
	}
	return nil, fmt.Errorf("queue connection %q (%s) unavailable", params.Resource, params.Driver)
}

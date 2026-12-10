package lighthouse

import (
	"context"
	"sync/atomic"
)

// routedRecord identifies the capture source before the sending agent stamps its identity.
type routedRecord[R any] interface {
	inspectRecord[R]
	// LighthouseSource identifies the runtime responsible for capturing the record.
	LighthouseSource() string
}

// InspectRouter directs capture and delivery to the runtime that owns each record.
type InspectRouter[R routedRecord[R]] struct {
	http, jobs, scheduler atomic.Pointer[InspectPublisher[R]]
}

// slot returns the publisher slot for an independently runnable process.
func (r *InspectRouter[R]) slot(source string) *atomic.Pointer[InspectPublisher[R]] {
	switch source {
	case "http":
		return &r.http
	case "jobs":
		return &r.jobs
	case "scheduler":
		return &r.scheduler
	default:
		return nil
	}
}

// start makes this publisher available until its process stops.
func (r *InspectRouter[R]) start(ctx context.Context, agent *Agent, metrics InspectMetrics) {
	slot := r.slot(agent.config.Source)
	p := NewInspectPublisher[R](agent, metrics)
	slot.Store(p)
	go func() {
		defer slot.CompareAndSwap(p, nil)
		p.Start(ctx)
	}()
}

// publisher selects the owning runtime or a connected agent for App-wide sources such as events.
func (r *InspectRouter[R]) publisher(source string) *InspectPublisher[R] {
	if slot := r.slot(source); slot != nil {
		return slot.Load()
	}
	for _, slot := range [...]*atomic.Pointer[InspectPublisher[R]]{&r.http, &r.jobs, &r.scheduler} {
		if p := slot.Load(); p != nil && p.agent.inspectSubscription.Load() == inspectSubscribed {
			return p
		}
	}
	return nil
}

// Active reports whether a source can capture now. An empty source checks App-wide availability.
func (r *InspectRouter[R]) Active(source string) bool {
	p := r.publisher(source)
	return p != nil && p.agent.InspectActive()
}

// Publish hands the finished record to its runtime for asynchronous delivery.
func (r *InspectRouter[R]) Publish(record R) {
	if p := r.publisher(record.LighthouseSource()); p != nil {
		p.Publish(record)
	}
}

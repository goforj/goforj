// Package testclock supplies a per-test clock for business rules that depend on time.
// It never changes time.Now, schedules timers or starts workers.
package testclock

import (
	"sync"
	"time"
)

// Clock holds an instant shared by the services in one test.
type Clock struct {
	mu  sync.RWMutex
	now time.Time
}

// New starts a clock at the given instant, preserving its time zone.
func New(start time.Time) *Clock {
	return &Clock{now: start.Round(0)}
}

// Now returns the current instant. Reads and advances may run concurrently.
func (c *Clock) Now() time.Time {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.now
}

// Advance moves time forward and returns the resulting instant.
// A negative duration panics so a test cannot silently reverse its timeline.
func (c *Clock) Advance(d time.Duration) time.Time {
	if d < 0 {
		panic("testclock: negative advance")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	return c.now
}

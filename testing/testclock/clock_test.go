// Package testclock_test checks deadline behavior and concurrent clock advances.
package testclock_test

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"goforj.dev/testing/testclock"
)

// ExampleNew checks a deadline without waiting for a timer.
func ExampleNew() {
	clock := testclock.New(time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC))
	due := clock.Now().Add(time.Minute)
	clock.Advance(59 * time.Second)
	fmt.Println(clock.Now().Before(due))
	clock.Advance(time.Second)
	fmt.Println(clock.Now().Before(due))
	// Output:
	// true
	// false
}

// TestClock keeps concurrent advances local and preserves the caller's time zone.
func TestClock(t *testing.T) {
	start := time.Date(2026, 1, 1, 23, 59, 59, 0, time.FixedZone("local", 3600))
	clock, other := testclock.New(start), testclock.New(start)
	var wg sync.WaitGroup
	for range 100 {
		wg.Go(func() {
			clock.Advance(time.Second)
			_ = clock.Now()
		})
	}
	wg.Wait()
	if clock.Advance(0) != start.Add(100*time.Second) || other.Now() != start {
		t.Fatal("clock lost an advance or shared state")
	}
}

// TestNegativeAdvance preserves the previous time after a rejected step.
func TestNegativeAdvance(t *testing.T) {
	clock := testclock.New(time.Time{})
	defer func() {
		if recover() != "testclock: negative advance" || !clock.Now().IsZero() {
			t.Fatal("expected a rejected advance with unchanged time")
		}
	}()
	clock.Advance(-time.Second)
}

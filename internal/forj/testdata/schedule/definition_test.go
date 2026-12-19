// Package schedules exercises the rendered App's real scheduler and registration hooks.
package schedules

import (
	"context"
	"testing"
	"time"

	"goforj.dev/scheduler/v2"
)

// testHandler lets each case supply only its definition.
type testHandler struct {
	define func(*Schedule)
	ran    chan context.Context
}

// Define configures the test schedule.
func (h testHandler) Define(s *Schedule) { h.define(s) }

// Handle records the actual scheduler context.
func (h testHandler) Handle(ctx context.Context) error {
	h.ran <- ctx
	return nil
}

// testScheduleRuntime isolates registration and execution from App services.
func testScheduleRuntime(t *testing.T) *Scheduler {
	t.Helper()
	engine := scheduler.New()
	t.Cleanup(func() {
		if err := engine.Shutdown(); err != nil {
			t.Error(err)
		}
	})
	return &Scheduler{Scheduler: engine}
}

// TestDefinedSchedule verifies timing, environment filtering and automatic handler binding.
func TestDefinedSchedule(t *testing.T) {
	t.Setenv("APP_ENV", "testing")
	engine := testScheduleRuntime(t)
	ran := make(chan context.Context, 1)
	calls := 0
	task := Defined(testHandler{define: func(d *Schedule) {
		calls++
		d.Name("check").EveryMinute().WithoutOverlapping().Environments("testing")
	}, ran: ran})
	interval, err := task.Interval()
	if err != nil || interval != time.Minute {
		t.Fatalf("interval %v: %v", interval, err)
	}
	skipped := Defined(testHandler{define: func(d *Schedule) {
		d.Name("skip").EveryFiveMinutes().Environments("production")
	}})
	if err := NewAppSchedules(task, skipped).Register(engine); err != nil {
		t.Fatal(err)
	}
	jobs := engine.Jobs()
	if calls != 1 || len(jobs) != 1 || jobs[0].Name() != "check" {
		t.Fatalf("definitions=%d jobs=%v", calls, jobs)
	}
	if err := jobs[0].RunNow(); err != nil {
		t.Fatal(err)
	}
	select {
	case ctx := <-ran:
		if ctx == nil {
			t.Fatal("missing execution context")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Handle was not invoked")
	}
}

// TestCalendarSchedule checks that a wall-clock cadence never becomes a fixed duration.
func TestCalendarSchedule(t *testing.T) {
	engine := testScheduleRuntime(t)
	for _, define := range []func(*Schedule){
		func(d *Schedule) { d.Name("daily").DailyAt("08:00").Timezone("Asia/Tokyo") },
		func(d *Schedule) { d.Name("cron").Timezone("Asia/Tokyo").Cron("0 8 * * *") },
	} {
		task := Defined(testHandler{define: define, ran: make(chan context.Context, 1)})
		if _, err := task.Interval(); err == nil {
			t.Fatal("calendar schedule reported a fixed interval")
		}
		if err := RegisterRecurring(engine, task); err != nil {
			t.Fatal(err)
		}
	}
	if len(engine.Jobs()) != 2 {
		t.Fatal("missing calendar jobs")
	}
	for _, job := range engine.Jobs() {
		next, err := job.NextRun()
		if err != nil || next.UTC().Format("15:04") != "23:00" {
			t.Fatalf("unexpected next run %v: %v", next, err)
		}
	}
}

// TestInvalidSchedule prevents an invalid definition from silently losing recurring work.
func TestInvalidSchedule(t *testing.T) {
	engine := testScheduleRuntime(t)
	for name, define := range map[string]func(*Schedule){
		"name":            func(d *Schedule) { d.EveryMinute() },
		"missing cadence": func(d *Schedule) { d.Name("missing") },
		"negative":        func(d *Schedule) { d.Name("bad").Every(-time.Second) },
		"zero":            func(d *Schedule) { d.Name("bad").Every(0) },
		"conflict":        func(d *Schedule) { d.Name("bad").EveryMinute().DailyAt("12:00") },
		"zone":            func(d *Schedule) { d.Name("bad").DailyAt("12:00").Timezone("Bad/Zone") },
		"clock":           func(d *Schedule) { d.Name("bad").DailyAt("25:72") },
		"cron":            func(d *Schedule) { d.Name("bad").Cron("invalid") },
	} {
		if err := RegisterRecurring(engine, Defined(testHandler{define: define})); err == nil {
			t.Errorf("accepted %s", name)
		}
	}
	if len(engine.Jobs()) != 0 {
		t.Fatal("invalid job registered")
	}
}

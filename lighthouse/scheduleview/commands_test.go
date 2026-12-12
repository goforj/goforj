package scheduleview

import (
	"context"
	"testing"
	"time"

	"goforj.dev/scheduler/v2"
)

// TestManualRun keeps a paused scheduler isolated from an operator's one-off execution.
func TestManualRun(t *testing.T) {
	s := scheduler.New()
	defer s.Stop()
	ran := make(chan struct{}, 1)
	job := s.EveryDuration(time.Hour).Name("send").Do(func(context.Context) error { ran <- struct{}{}; return nil })
	if err := job.Error(); err != nil {
		t.Fatal(err)
	}
	if err := s.PauseAll(); err != nil {
		t.Fatal(err)
	}
	rows := listSchedules(s)
	if len(rows) != 1 || rows[0].Name != "send" {
		t.Fatal(rows)
	}
	if err := s.Admin().RestartSchedule(rows[0].ID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ran:
	case <-time.After(3 * time.Second):
		t.Fatal("manual run skipped")
	}
	if !s.IsPausedAll() {
		t.Fatal("manual run resumed scheduler")
	}
}

package makecmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRemoveDiffNeverWrites checks that a creation-only flag cannot trigger a removal.
func TestRemoveDiffNeverWrites(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, cmd := range []interface{ Run() error }{
		&ControllerCmd{Remove: true, Diff: true}, &JobCmd{Remove: true, Diff: true}, &EventCmd{Remove: true, Diff: true},
		&CommandCmd{Remove: true, Diff: true}, &MigrationCmd{Remove: true, Diff: true}, &ModelCmd{Remove: true, Diff: true},
		&SubscriberCmd{Remove: true, Diff: true}, &ScheduleCmd{Remove: true, Diff: true}, &QueueCmd{Remove: true, Diff: true},
	} {
		if err := cmd.Run(); err == nil || !strings.Contains(err.Error(), "--diff") {
			t.Errorf("%T returned %v", cmd, err)
		}
	}
	if entries, err := os.ReadDir("."); err != nil || len(entries) != 0 {
		t.Fatalf("dry run wrote files: %v, %v", entries, err)
	}
}

// TestOwnerEditsSurviveGeneration verifies that a repeat never truncates an existing implementation.
func TestOwnerEditsSurviveGeneration(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("go.mod", []byte("module example.com/ledger\n"), 0644); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, path string
		run        func(plan *makerPlan) error
	}{
		{"Command", "internal/users/sync_cmd.go", func(plan *makerPlan) error {
			cmd := &CommandCmd{Name: "users:sync", OutputDir: defaultCommandOutputDir}
			return cmd.writeCommandFile(plan, cmd.resolveCommandTarget())
		}},
		{"Subscriber", "internal/users/saved_subscriber.go", func(plan *makerPlan) error {
			cmd := &SubscriberCmd{Name: "users:saved"}
			return cmd.writeSubscriberFile(plan, cmd.target())
		}},
		{"Schedule", "internal/users/daily_schedule.go", func(plan *makerPlan) error {
			cmd := &ScheduleCmd{OutputDir: "internal/users"}
			return cmd.writeScheduleFile(plan, scheduleTarget{structName: "DailySchedule", scheduleName: "users:daily", interval: "24h", outputPath: "internal/users/daily_schedule.go"})
		}},
		{"Controller", "internal/users/controller.go", func(plan *makerPlan) error {
			_, err := writeControllerFile(plan, "Users", "internal/users/controller.go", "/users")
			return err
		}},
		{"Job", "internal/users/notify_job.go", func(plan *makerPlan) error {
			_, err := (&JobCmd{OutputDir: "internal/users"}).writeJobFile(plan, "NotifyJob", "notify", "internal/users/notify_job.go")
			return err
		}},
		{"Event", "internal/users/saved_event.go", func(plan *makerPlan) error {
			return (&EventCmd{Name: "Users:Saved", OutputDir: defaultEventOutputDir}).Run()
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := func() error {
				var plan makerPlan
				if err := tc.run(&plan); err != nil {
					return err
				}
				return plan.apply()
			}
			if err := run(); err != nil {
				t.Fatal(err)
			}
			if err := run(); err != nil {
				t.Fatalf("identical repeat: %v", err)
			}
			const custom = "package users\n// Owner edit.\n"
			if err := os.WriteFile(tc.path, []byte(custom), 0644); err != nil {
				t.Fatal(err)
			}
			if err := run(); err == nil || !strings.Contains(err.Error(), tc.name+" already exists") || !strings.Contains(err.Error(), filepath.FromSlash(tc.path)) {
				t.Fatalf("missing conflict: %v", err)
			}
			if data, err := os.ReadFile(tc.path); err != nil || string(data) != custom {
				t.Fatalf("owner edit changed: %q, %v", data, err)
			}
		})
	}
}

// TestMakerSourceDestinations checks that invalid input and non-file destinations are safe.
func TestMakerSourceDestinations(t *testing.T) {
	dir := t.TempDir()
	src := []byte("package app")
	var plan makerPlan
	if created, err := plan.createSource("Job", dir, src); created || err == nil {
		t.Fatalf("created %s", dir)
	}
	if created, err := plan.createSource("Job", filepath.Join(dir, "invalid.go"), []byte("package")); created || err == nil {
		t.Fatal("published invalid Go")
	}
}

package makecmd

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestCreateDryRunNeverWrites covers every maker advertising a removal-only preview.
func TestCreateDryRunNeverWrites(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, cmd := range []interface{ Run() error }{
		&ControllerCmd{DryRun: true}, &JobCmd{DryRun: true}, &EventCmd{DryRun: true},
		&CommandCmd{DryRun: true}, &MigrationCmd{DryRun: true}, &ModelCmd{DryRun: true},
		&SubscriberCmd{DryRun: true}, &ScheduleCmd{DryRun: true}, &QueueCmd{DryRun: true},
	} {
		if err := cmd.Run(); !errors.Is(err, errCreateDryRun) {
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
		run        func() error
	}{
		{"Command", "internal/users/sync_cmd.go", func() error {
			cmd := &CommandCmd{Name: "users:sync", OutputDir: defaultCommandOutputDir}
			return cmd.writeCommandFile(cmd.resolveCommandTarget())
		}},
		{"Subscriber", "internal/users/saved_subscriber.go", func() error {
			cmd := &SubscriberCmd{Name: "users:saved"}
			return cmd.writeSubscriberFile(cmd.target())
		}},
		{"Schedule", "internal/users/daily_schedule.go", func() error {
			cmd := &ScheduleCmd{OutputDir: "internal/users"}
			return cmd.writeScheduleFile("DailySchedule", "users:daily", "24h", "internal/users/daily_schedule.go")
		}},
		{"Controller", "internal/users/controller.go", func() error {
			_, err := writeControllerFile("Users", "internal/users/controller.go", "/users")
			return err
		}},
		{"Job", "internal/users/notify_job.go", func() error {
			_, err := (&JobCmd{OutputDir: "internal/users"}).writeJobFile("NotifyJob", "notify", "internal/users/notify_job.go")
			return err
		}},
		{"Event", "internal/users/saved_event.go", func() error { return (&EventCmd{Name: "Users:Saved", OutputDir: defaultEventOutputDir}).Run() }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.run(); err != nil {
				t.Fatal(err)
			}
			if err := tc.run(); err != nil {
				t.Fatalf("identical repeat: %v", err)
			}
			const custom = "package users\n// Owner edit.\n"
			if err := os.WriteFile(tc.path, []byte(custom), 0644); err != nil {
				t.Fatal(err)
			}
			if err := tc.run(); err == nil || !strings.Contains(err.Error(), tc.name+" already exists") || !strings.Contains(err.Error(), filepath.FromSlash(tc.path)) {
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
	for _, path := range []string{dir, filepath.Join(dir, "missing", "job.go")} {
		if created, err := createMakerSource("Job", path, src); created || err == nil {
			t.Fatalf("created %s", path)
		}
	}
	if created, err := createMakerSource("Job", filepath.Join(dir, "invalid.go"), []byte("package")); created || err == nil {
		t.Fatal("published invalid Go")
	}
}

package compose

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
)

// ErrMigrationUnconfirmed means Compose started a detached migration but
// Docker did not provide a reliable exit status. Replaying it requires review.
var ErrMigrationUnconfirmed = errors.New("migration started without a confirmed result")

// MigrationPlan uses the caller's Docker destination, Compose files and progress policy.
type MigrationPlan struct {
	Inputs Inputs
	// BuildServices limits builds when a migration shares its image with a runtime service.
	BuildServices []string
	// ImagesReady skips building only when the caller has verified the images under the host lock.
	ImagesReady bool
	// ShowLogs permits App output only after an explicit operator request.
	ShowLogs bool
	// LogsCommand identifies the destination for a separate, explicit log request.
	LogsCommand string
	Compose     func(...string) *exec.Cmd
	Docker      func(...string) *exec.Cmd
	Run         func(*exec.Cmd) error
}

// RuntimeServices excludes one-shot migrations. An empty selection would tell
// Compose to operate on every service, including completed migrations.
func RuntimeServices(enabled, migrations []string) ([]string, error) {
	var runtime []string
	for _, name := range enabled {
		if !slices.Contains(migrations, name) {
			runtime = append(runtime, name)
		}
	}
	if len(runtime) == 0 {
		return nil, errors.New("no runtime services selected")
	}
	return runtime, nil
}

// Prepare builds the release and finishes migrations while the current App is still serving.
// The caller can check readiness before using the returned arguments to replace runtime services.
func (plan MigrationPlan) Prepare(migrations, enabled []string) ([]string, error) {
	for _, migration := range migrations {
		if strings.HasPrefix(migration, "-") || !slices.Contains(enabled, migration) {
			return nil, fmt.Errorf("migration service %q is unavailable", migration)
		}
	}
	runtime, err := RuntimeServices(enabled, migrations)
	if err != nil {
		return nil, err
	}
	run := func(args ...string) error { return plan.Run(plan.Compose(args...)) }
	if !plan.ImagesReady {
		if err := run(append([]string{"build"}, plan.BuildServices...)...); err != nil {
			return nil, fmt.Errorf("build release: %w", err)
		}
	}
	for _, migration := range migrations {
		if err := plan.Inputs.CheckEnvironment(); err != nil {
			return nil, err
		}
		// Each attempt needs a fresh exit status even when the App binary is unchanged.
		if err := run("up", "--detach", "--no-build", "--force-recreate", migration); err != nil {
			return nil, fmt.Errorf("start migration %s: %w", migration, err)
		}
		code, err := plan.migrationStatus(migration)
		if err != nil || code != 0 {
			logsCommand := plan.LogsCommand
			if logsCommand == "" {
				logsCommand = "forj logs"
			}
			if err != nil {
				return nil, fmt.Errorf("%w: %w. Check %s --tail 30 %s before retrying", ErrMigrationUnconfirmed, err, logsCommand, migration)
			}
			if plan.ShowLogs {
				logs := plan.Compose("logs", "--tail", "30", migration)
				logs.Stdout, logs.Stderr = os.Stderr, os.Stderr
				_ = logs.Run()
			}
			return nil, fmt.Errorf("migration %s failed before App replacement: exit status %d. Check %s --tail 30 %s", migration, code, logsCommand, migration)
		}
	}
	if err := plan.Inputs.CheckEnvironment(); err != nil {
		return nil, err
	}
	// Explicit service selection prevents Compose from scheduling a second migration.
	args := []string{"up", "--detach", "--wait", "--no-build", "--no-deps"}
	return append(args, runtime...), nil
}

// migrationStatus requires a single Linux container exit code. Losing either
// observation cannot tell us whether a detached schema change already committed.
func (plan MigrationPlan) migrationStatus(service string) (uint64, error) {
	raw, err := plan.Compose("ps", "--all", "--quiet", service).Output()
	if err != nil {
		return 0, fmt.Errorf("expected one container for migration %s: %w", service, err)
	}
	ids := strings.Fields(string(raw))
	if len(ids) != 1 {
		return 0, fmt.Errorf("expected one container for migration %s", service)
	}
	status, err := plan.Docker("wait", ids[0]).Output()
	if err != nil {
		return 0, fmt.Errorf("wait for migration %s: %w", service, err)
	}
	code, err := strconv.ParseUint(strings.TrimSpace(string(status)), 10, 8)
	if err != nil {
		return 0, fmt.Errorf("invalid exit status for migration %s", service)
	}
	return code, nil
}

package forj

import (
	"os"
	"sync/atomic"

	"goforj.dev/internal/clioutput"
	"goforj.dev/internal/devwatch"
	"goforj.dev/project"
)

// devInitialLaunch lets the first managed runtime reuse the private executable already launched for migrations.
type devInitialLaunch struct {
	services         devBackgroundServices
	pending          atomic.Pointer[devwatch.PreparedExecutable]
	source, copyInfo os.FileInfo
}

// migrationCommand shares a snapshot only when one conventional App owns both commands.
func (l *devInitialLaunch) migrationCommand(config *project.Config) (string, error) {
	fallback := devAutoMigrateShellCommand(config)
	if l == nil || len(config.Dev.Apps) != 1 {
		return fallback, nil
	}
	jobs := devBuildJobs(config)
	if len(jobs) != 1 {
		return fallback, nil
	}
	job := jobs[0]
	app := job.app
	if job.dir != "" || job.command != conventionalDevAppBuildCommand(config, app).Exec || !appRenderComponents(config, app).HasRuntime() {
		return fallback, nil
	}
	binary := conventionalDevAppRuntimeCommand(app).Exec
	run := config.Dev.Apps[app.Name].Run
	if fallback != binary+" migrate" || (run != nil && (run.Disabled || (!run.IsConventional() && !isExplicitConventionalDevRuntime(run, binary)))) {
		return fallback, nil
	}
	source, err := os.Stat(binary)
	if err != nil {
		return "", err
	}
	snapshot, err := devwatch.PrepareExecutable(binary)
	if err != nil {
		return "", err
	}
	info, err := os.Lstat(snapshot.Path())
	if err != nil {
		_ = snapshot.Cleanup()
		return "", err
	}
	l.source, l.copyInfo = source, info
	l.pending.Store(snapshot)
	return clioutput.ShellQuote(snapshot.Path()) + " migrate", nil
}

// take transfers ownership once. A rebuild or a migration that modified the copy forces a fresh snapshot.
func (l *devInitialLaunch) take(path string) (*devwatch.PreparedExecutable, error) {
	if l != nil {
		if snapshot := l.pending.Swap(nil); snapshot != nil {
			if unchangedDevExecutable(path, l.source) && unchangedDevExecutable(snapshot.Path(), l.copyInfo) {
				return snapshot, nil
			}
			_ = snapshot.Cleanup()
		}
	}
	return devwatch.PrepareExecutable(path)
}

// unchangedDevExecutable checks both atomic replacement and in-place edits since preparation.
func unchangedDevExecutable(path string, before os.FileInfo) bool {
	info, err := os.Lstat(path)
	return err == nil && os.SameFile(info, before) && info.Size() == before.Size() &&
		info.ModTime().Equal(before.ModTime()) && info.Mode() == before.Mode()
}

// cleanup releases an unclaimed snapshot if setup fails before the watcher owns it.
func (l *devInitialLaunch) cleanup() {
	if snapshot := l.pending.Swap(nil); snapshot != nil {
		_ = snapshot.Cleanup()
	}
}

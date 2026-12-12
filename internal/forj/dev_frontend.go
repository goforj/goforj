package forj

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"goforj.dev/internal/appassets"
	"goforj.dev/internal/build"
	"goforj.dev/internal/projectlayout"
	"goforj.dev/project"
)

// starterFrontend limits reuse and parallel setup to the generated Vite workflow.
// Custom hooks, shared workspaces and additional SPAs keep their declared order.
func starterFrontend(config *project.Config, tasks []project.DevTask) (appassets.Asset, bool) {
	apps := selectedStructuredDevApps(config)
	if len(apps) != 1 || len(apps[0].config.SPAs) != 1 {
		return appassets.Asset{}, false
	}
	app := project.AppForName(apps[0].name)
	spa := apps[0].config.SPAs[generatedFrontendSPAName]
	root := projectlayout.FrontendDir(".", app)
	if !spa.Vite || filepath.Clean(spa.Path) != filepath.Clean(root) || spa.Build != generatedFrontendSPABuildCommand {
		return appassets.Asset{}, false
	}
	if len(tasks) == 2 && isGeneratedDockerComposeUpTask(tasks[0]) {
		tasks = tasks[1:]
	}
	if len(tasks) != 1 || tasks[0] != generatedDevFrontendInstallTask(app) {
		return appassets.Asset{}, false
	}
	if !starterBuildScripts(root) {
		return appassets.Asset{}, false
	}
	return appassets.Asset{
		App: app.Name, Name: generatedFrontendSPAName, Root: root,
		Prepare: generatedFrontendNPMInstallCommand, Command: spa.Build,
	}, true
}

// starterBuildScripts excludes npm lifecycle hooks that might require a running service.
func starterBuildScripts(root string) bool {
	data, err := os.ReadFile(filepath.Join(root, "package.json"))
	var pkg struct {
		Scripts    map[string]string
		Workspaces json.RawMessage
	}
	if err != nil || json.Unmarshal(data, &pkg) != nil || pkg.Workspaces != nil {
		return false
	}
	for _, hook := range []string{"preinstall", "install", "postinstall", "prepublish", "preprepare", "prepare", "postprepare", "prebuild", "postbuild"} {
		if pkg.Scripts[hook] != "" {
			return false
		}
	}
	switch pkg.Scripts["build"] {
	case "vue-tsc --noEmit && vite build", "tsc -b && vite build", "vite build":
		return true
	default:
		return false
	}
}

// currentDevFrontend requires a dev receipt since ordinary builds can reuse dist without node_modules.
func currentDevFrontend(asset appassets.Asset) bool {
	asset.DevKey = appassets.DevKey(".", asset.Root)
	if asset.DevKey == "" {
		return false
	}
	current, err := appassets.Current(".", asset)
	return err == nil && current
}

// prepareDevAssets joins independent dependency setup before publishing the embedded frontend.
func prepareDevAssets(preparation *devDatabasePreparation, tasks []project.DevTask, out, errOut io.Writer, progress *devStartupProgress) error {
	config := preparation.config
	asset, generated := starterFrontend(config, tasks)
	if generated && currentDevFrontend(asset) {
		if len(tasks) == 1 {
			return nil
		}
		if err := runDevTasks(tasks[:1], progress); err != nil {
			return err
		}
		// Compose may spend minutes pulling images while the developer edits the project.
		if currentDevFrontend(asset) {
			return nil
		}
		tasks = tasks[1:]
	}
	if generated && len(tasks) == 2 {
		if err := runDevComposeAndInstall(preparation.ctx, tasks[0], tasks[1], progress); err != nil {
			return err
		}
	} else if err := runDevPreTasks(preparation, tasks, out, errOut, progress); err != nil {
		return err
	}
	// Capture inputs before compilation so edits made during the build invalidate the next start.
	var devKey string
	if generated {
		devKey = appassets.DevKey(".", asset.Root)
	}
	_, err := runDevInitialSPABuilds(config, out, errOut, progress, devKey)
	return err
}

// runDevComposeAndInstall lets Compose own the terminal while npm buffers its diagnostics.
func runDevComposeAndInstall(ctx context.Context, compose, install project.DevTask, progress *devStartupProgress) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		finish := progress.phase("task", install.Name)
		tail := newDevTaskOutputTail(40)
		result, err := newDevTaskCommand(install, nil, io.Discard, io.Discard, tail).WithContext(ctx).Run()
		finish(err == nil && result.OK())
		switch {
		case err != nil:
			done <- devTaskFailureError(install.Name, err.Error(), tail.String())
		case !result.OK():
			done <- devTaskFailureError(install.Name, fmt.Sprintf("failed with exit code %d", result.ExitCode), tail.String())
		default:
			done <- nil
		}
	}()
	if err := runDevTasks([]project.DevTask{compose}, progress); err != nil {
		cancel()
		<-done
		return err
	}
	select {
	case err := <-done:
		return err
	default:
		return runWithLoader(install.Name, func() error { return <-done })
	}
}

// freshStarterJob delegates npm to the managed build only on a first install.
// Existing installations need the dev cache checks around Compose, including edits during startup.
func freshStarterJob(config *project.Config, tasks []project.DevTask) (devBuildJob, bool) {
	if len(config.Dev.Apps) != 1 {
		return devBuildJob{}, false
	}
	asset, ok := starterFrontend(config, tasks)
	if !ok {
		return devBuildJob{}, false
	}
	if _, err := os.Lstat(filepath.Join(asset.Root, "node_modules")); !os.IsNotExist(err) && !appassets.HasInstall(".", asset) {
		return devBuildJob{}, false
	}
	command := config.Dev.Apps[asset.App].Build
	if command != nil && (command.WorkDir != "" || len(command.Env) > 0) {
		return devBuildJob{}, false
	}
	jobs := devBuildJobs(config)
	if len(jobs) != 1 || jobs[0].command != conventionalDevAppBuildCommand(config, jobs[0].app).Exec {
		return devBuildJob{}, false
	}
	return jobs[0], true
}

// runFreshStarterBuild lets Compose own the terminal while the build prepares Go and frontend assets together.
func runFreshStarterBuild(ctx context.Context, job devBuildJob, tasks []project.DevTask, out, errOut io.Writer, progress *devStartupProgress) (err error) {
	label := "Building " + job.app.Name + " and frontend"
	finish := progress.phase("frontend.build", label)
	defer func() { finish(err == nil) }()
	clearDevBuildReadyStamps([]devBuildJob{job})
	done := make(chan devBuildResult, 1)
	go func() { done <- runDevBuildJobBufferedPhase(job, build.DevBuildPhaseStarter, false) }()
	// The managed build owns the final npm task. Only the optional Compose task remains.
	composeErr := runDevTasks(tasks[:len(tasks)-1], progress)
	var result devBuildResult
	wait := func() error { result = <-done; return nil }
	if composeErr == nil && usesDevBootstrapConsole(out, errOut) {
		if err := runWithLoader(label, wait); err != nil {
			<-done
			return err
		}
	} else {
		result = <-done
	}
	if composeErr != nil {
		return composeErr
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if result.err != nil {
		writeDevBuildFailureOutput(out, errOut, result)
		return fmt.Errorf("initial forj build failed: %w", result.err)
	}
	writeDevBuildBufferedOutput(out, errOut, result)
	return publishDevBuildReadyStamp(job.app)
}

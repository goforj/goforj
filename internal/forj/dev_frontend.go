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
		Templ:   appRenderStarterKit(config, app) == project.StarterKitTemplHTMX,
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

// devStarterBuild shares Compose startup with either a fresh bundle or a cached Go build.
type devStarterBuild struct {
	job      devBuildJob
	asset    appassets.Asset
	phase    string
	services *devBackgroundServices
	config   *project.Config
}

// starterBuildJob lets the managed build refresh stale frontend assets alongside Compose.
func starterBuildJob(config *project.Config, tasks []project.DevTask) (devStarterBuild, bool) {
	if len(config.Dev.Apps) != 1 {
		return devStarterBuild{}, false
	}
	asset, ok := starterFrontend(config, tasks)
	if !ok {
		return devStarterBuild{}, false
	}
	command := config.Dev.Apps[asset.App].Build
	if command != nil && (command.WorkDir != "" || len(command.Env) > 0) {
		return devStarterBuild{}, false
	}
	jobs := devBuildJobs(config)
	if len(jobs) != 1 || jobs[0].command != conventionalDevAppBuildCommand(config, jobs[0].app).Exec {
		return devStarterBuild{}, false
	}
	plan := devStarterBuild{job: jobs[0], asset: asset}
	if _, err := os.Lstat(filepath.Join(asset.Root, "node_modules")); os.IsNotExist(err) || appassets.HasInstall(".", asset) {
		plan.phase = build.DevBuildPhaseStarter
		return plan, true
	}
	if len(tasks) != 2 {
		return devStarterBuild{}, false
	}
	// Untracked inputs such as linked packages still need ordered setup.
	plan.asset.DevKey = appassets.DevKey(".", asset.Root)
	if plan.asset.DevKey == "" {
		return devStarterBuild{}, false
	}
	current, err := appassets.Current(".", plan.asset)
	if err != nil {
		return devStarterBuild{}, false
	}
	if !current {
		plan.phase = build.DevBuildPhaseStarter
	}
	return plan, true
}

// prepareDevStartup keeps ordered setup as the fallback when a starter changes during Compose.
func prepareDevStartup(preparation *devDatabasePreparation, tasks []project.DevTask, out, errOut io.Writer, progress *devStartupProgress) (bool, error) {
	var services *devBackgroundServices
	if preparation.initial != nil {
		services = &preparation.initial.services
	}
	if plan, ok := starterBuildJob(preparation.config, tasks); ok {
		plan.services, plan.config = services, preparation.config
		built, err := runStarterBuild(preparation.ctx, plan, tasks, out, errOut, progress)
		if err != nil || built {
			return built, err
		}
		// Compose already started. Only the generated npm task remains.
		tasks = tasks[1:]
	} else if len(tasks) == 1 && isGeneratedDockerComposeUpTask(tasks[0]) {
		if err := services.run(preparation.ctx, preparation.config, tasks, out, progress); err != nil {
			return false, err
		}
		tasks = nil
	}
	return false, prepareDevAssets(preparation, tasks, out, errOut, progress)
}

// runStarterBuild lets Compose own the terminal while the build prepares Go and frontend assets together.
func runStarterBuild(ctx context.Context, plan devStarterBuild, tasks []project.DevTask, out, errOut io.Writer, progress *devStartupProgress) (built bool, err error) {
	job := plan.job
	label := "Building " + job.app.Name
	if plan.phase == build.DevBuildPhaseStarter {
		label += " and frontend"
	}
	finish := progress.phase("frontend.build", label)
	defer func() { finish(err == nil) }()
	clearDevBuildReadyStamps([]devBuildJob{job})
	done := make(chan devBuildResult, 1)
	go func() { done <- runDevBuildJobBufferedPhase(job, plan.phase, false) }()
	// The final npm task is either cached or owned by the managed build. Only the optional Compose task remains.
	composeErr := plan.services.run(ctx, plan.config, tasks[:len(tasks)-1], out, progress)
	var result devBuildResult
	wait := func() error { result = <-done; return nil }
	if composeErr == nil && usesDevBootstrapConsole(out, errOut) {
		if err := runWithLoader(label, wait); err != nil {
			<-done
			return false, err
		}
	} else {
		result = <-done
	}
	if composeErr != nil {
		return false, composeErr
	}
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if result.err != nil {
		writeDevBuildFailureOutput(out, errOut, result)
		return false, fmt.Errorf("initial forj build failed: %w", result.err)
	}
	// Recheck inputs after slow image pulls before allowing the cached App to run.
	if plan.asset.DevKey != "" && !currentDevFrontend(plan.asset) {
		clearDevBuildReadyStamps([]devBuildJob{job})
		return false, nil
	}
	writeDevBuildBufferedOutput(out, errOut, result)
	return true, publishDevBuildReadyStamp(job.app)
}

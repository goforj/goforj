package build

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"goforj.dev/internal/appassets"
	"goforj.dev/internal/devwatch"
	"goforj.dev/project"
)

const (
	currentAssetsStatus           = "current"
	conventionalSPAInstallCommand = "npm install --no-audit --no-fund --loglevel=error"
	conventionalSPABuildCommand   = "npm run build -s -- --logLevel error"
)

// configuredAppAssets resolves every explicit SPA ownership record without adding a second build configuration surface.
func configuredAppAssets(root string) ([]appassets.Asset, error) {
	config, err := project.LoadProjectConfigAt(root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("load project config for frontend assets: %w", err)
	}
	appNames := make([]string, 0, len(config.Dev.Apps))
	for appName := range config.Dev.Apps {
		appNames = append(appNames, appName)
	}
	sort.Strings(appNames)
	assets := make([]appassets.Asset, 0)
	for _, appName := range appNames {
		configured := config.Dev.Apps[appName]
		names := make([]string, 0, len(configured.SPAs))
		for name := range configured.SPAs {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			spa := configured.SPAs[name]
			command := strings.TrimSpace(spa.Build)
			if command == "" {
				command = conventionalSPABuildCommand
			}
			prepare := ""
			if usesNPMCommand(command) {
				prepare = conventionalSPAInstallCommand
			}
			assets = append(assets, appassets.Asset{
				App:     appName,
				Templ:   name == "frontend" && usesTemplHTMX(config, project.AppForName(appName)),
				Name:    name,
				Root:    spa.Path,
				Prepare: prepare,
				Command: command,
			})
		}
	}
	return assets, nil
}

// prepareTemplAssets refreshes CSS before dev compiles the embedded bundle.
// The SPA watcher sees frontend edits, but .templ files live outside its root.
func (p Pipeline) prepareTemplAssets(root string) (string, error) {
	assets, err := configuredAppAssets(root)
	if err != nil {
		return "", err
	}
	app := ActiveApp()
	for _, asset := range assets {
		if asset.Templ && asset.App == app.Name {
			// Reinstalling rewrites package-lock.json and triggers the SPA watcher again.
			asset.SkipInstall = true
			return p.prepareAssets(root, []appassets.Asset{asset})
		}
	}
	return "", nil
}

// usesNPMCommand limits automatic dependency setup to SPAs whose configured build explicitly selects npm.
func usesNPMCommand(command string) bool {
	fields := strings.Fields(command)
	return len(fields) > 0 && fields[0] == "npm"
}

// prepareAppAssets builds stale SPAs and records their metadata only after successful output publication.
func prepareAppAssets(root string, assets []appassets.Asset) (string, error) {
	return prepareAppAssetsWithRunner(root, assets, runAppAssetCommand)
}

// assetCommandRunner isolates phased subprocess execution from freshness and publication tests.
type assetCommandRunner func(root string, asset appassets.Asset, phase string, command string) error

// prepareAppAssetsWithRunner applies the asset transaction around an injectable command boundary.
func prepareAppAssetsWithRunner(root string, assets []appassets.Asset, run assetCommandRunner) (string, error) {
	if len(assets) == 0 {
		return "", nil
	}
	built := 0
	for _, asset := range assets {
		current, err := appassets.Current(root, asset)
		if err != nil {
			return "", fmt.Errorf("inspect SPA %s/%s: %w", asset.App, asset.Name, err)
		}
		if current {
			continue
		}
		if !asset.SkipInstall && strings.TrimSpace(asset.Prepare) != "" {
			if err := run(root, asset, "prepare", asset.Prepare); err != nil {
				return "", fmt.Errorf("prepare SPA %s/%s dependencies: %w", asset.App, asset.Name, err)
			}
		}
		if err := run(root, asset, "build", asset.Command); err != nil {
			return "", fmt.Errorf("build SPA %s/%s: %w", asset.App, asset.Name, err)
		}
		if err := appassets.Record(root, asset); err != nil {
			return "", fmt.Errorf("record SPA %s/%s build: %w", asset.App, asset.Name, err)
		}
		built++
	}
	if built == 0 {
		return currentAssetsStatus, nil
	}
	if built == 1 {
		return "1 built", nil
	}
	return fmt.Sprintf("%d built", built), nil
}

// runAppAssetCommand executes one frontend phase through the shared cross-platform process supervisor.
func runAppAssetCommand(root string, asset appassets.Asset, phase string, command string) error {
	supervisor := devwatch.NewSupervisor(devwatch.SupervisorOptions{})
	defer supervisor.Close()
	stdout, stderr, reveal := appAssetCommandWriters(phase, os.Stdout, os.Stderr)
	exit, err := supervisor.Run(context.Background(), phase+" SPA "+asset.App+"/"+asset.Name, devwatch.Command{
		Shell:  command,
		Dir:    rootedBuildPath(root, asset.Root),
		Stdout: stdout,
		Stderr: stderr,
	})
	if err != nil {
		reveal()
		return err
	}
	if !exit.OK() {
		reveal()
		return fmt.Errorf("exited with code %d", exit.ExitCode)
	}
	return nil
}

// appAssetCommandWriters buffers dependency setup while leaving build output visible and returns a failure reveal function.
func appAssetCommandWriters(phase string, visibleStdout io.Writer, visibleStderr io.Writer) (io.Writer, io.Writer, func()) {
	if phase != "prepare" {
		return visibleStdout, visibleStderr, func() {}
	}
	var capturedStdout bytes.Buffer
	var capturedStderr bytes.Buffer
	reveal := func() {
		_, _ = capturedStdout.WriteTo(visibleStdout)
		_, _ = capturedStderr.WriteTo(visibleStderr)
	}
	return &capturedStdout, &capturedStderr, reveal
}

// prepareStarterAssets lets Wire and API indexing progress during npm install and the first frontend build.
func (c *Cmd) prepareStarterAssets(root string, assets []appassets.Asset) (string, error) {
	if len(assets) != 1 || assets[0].Command != conventionalSPABuildCommand || assets[0].Prepare != conventionalSPAInstallCommand {
		return prepareAppAssets(root, assets)
	}
	asset := assets[0]
	if !appassets.TakeInstall(root, asset) {
		if err := runAppAssetCommand(root, asset, "prepare", asset.Prepare); err != nil {
			return "", fmt.Errorf("install frontend dependencies: %w", err)
		}
	}
	dir := rootedBuildPath(root, asset.Root)
	asset.DevKey = appassets.DevKey(root, dir)
	return c.buildStarterFrontend(root, asset, runAppAssetCommand)
}

// buildStarterFrontend lets the linker consume Vite's output while TypeScript still checks types.
// Only a successful pair can publish the receipt or replace the runnable binary.
func (c *Cmd) buildStarterFrontend(root string, asset appassets.Asset, run assetCommandRunner) (string, error) {
	if !canSplitStarterBuild(rootedBuildPath(root, asset.Root)) || c.Profile {
		if err := run(root, asset, "build", asset.Command); err != nil {
			return "", err
		}
		return "1 built", appassets.Record(root, asset)
	}
	checked := make(chan error, 1)
	go func() { checked <- run(root, asset, "typecheck", "npm run typecheck -s") }()
	if err := run(root, asset, "build", "npm run build-only -s -- --logLevel error"); err != nil {
		return "", errors.Join(err, <-checked)
	}
	c.pendingFrontend = func() error {
		if err := <-checked; err != nil {
			return fmt.Errorf("frontend type check: %w", err)
		}
		return appassets.Record(root, asset)
	}
	return "bundled", nil
}

// finishFrontend joins the optional check exactly once, including on a failed Go build.
func (c *Cmd) finishFrontend() error {
	if c.pendingFrontend == nil {
		return nil
	}
	finish := c.pendingFrontend
	c.pendingFrontend = nil
	return finish()
}

// canSplitStarterBuild protects owner-defined commands and npm lifecycle hooks from reordering.
func canSplitStarterBuild(dir string) bool {
	data, err := os.ReadFile(filepath.Join(dir, "package.json"))
	var pkg struct {
		Scripts    map[string]string
		Workspaces json.RawMessage
	}
	if err != nil || json.Unmarshal(data, &pkg) != nil || pkg.Workspaces != nil {
		return false
	}
	for _, hook := range []string{"prebuild", "postbuild", "pretypecheck", "posttypecheck", "prebuild-only", "postbuild-only"} {
		if pkg.Scripts[hook] != "" {
			return false
		}
	}
	check := pkg.Scripts["typecheck"]
	return (check == "vue-tsc --noEmit" || check == "tsc -b" && typeCheckOnly(dir)) &&
		pkg.Scripts["build"] == check+" && vite build" && pkg.Scripts["build-only"] == "vite build"
}

// typeCheckOnly keeps Vite behind tsc when a project can emit files that the bundle consumes.
func typeCheckOnly(dir string) bool {
	data, err := os.ReadFile(filepath.Join(dir, "tsconfig.json"))
	var config struct {
		CompilerOptions struct{ NoEmit bool }
		References      []json.RawMessage
		Extends         json.RawMessage
	}
	return err == nil && json.Unmarshal(data, &config) == nil && config.CompilerOptions.NoEmit && len(config.References) == 0 && config.Extends == nil
}

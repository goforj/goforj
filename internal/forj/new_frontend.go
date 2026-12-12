package forj

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"

	"goforj.dev/internal/appassets"
	"goforj.dev/internal/devwatch"
	"goforj.dev/internal/projectlayout"
	"goforj.dev/project"
)

// newFrontendAsset identifies the default starter shared by project creation and the first dev build.
func newFrontendAsset() appassets.Asset {
	app := project.DefaultApp()
	return appassets.Asset{App: app.Name, Name: generatedFrontendSPAName, Root: projectlayout.FrontendDir(".", app)}
}

// newFrontendInstalled keeps the setup hints accurate when npm is unavailable.
func newFrontendInstalled(root string) bool {
	return appassets.HasInstall(root, newFrontendAsset())
}

// installNewFrontend overlaps npm with Go generation. A missing tool or failed install leaves setup to dev.
func installNewFrontend(ctx context.Context, root string, kit project.StarterKit) bool {
	asset := newFrontendAsset()
	dir := filepath.Join(root, asset.Root)
	source, err := starterKitFrontendSource(kit)
	if err != nil {
		return false
	}
	// Leave existing dependencies and owner-edited manifests to the normal dev workflow.
	if _, err := os.Lstat(filepath.Join(dir, "node_modules")); !os.IsNotExist(err) || !starterManifestsMatch(dir, source) {
		return false
	}
	// Go skips hidden directories during module discovery. npm removes optional
	// platform packages as it installs, so only expose the completed tree.
	stage, err := os.MkdirTemp(dir, ".forj-npm-")
	if err != nil {
		return false
	}
	defer os.RemoveAll(stage)
	for _, name := range []string{"package.json", "package-lock.json"} {
		data, err := templatesFS.ReadFile(source + "/" + name)
		if err != nil || os.WriteFile(filepath.Join(stage, name), data, 0644) != nil {
			return false
		}
	}
	supervisor := devwatch.NewSupervisor(devwatch.SupervisorOptions{})
	defer supervisor.Close()
	exit, err := supervisor.Run(ctx, "Install frontend dependencies", devwatch.Command{
		Args: []string{"npm", "ci", "--no-audit", "--no-fund", "--loglevel=error", "--fetch-retries=0", "--workspaces=false"},
		Dir:  stage, Stdout: io.Discard, Stderr: io.Discard,
	})
	if err != nil || !exit.OK() || ctx.Err() != nil || !starterManifestsMatch(dir, source) {
		return false
	}
	if err := os.Rename(filepath.Join(stage, "node_modules"), filepath.Join(dir, "node_modules")); err != nil {
		return false
	}
	return appassets.RecordInstall(root, asset)
}

// starterManifestsMatch prevents automatic install or reuse after an owner edits the shipped dependencies.
func starterManifestsMatch(dir, source string) bool {
	// The staging directory cannot inherit a frontend-local npm configuration.
	if _, err := os.Lstat(filepath.Join(dir, ".npmrc")); !os.IsNotExist(err) {
		return false
	}
	for _, name := range []string{"package.json", "package-lock.json"} {
		expected, err := templatesFS.ReadFile(source + "/" + name)
		if err != nil {
			return false
		}
		actual, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || !bytes.Equal(actual, expected) {
			return false
		}
	}
	return true
}

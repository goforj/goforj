package projectlayout

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/goforj/goforj/project"
)

// Discovery is an immutable inventory of Apps proven by conventional filesystem ownership markers.
type Discovery struct {
	namedApps []project.App
}

// NormalizeApp fills omitted paths from GoForj's conventional App layout while preserving explicit overrides.
func NormalizeApp(app project.App) project.App {
	if strings.TrimSpace(app.Name) == "" {
		return project.DefaultApp()
	}
	defaults := project.AppForName(app.Name)
	if app.Entrypoint == "" {
		app.Entrypoint = defaults.Entrypoint
	}
	if app.AppDir == "" {
		app.AppDir = defaults.AppDir
	}
	if app.WireDir == "" {
		app.WireDir = defaults.WireDir
	}
	return app
}

// Entrypoint roots an App's main package so callers can target another project without changing process state.
func Entrypoint(root string, app project.App) string {
	return rootedPath(root, NormalizeApp(app).Entrypoint)
}

// CommandDir derives the command package from the canonical entrypoint instead of duplicating that relationship.
func CommandDir(root string, app project.App) string {
	return filepath.Dir(Entrypoint(root, app))
}

// AppDir roots App-owned composition while retaining any explicit layout override.
func AppDir(root string, app project.App) string {
	return rootedPath(root, NormalizeApp(app).AppDir)
}

// WireDir roots App-owned dependency injection while retaining any explicit layout override.
func WireDir(root string, app project.App) string {
	return rootedPath(root, NormalizeApp(app).WireDir)
}

// FrontendDir keeps editable frontend sources beside the command package that embeds their output.
func FrontendDir(root string, app project.App) string {
	return filepath.Join(CommandDir(root, app), "frontend")
}

// FrontendDistIndex centralizes the placeholder required for App binaries to compile before a frontend build exists.
func FrontendDistIndex(root string, app project.App) string {
	return filepath.Join(FrontendDir(root, app), "dist", "index.html")
}

// RuntimeExecutable preserves shell-executable spelling while allowing commands to target an explicit project root.
func RuntimeExecutable(root string, app project.App) string {
	app = NormalizeApp(app)
	return explicitRuntimePath(root, app.Name)
}

// RuntimeBinary provides the filesystem form used when inspecting or removing a built App artifact.
func RuntimeBinary(root string, app project.App) string {
	app = NormalizeApp(app)
	return rootedPath(root, filepath.Join("bin", app.Name))
}

// RuntimeReadyStamp keeps App restarts behind the publication marker written only after a successful build.
func RuntimeReadyStamp(root string, app project.App) string {
	app = NormalizeApp(app)
	return explicitRuntimePath(root, "."+app.Name+".ready")
}

// Discover reports filesystem failures while retaining Apps proven by readable markers, so compatibility callers can safely use the partial inventory.
func Discover(root string) (Discovery, error) {
	return discover(root, discoveryFiles{stat: os.Stat, readDir: os.ReadDir, readFile: os.ReadFile})
}

// DiscoverFS uses the same App markers through a caller-provided filesystem, allowing inspection to retain os.Root confinement.
func DiscoverFS(files fs.FS) (Discovery, error) {
	return discover(".", discoveryFiles{
		stat:     func(name string) (fs.FileInfo, error) { return fs.Stat(files, filepath.ToSlash(name)) },
		readDir:  func(name string) ([]fs.DirEntry, error) { return fs.ReadDir(files, filepath.ToSlash(name)) },
		readFile: func(name string) ([]byte, error) { return fs.ReadFile(files, filepath.ToSlash(name)) },
	})
}

// discoveryFiles keeps marker policy shared while allowing each caller to choose its filesystem boundary.
type discoveryFiles struct {
	stat     func(string) (fs.FileInfo, error)
	readDir  func(string) ([]fs.DirEntry, error)
	readFile func(string) ([]byte, error)
}

// discover builds one stable App inventory without changing the filesystem operations chosen by its caller.
func discover(root string, files discoveryFiles) (Discovery, error) {
	names, err := discoverConventionalAppNames(root, files)
	apps := make([]project.App, 0, len(names))
	for name := range names {
		if name == project.DefaultAppName || !project.IsSafeAppName(name) || project.IsReservedAppName(name) {
			continue
		}
		apps = append(apps, project.AppForName(name))
	}
	sort.Slice(apps, func(i int, j int) bool {
		return apps[i].Name < apps[j].Name
	})
	return Discovery{namedApps: apps}, err
}

// NamedApps returns a copy so one caller cannot reorder the shared discovery result for another.
func (d Discovery) NamedApps() []project.App {
	return append([]project.App(nil), d.namedApps...)
}

// ConventionalApps keeps the default App first while making filesystem discovery deterministic.
func (d Discovery) ConventionalApps() []project.App {
	apps := []project.App{project.DefaultApp()}
	return append(apps, d.namedApps...)
}

// RuntimeApps includes configured and pending Apps before their files exist while preserving stable runtime indexes.
func (d Discovery) RuntimeApps(config *project.Config, pending ...project.App) []project.App {
	candidates := d.ConventionalApps()
	if config != nil {
		configuredNames := make([]string, 0, len(config.Apps))
		for name := range config.Apps {
			configuredNames = append(configuredNames, name)
		}
		sort.Strings(configuredNames)
		for _, name := range configuredNames {
			candidates = append(candidates, project.AppForName(name))
		}
	}
	candidates = append(candidates, pending...)
	return orderedRuntimeApps(candidates)
}

// DiscoveredNamedApps preserves best-effort discovery for renderer compatibility; callers that can return errors should use Discover.
func DiscoveredNamedApps(root string) []project.App {
	return bestEffortDiscovery(root).NamedApps()
}

// ConventionalApps preserves best-effort discovery for rendering and legacy dev; callers that can return errors should use Discover.
func ConventionalApps(root string) []project.App {
	return bestEffortDiscovery(root).ConventionalApps()
}

// RuntimeApps preserves best-effort discovery for renderer compatibility while still including configured and pending Apps.
func RuntimeApps(root string, config *project.Config, pending ...project.App) []project.App {
	return bestEffortDiscovery(root).RuntimeApps(config, pending...)
}

// discoverConventionalAppNames recognizes stock launchers and App composition files.
func discoverConventionalAppNames(root string, files discoveryFiles) (map[string]struct{}, error) {
	names := map[string]struct{}{}
	var discoveryErr error
	recordError := func(err error) {
		if discoveryErr == nil {
			discoveryErr = err
		}
	}

	appRoot := rootedPath(root, "app")
	entries, err := readDirectory(appRoot, files)
	if err != nil && !os.IsNotExist(err) {
		recordError(fmt.Errorf("discover Apps in %s: %w", appRoot, err))
	}
	if err == nil {
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			name := entry.Name()
			if name == project.DefaultAppName || !project.IsSafeAppName(name) || project.IsReservedAppName(name) {
				continue
			}
			hasFiles, err := hasConventionalAppFiles(filepath.Join(appRoot, name), files)
			if err != nil {
				recordError(err)
			}
			if hasFiles {
				names[name] = struct{}{}
			}
		}
	}

	commandRoot := rootedPath(root, "cmd")
	entries, err = readDirectory(commandRoot, files)
	if err != nil && !os.IsNotExist(err) {
		recordError(fmt.Errorf("discover Apps in %s: %w", commandRoot, err))
	}
	if err == nil {
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			name := entry.Name()
			if name == project.DefaultAppName || !project.IsSafeAppName(name) || project.IsReservedAppName(name) {
				continue
			}
			if _, known := names[name]; known {
				continue
			}
			app := project.AppForName(name)
			marker := Entrypoint(root, app)
			generated, err := hasGeneratedAppLauncher(marker, app, files)
			if err != nil {
				recordError(fmt.Errorf("inspect App marker %s: %w", marker, err))
			}
			if generated {
				names[name] = struct{}{}
			}
		}
	}

	return names, discoveryErr
}

// hasGeneratedAppLauncher distinguishes App launchers from standalone commands.
func hasGeneratedAppLauncher(path string, app project.App, files discoveryFiles) (bool, error) {
	info, err := files.stat(path)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, nil
	}
	source, err := files.readFile(path)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return GeneratedAppLauncher(source, AppLauncherModule(source, app), app), nil
}

// readDirectory rejects non-directory roots consistently because Windows can report a regular file as an empty directory listing.
func readDirectory(path string, files discoveryFiles) ([]os.DirEntry, error) {
	info, err := files.stat(path)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", path)
	}
	return files.readDir(path)
}

// hasConventionalAppFiles excludes arbitrary app subpackages unless they contain an App-owned composition marker.
func hasConventionalAppFiles(appDir string, files discoveryFiles) (bool, error) {
	var markerErr error
	for _, path := range []string{
		filepath.Join(appDir, "wire"),
		filepath.Join(appDir, "commands.go"),
		filepath.Join(appDir, "root_cmd.go"),
		filepath.Join(appDir, "routes.go"),
		filepath.Join(appDir, "schedules.go"),
		filepath.Join(appDir, "lifecycle.go"),
	} {
		if _, err := files.stat(path); err == nil {
			return true, markerErr
		} else if !os.IsNotExist(err) {
			if markerErr == nil {
				markerErr = fmt.Errorf("inspect App marker %s: %w", path, err)
			}
		}
	}
	return false, markerErr
}

// bestEffortDiscovery keeps renderer-facing compatibility APIs stable until their call chains can return discovery failures.
func bestEffortDiscovery(root string) Discovery {
	discovery, _ := Discover(root)
	return discovery
}

// orderedRuntimeApps keeps the default App at index zero and lets later sources provide more specific paths.
func orderedRuntimeApps(candidates []project.App) []project.App {
	byName := make(map[string]project.App, len(candidates))
	for _, candidate := range candidates {
		candidate = NormalizeApp(candidate)
		if candidate.Name == "" || !project.IsSafeAppName(candidate.Name) || project.IsReservedAppName(candidate.Name) {
			continue
		}
		byName[candidate.Name] = candidate
	}

	names := make([]string, 0, len(byName))
	for name := range byName {
		if name != project.DefaultAppName {
			names = append(names, name)
		}
	}
	sort.Strings(names)

	apps := make([]project.App, 0, len(byName))
	if defaultApp, exists := byName[project.DefaultAppName]; exists {
		apps = append(apps, defaultApp)
	}
	for _, name := range names {
		apps = append(apps, byName[name])
	}
	return apps
}

// rootedPath resolves project-relative conventions without rewriting an explicitly absolute App path.
func rootedPath(root string, path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	if root == "" || root == "." {
		return path
	}
	return filepath.Join(root, path)
}

// explicitRuntimePath preserves the executable-friendly ./ prefix used by existing generated commands.
func explicitRuntimePath(root string, name string) string {
	if root == "" || root == "." {
		return "./" + filepath.ToSlash(filepath.Join("bin", name))
	}
	return filepath.ToSlash(filepath.Join(root, "bin", name))
}

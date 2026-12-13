package makecmd

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"text/template"

	"goforj.dev/console"
	"goforj.dev/str/v3"

	"goforj.dev/makecmd/internal/maker"
)

// ControllerCmd creates app-owned HTTP controllers and registers them with generated routing.
type ControllerCmd struct {
	Name          string `arg:"" help:"Name of the controller (e.g. Hello)"`
	OutputDir     string `short:"d" help:"Directory to write the controller file to. Grouped names default to their owning package path." default:"./internal"`
	Remove        bool   `help:"Remove the generated controller file and wiring instead of creating it."`
	DryRun        bool   `name:"dry-run" help:"Preview remove changes without writing files."`
	Open          bool   `short:"o" help:"Open the generated controller in your editor."`
	NoOpen        bool   `name:"no-open" help:"Do not open the generated controller, even when FORJ_MAKE_OPEN would."`
	MakeOpen      string `name:"make-open" env:"FORJ_MAKE_OPEN" default:"never" hidden:""`
	EditorCommand string `name:"editor" env:"FORJ_EDITOR" hidden:""`
}

// defaultControllerOutputDir is the fallback root for grouped controllers.
const defaultControllerOutputDir = "./internal"

// Signature exposes make:controller as preboot metadata because route generation should not require app startup.
func (*ControllerCmd) Signature() string {
	return `name:"make:controller" help:"Create a new controller" goforj:"preboot"`
}

// NewControllerCmd creates the generator without runtime dependencies so it can run before Wire bootstrap.
func NewControllerCmd() *ControllerCmd {
	return &ControllerCmd{}
}

// Help shows domain-oriented controller examples because one package normally owns one HTTP area.
func (*ControllerCmd) Help() string {
	return maker.CommandExamples(
		maker.CommandExample("make:controller", "users"),
		maker.CommandExample("make:controller", "reports"),
	)
}

// Run writes both controller code and route wiring so the next generate/build sees a routable package.
func (c *ControllerCmd) Run() error {
	if c.DryRun && !c.Remove {
		return errCreateDryRun
	}
	target := c.target()
	if c.Remove {
		return c.remove(target)
	}
	if err := maker.ValidateGeneratedFileOpenFlags(c.Open, c.NoOpen); err != nil {
		return err
	}

	routePath, routeLines, err := c.planAppRoutes(target.packageDir)
	if err != nil {
		return err
	}
	created, err := writeControllerFile(target.rawName, target.outputPath, target.routePath)
	if err != nil {
		return err
	}

	if err := writeGeneratorGoLines(routePath, routeLines); err != nil {
		return err
	}

	// Writing the provider set runs Wire, which needs the final route signature.
	providerPath, err := c.injectIntoInjectHttp(target.packageDir)
	if err != nil {
		return err
	}

	action := "Registered"
	if created {
		action = "Created"
	}
	printMakerResult(action, "Controller",
		makerDetail("File", target.outputPath),
		makerDetail("Provider", providerPath),
		makerDetail("Routes", routePath),
		makerDetail("Handler", "GET "+target.routePath+" (relative to group)"),
		makerDetail("Inspect", console.Colorize(console.ColorCyan, maker.CommandExample("route:list"))),
	)

	return maker.MaybeOpenGeneratedFile(maker.GeneratedFileOpenOptions{
		Path:          target.outputPath,
		Line:          1,
		Open:          c.Open,
		NoOpen:        c.NoOpen,
		Mode:          c.MakeOpen,
		EditorCommand: c.EditorCommand,
	})
}

type controllerTarget struct {
	rawName    string
	nameParts  []string
	packageDir string
	outputPath string
	routePath  string
}

// target derives the source location used by creation and removal.
func (c *ControllerCmd) target() controllerTarget {
	rawName := str.Of(c.Name).TrimSpace().TrimSuffix("Controller").String()
	nameParts := maker.GeneratedPackagePathParts(str.Of(rawName).Split(":"))
	if len(nameParts) == 0 {
		nameParts = []string{"controller"}
	}

	packageDir := c.OutputDir
	if isDefaultControllerOutputDir(c.OutputDir) {
		packageDir = filepath.Join(append([]string{"internal"}, nameParts...)...)
	}
	outputPath := filepath.Join(packageDir, "controller.go")
	routePath := "/" + strings.Join(nameParts, "/")

	return controllerTarget{
		rawName:    rawName,
		nameParts:  nameParts,
		packageDir: packageDir,
		outputPath: outputPath,
		routePath:  routePath,
	}
}

// remove deletes the generated artifact and its conventional registration when requested.
func (c *ControllerCmd) remove(target controllerTarget) error {
	if err := maker.ValidateBehaviorDestination(target.outputPath); err != nil {
		return err
	}
	if err := c.removeFromAppRoutes(target); err != nil {
		return err
	}
	if err := maker.RemoveGeneratedFile(target.outputPath, c.DryRun); err != nil {
		return err
	}
	return c.removeFromInjectHttp(target)
}

// writeControllerFile renders the controller implementation into its package.
func writeControllerFile(name, path, routePath string) (bool, error) {
	if err := maker.ValidateBehaviorDestination(filepath.Dir(path)); err != nil {
		return false, err
	}
	if err := os.MkdirAll(filepath.Dir(path), os.ModePerm); err != nil {
		return false, err
	}

	var f bytes.Buffer
	mod, err := getGoModuleName()
	if err != nil {
		return false, err
	}

	tmpl := template.Must(template.New("controller").Parse(controllerTemplate))
	data := map[string]string{
		"Package":    generatedPackageName(filepath.Dir(path), "cmd"),
		"ModulePath": mod,
		"StructName": "Controller",
		"RoutePath":  routePath,
		"LogText":    fmt.Sprintf("Hello from %s controller", str.Of(name).Snake().ReplaceAll("_", " ").String()),
	}
	if err := tmpl.Execute(&f, data); err != nil {
		return false, err
	}

	return createMakerSource("Controller", path, f.Bytes())
}

const controllerTemplate = `package {{ .Package }}

import (
	"goforj.dev/web"
	"{{ .ModulePath }}/internal/logger"
	"net/http"
)

// Controller handles HTTP requests.
type Controller struct {
	logger *logger.AppLogger
}

// NewController creates a Controller.
func NewController(logger *logger.AppLogger) *Controller {
	return &Controller{logger: logger}
}

// Routes returns the HTTP routes handled by Controller.
func (c *Controller) Routes() []web.Route {
	return []web.Route{
		web.NewRoute(http.MethodGet, "{{ .RoutePath }}", c.Get),
	}
}

// Get handles the controller's GET route.
func (c *Controller) Get(r web.Context) error {
	c.logger.Info().Msg("{{ .LogText }}")
	return r.Text(http.StatusOK, "{{ .LogText }}")
}`

// injectIntoInjectHttp registers the controller provider with the HTTP controller wire set.
func (c *ControllerCmd) injectIntoInjectHttp(outputDir string) (string, error) {
	mod, err := getGoModuleName()
	if err != nil {
		return "", err
	}

	packageName := generatedPackageName(outputDir, "cmd")
	packageRef := generatedPackageRef(outputDir, "cmd")
	importPath := fmt.Sprintf("%s/%s", mod, filepath.ToSlash(outputDir))
	injectPath := maker.ActiveAppWireFile("inject_http_controllers_app.go", "./app/wire/inject_controllers_app.go", "./app/wire/inject_http_controllers.go", "./wire/inject_http_controllers_app.go", "./wire/inject_controllers_app.go", "./wire/inject_http_controllers.go")

	lines, _, err := readGeneratorGoFile(injectPath)
	if err != nil {
		return "", fmt.Errorf("reading %s.go: %w", injectPath, err)
	}

	constructor := fmt.Sprintf("%s.NewController", packageRef)
	constructorLine := fmt.Sprintf("\t%s,", constructor)

	lines = insertImportIfMissing(lines, importPath, importAliasForPackageRef(packageName, packageRef))
	lines = insertIntoCallBlock(lines, "var appHttpControllerSet = wire.NewSet(", constructorLine)

	if err := writeGeneratorGoLines(injectPath, lines); err != nil {
		return "", err
	}
	return injectPath, nil
}

// removeFromInjectHttp removes the controller constructor from its HTTP provider set.
func (c *ControllerCmd) removeFromInjectHttp(target controllerTarget) error {
	mod, err := getGoModuleName()
	if err != nil {
		return err
	}

	packageRef := generatedPackageRef(target.packageDir, "cmd")
	importPath := fmt.Sprintf("%s/%s", mod, filepath.ToSlash(target.packageDir))
	injectPath := maker.ActiveAppWireFile("inject_http_controllers_app.go", "./app/wire/inject_controllers_app.go", "./app/wire/inject_http_controllers.go", "./wire/inject_http_controllers_app.go", "./wire/inject_controllers_app.go", "./wire/inject_http_controllers.go")

	lines, _, err := readGeneratorGoFile(injectPath)
	if err != nil {
		return fmt.Errorf("reading %s.go: %w", injectPath, err)
	}
	original := append([]string{}, lines...)
	constructorLine := fmt.Sprintf("\t%s.NewController,", packageRef)
	lines, removed := removeExactLine(lines, constructorLine)
	lines = removeGoImportIfUnused(lines, importPath, packageRef+".")

	changed, err := writeGeneratorGoLinesIfChanged(injectPath, original, lines, c.DryRun)
	if err != nil {
		return err
	}
	if removed {
		if c.DryRun {
			console.Infof("Would remove %s from %s", strings.TrimSuffix(strings.TrimSpace(constructorLine), ","), injectPath)
		} else {
			console.Successf("Removed %s from %s", strings.TrimSuffix(strings.TrimSpace(constructorLine), ","), injectPath)
		}
	} else if !changed {
		console.Infof("No matching controller provider found in %s", injectPath)
	}
	return nil
}

// planAppRoutes resolves the mount before any controller or Wire files are written.
func (c *ControllerCmd) planAppRoutes(outputDir string) (string, []string, error) {
	mod, err := getGoModuleName()
	if err != nil {
		return "", nil, err
	}

	packageName := generatedPackageName(outputDir, "cmd")
	packageRef := generatedPackageRef(outputDir, "cmd")
	importPath := fmt.Sprintf("%s/%s", mod, filepath.ToSlash(outputDir))
	injectPath := maker.ActiveAppFile("routes.go", "./internal/router/routes_registry.go")

	lines, source, err := readGeneratorGoFile(injectPath)
	if err != nil {
		return "", nil, fmt.Errorf("reading %s.go: %w", injectPath, err)
	}

	paramName := str.Of(packageRef).Camel().String() + "Controller"
	paramDecl := fmt.Sprintf("\t%s *%s.Controller,", paramName, packageRef)

	if updated, mounted, editErr := editControllerMount(source, paramName, packageRef, false); mounted || editErr != nil {
		if editErr != nil {
			return "", nil, fmt.Errorf("edit %s: %w", injectPath, editErr)
		}
		return injectPath, insertImportIfMissing(updated, importPath, importAliasForPackageRef(packageName, packageRef)), nil
	}
	lines = insertImportIfMissing(lines, importPath, importAliasForPackageRef(packageName, packageRef))

	if strings.Contains(strings.Join(lines, "\n"), "func ProvideAppRoutes(") {
		appendLine := fmt.Sprintf("\tpublicRoutes = append(publicRoutes, %s.Routes()...)", paramName)
		if !containsLine(lines, paramDecl) {
			lines = insertIntoFuncParams(lines, "ProvideAppRoutes", paramDecl)
		}
		lines = insertAfterMarkerIfMissing(lines, "var publicRoutes []web.Route", appendLine)
	} else {
		routeLine := fmt.Sprintf("\t\t%s.Routes(),", paramName)
		if !containsLine(lines, paramDecl) {
			lines = insertIntoFuncParams(lines, "ProvideRoutes", paramDecl)
		}
		lines = insertAfterMarkerIfMissing(lines, "publicRoutes := slices.Concat(", routeLine)
	}

	if !containsLine(lines, paramDecl) || (!containsLine(lines, fmt.Sprintf("%s.Routes(),", paramName)) && !containsLine(lines, fmt.Sprintf("publicRoutes = append(publicRoutes, %s.Routes()...)", paramName))) {
		return "", nil, fmt.Errorf("cannot identify controller registration in %s", injectPath)
	}
	return injectPath, lines, nil
}

// removeFromAppRoutes unregisters the selected controller from the owning App.
func (c *ControllerCmd) removeFromAppRoutes(target controllerTarget) error {
	mod, err := getGoModuleName()
	if err != nil {
		return err
	}

	packageRef := generatedPackageRef(target.packageDir, "cmd")
	importPath := fmt.Sprintf("%s/%s", mod, filepath.ToSlash(target.packageDir))
	injectPath := maker.ActiveAppFile("routes.go", "./internal/router/routes_registry.go")

	lines, source, err := readGeneratorGoFile(injectPath)
	if err != nil {
		return fmt.Errorf("reading %s.go: %w", injectPath, err)
	}
	original := append([]string{}, lines...)
	paramName := str.Of(packageRef).Camel().String() + "Controller"
	paramDecl := fmt.Sprintf("\t%s *%s.Controller,", paramName, packageRef)
	legacyAppendLine := fmt.Sprintf("\tpublicRoutes = append(publicRoutes, %s.Routes()...)", paramName)
	routeLine := fmt.Sprintf("\t\t%s.Routes(),", paramName)

	if updated, mounted, editErr := editControllerMount(source, paramName, packageRef, true); mounted || editErr != nil {
		if editErr != nil {
			return fmt.Errorf("edit %s: %w", injectPath, editErr)
		}
		updated = removeGoImportIfUnused(updated, importPath, packageRef+".")
		changed, err := writeGeneratorGoLinesIfChanged(injectPath, original, updated, c.DryRun)
		if err == nil && changed && c.DryRun {
			console.Infof("Would remove %s route wiring from %s", paramName, injectPath)
		}
		return err
	}
	var removed bool
	lines, removedParam := removeExactLine(lines, paramDecl)
	lines, removedLegacyAppend := removeExactLine(lines, legacyAppendLine)
	lines, removedRoute := removeExactLine(lines, routeLine)
	removed = removedParam || removedLegacyAppend || removedRoute
	lines = removeGoImportIfUnused(lines, importPath, packageRef+".")

	changed, err := writeGeneratorGoLinesIfChanged(injectPath, original, lines, c.DryRun)
	if err != nil {
		return err
	}
	if removed {
		if c.DryRun {
			console.Infof("Would remove %s route wiring from %s", paramName, injectPath)
		} else {
			console.Successf("Removed %s route wiring from %s", paramName, injectPath)
		}
	} else if !changed {
		console.Infof("No matching controller route wiring found in %s", injectPath)
	}
	return nil
}

// isDefaultControllerOutputDir reports whether the user left the controller output at its default.
func isDefaultControllerOutputDir(outputDir string) bool {
	return filepath.Clean(outputDir) == filepath.Clean(defaultControllerOutputDir)
}

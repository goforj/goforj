package makecmd

import (
	"bytes"
	"fmt"
	"path/filepath"
	"strings"
	"text/template"

	"goforj.dev/command"
	"goforj.dev/console"
	"goforj.dev/makecmd/internal/maker"
	"goforj.dev/str/v3"
)

// ControllerCmd creates app-owned HTTP controllers and registers them with generated routing.
type ControllerCmd struct {
	Name          string
	OutputDir     string
	Remove        bool
	DryRun        bool
	Diff          bool
	Open          bool
	NoOpen        bool
	MakeOpen      string
	EditorCommand string
}

// defaultControllerOutputDir is the fallback root for grouped controllers.
const defaultControllerOutputDir = "./internal"

// Define exposes make:controller as preboot metadata because route generation should not require app startup.
func (c *ControllerCmd) Define(cmd *command.Command) {
	cmd.Name("make:controller").Summary("Create a new controller")
	cmd.Description(c.Help())
	cmd.Arg(&c.Name).Help("Name of the controller (e.g. Hello)")
	cmd.Flag(&c.OutputDir).Short('d').Help("Directory to write the controller file to. Grouped names default to their owning package path.").Default("./internal")
	cmd.Flag(&c.Remove).Help("Remove the generated controller file and wiring instead of creating it.")
	cmd.Flag(&c.DryRun).Help("Preview creation or removal without writing files.")
	cmd.Flag(&c.Diff).Help("Preview creation with source changes without writing files.")
	cmd.Flag(&c.Open).Short('o').Help("Open the generated controller in your editor.")
	cmd.Flag(&c.NoOpen).Help("Do not open the generated controller, even when FORJ_MAKE_OPEN would.")
	cmd.Flag(&c.MakeOpen).Env("FORJ_MAKE_OPEN").Default("never").Hidden()
	cmd.Flag(&c.EditorCommand).Name("editor").Env("FORJ_EDITOR").Hidden()
}

// Preboot marks a command that can run before services are wired.
func (*ControllerCmd) Preboot() {}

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
	var plan makerPlan
	if c.Diff && c.Remove {
		return fmt.Errorf("--diff is only supported for creation")
	}
	target := c.target()
	if c.Remove {
		return c.remove(target)
	}
	if err := maker.ValidateGeneratedFileOpenFlags(c.Open, c.NoOpen); err != nil {
		return err
	}

	routePath, routeLines, err := c.planAppRoutes(&plan, target.packageDir)
	if err != nil {
		return err
	}
	created, err := writeControllerFile(&plan, target.rawName, target.outputPath, target.routePath)
	if err != nil {
		return err
	}

	if err := plan.goLines(routePath, routeLines); err != nil {
		return err
	}

	providerPath, err := c.injectIntoInjectHttp(&plan, target.packageDir)
	if err != nil {
		return err
	}

	if c.DryRun || c.Diff {
		return plan.preview("Controller · "+c.Name, c.Diff)
	}
	if err := plan.apply(); err != nil {
		return err
	}
	action := "Registered"
	if created {
		action = "Created"
	}
	details := []console.KeyValue{
		makerDetail("File", target.outputPath),
		makerDetail("Provider", providerPath),
		makerDetail("Routes", routePath),
		makerDetail("Handler", "GET "+target.routePath+" (relative to group)"),
	}
	if created && strings.Contains(strings.Join(routeLines, "\n"), "RequireDeclaration") {
		policyPath := filepath.Join(filepath.Dir(routePath), "authorization_http.go")
		details = append(details, makerDetail("Access", "New mounts skip RequireDeclaration. To protect this controller, move its mount to the marked group and add a rule in "+policyPath+"."))
	}
	details = append(details, makerDetail("Inspect", console.Colorize(console.ColorCyan, maker.CommandExample("route:list"))))
	printMakerResult(action, "Controller", details...)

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
	var plan makerPlan
	if err := c.removeFromAppRoutes(&plan, target); err != nil {
		return err
	}
	if err := c.removeFromInjectHttp(&plan, target); err != nil {
		return err
	}
	return plan.finishRemoval(target.outputPath, c.DryRun)
}

// writeControllerFile renders the controller implementation into its package.
func writeControllerFile(plan *makerPlan, name, path, routePath string) (bool, error) {
	if err := maker.ValidateBehaviorDestination(filepath.Dir(path)); err != nil {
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

	return plan.createSource("Controller", path, f.Bytes())
}

const controllerTemplate = `package {{ .Package }}

import (
	"goforj.dev/web"
	"{{ .ModulePath }}/internal/logger"
	"net/http"
)

// Controller owns the {{ .RoutePath }} endpoint.
type Controller struct {
	logger *logger.AppLogger
}

// NewController uses the App logger so requests appear in the configured log output.
func NewController(logger *logger.AppLogger) *Controller {
	return &Controller{logger: logger}
}

// Routes declares paths relative to the App's route group.
func (c *Controller) Routes() []web.Route {
	return []web.Route{
		web.NewRoute(http.MethodGet, "{{ .RoutePath }}", c.Get),
	}
}

// Get returns a greeting so the route can be verified before the service is connected.
func (c *Controller) Get(r web.Context) error {
	c.logger.Info().Msg("{{ .LogText }}")
	return r.Text(http.StatusOK, "{{ .LogText }}")
}`

// injectIntoInjectHttp registers the controller provider with the HTTP controller wire set.
func (c *ControllerCmd) injectIntoInjectHttp(plan *makerPlan, outputDir string) (string, error) {
	mod, err := getGoModuleName()
	if err != nil {
		return "", err
	}

	packageName := generatedPackageName(outputDir, "cmd")
	packageRef := generatedPackageRef(outputDir, "cmd")
	importPath := fmt.Sprintf("%s/%s", mod, filepath.ToSlash(outputDir))
	injectPath := maker.ActiveAppWireFile("inject_http_controllers_app.go", "./app/wire/inject_controllers_app.go", "./app/wire/inject_http_controllers.go", "./wire/inject_http_controllers_app.go", "./wire/inject_controllers_app.go", "./wire/inject_http_controllers.go")

	lines, _, err := plan.readLines(injectPath)
	if err != nil {
		return "", fmt.Errorf("reading %s: %w", injectPath, err)
	}

	constructor := fmt.Sprintf("%s.NewController", packageRef)
	constructorLine := fmt.Sprintf("\t%s,", constructor)

	lines = insertImportIfMissing(lines, importPath, importAliasForPackageRef(packageName, packageRef))
	lines, err = insertIntoCallBlock(injectPath, lines, "var appHttpControllerSet = wire.NewSet(", constructorLine)
	if err != nil {
		return "", err
	}

	if err := plan.goLines(injectPath, lines); err != nil {
		return "", err
	}
	return injectPath, nil
}

// removeFromInjectHttp removes the controller constructor from its HTTP provider set.
func (c *ControllerCmd) removeFromInjectHttp(plan *makerPlan, target controllerTarget) error {
	mod, err := getGoModuleName()
	if err != nil {
		return err
	}

	packageRef := generatedPackageRef(target.packageDir, "cmd")
	importPath := fmt.Sprintf("%s/%s", mod, filepath.ToSlash(target.packageDir))
	injectPath := maker.ActiveAppWireFile("inject_http_controllers_app.go", "./app/wire/inject_controllers_app.go", "./app/wire/inject_http_controllers.go", "./wire/inject_http_controllers_app.go", "./wire/inject_controllers_app.go", "./wire/inject_http_controllers.go")

	lines, _, err := plan.readLines(injectPath)
	if err != nil {
		return fmt.Errorf("reading %s: %w", injectPath, err)
	}

	constructorLine := fmt.Sprintf("\t%s.NewController,", packageRef)
	lines, _ = removeExactLine(lines, constructorLine)
	lines = removeGoImportIfUnused(lines, importPath)

	return plan.goLines(injectPath, lines)
}

// planAppRoutes resolves the mount before any controller or Wire files are written.
func (c *ControllerCmd) planAppRoutes(plan *makerPlan, outputDir string) (string, []string, error) {
	mod, err := getGoModuleName()
	if err != nil {
		return "", nil, err
	}

	packageName := generatedPackageName(outputDir, "cmd")
	packageRef := generatedPackageRef(outputDir, "cmd")
	importPath := fmt.Sprintf("%s/%s", mod, filepath.ToSlash(outputDir))
	injectPath := maker.ActiveAppFile("routes.go", "./internal/router/routes_registry.go")

	lines, source, err := plan.readLines(injectPath)
	if err != nil {
		return "", nil, fmt.Errorf("reading %s: %w", injectPath, err)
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
func (c *ControllerCmd) removeFromAppRoutes(plan *makerPlan, target controllerTarget) error {
	mod, err := getGoModuleName()
	if err != nil {
		return err
	}

	packageRef := generatedPackageRef(target.packageDir, "cmd")
	importPath := fmt.Sprintf("%s/%s", mod, filepath.ToSlash(target.packageDir))
	injectPath := maker.ActiveAppFile("routes.go", "./internal/router/routes_registry.go")

	lines, source, err := plan.readLines(injectPath)
	if err != nil {
		return fmt.Errorf("reading %s: %w", injectPath, err)
	}

	paramName := str.Of(packageRef).Camel().String() + "Controller"
	paramDecl := fmt.Sprintf("\t%s *%s.Controller,", paramName, packageRef)
	legacyAppendLine := fmt.Sprintf("\tpublicRoutes = append(publicRoutes, %s.Routes()...)", paramName)
	routeLine := fmt.Sprintf("\t\t%s.Routes(),", paramName)

	if updated, mounted, editErr := editControllerMount(source, paramName, packageRef, true); mounted || editErr != nil {
		if editErr != nil {
			return fmt.Errorf("edit %s: %w", injectPath, editErr)
		}
		updated = removeGoImportIfUnused(updated, importPath)
		return plan.goLines(injectPath, updated)
	}

	lines, _ = removeExactLine(lines, paramDecl)
	lines, _ = removeExactLine(lines, legacyAppendLine)
	lines, _ = removeExactLine(lines, routeLine)

	lines = removeGoImportIfUnused(lines, importPath)

	return plan.goLines(injectPath, lines)
}

// isDefaultControllerOutputDir reports whether the user left the controller output at its default.
func isDefaultControllerOutputDir(outputDir string) bool {
	return filepath.Clean(outputDir) == filepath.Clean(defaultControllerOutputDir)
}

package makecmd

import (
	"bytes"
	_ "embed"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"text/template"

	"goforj.dev/command"
	"goforj.dev/makecmd/internal/maker"
	"goforj.dev/str/v3"
)

// CommandCmd creates app-owned CLI commands so generated apps keep command wiring close to their source.
type CommandCmd struct {
	Name                 string
	OutputDir            string
	CmdName              string
	Remove               bool
	DryRun               bool
	Diff                 bool
	Open                 bool
	NoOpen               bool
	MakeOpen             string
	EditorCommand        string
	ReservedCommandNames CommandNameOwners
}

type commandTarget struct {
	rawName     string
	structName  string
	outputDir   string
	outputPath  string
	commandName string
	helpText    string
}

// defaultCommandOutputDir is the fallback package for ungrouped commands.
const defaultCommandOutputDir = "./internal/cmd"

// Signature exposes make:command as preboot metadata so generation can run before full app startup.
func (c *CommandCmd) Signature(spec *command.Command) {
	spec.Define("make:command", "Create a new CLI command")
	spec.Description(c.Help())
	spec.Arg(&c.Name).Help("Name of the command (e.g. HelloWorld)")
	spec.Flag(&c.OutputDir).Short('d').Help("Directory to write the command file to. Grouped names default to their owning package path.").Default("./internal/cmd")
	spec.Flag(&c.CmdName).Name("name").Short('n').Alias("signature").Help("Override the command signature name (e.g. hello:world)")
	spec.Flag(&c.Remove).Help("Remove the generated command file and wiring instead of creating it.")
	spec.Flag(&c.DryRun).Help("Preview creation or removal without writing files.")
	spec.Flag(&c.Diff).Help("Preview creation with source changes without writing files.")
	spec.Flag(&c.Open).Short('o').Help("Open the generated command in your editor.")
	spec.Flag(&c.NoOpen).Help("Do not open the generated command, even when FORJ_MAKE_OPEN would.")
	spec.Flag(&c.MakeOpen).Env("FORJ_MAKE_OPEN").Default("never").Hidden()
	spec.Flag(&c.EditorCommand).Name("editor").Env("FORJ_EDITOR").Hidden()
}

// Preboot marks a command that can run before services are wired.
func (*CommandCmd) Preboot() {}

// NewCommandCmd includes delegated native command names so generated commands cannot shadow forj commands.
func NewCommandCmd() *CommandCmd {
	return &CommandCmd{ReservedCommandNames: delegatedNativeCommandNames}
}

// Help shows examples for colocated commands because this generator is commonly reached through delegated forj.
func (*CommandCmd) Help() string {
	return maker.CommandExamples(
		maker.CommandExample("make:command", "reports:sync"),
		maker.CommandExample("make:command", "Sync", "-d", "./internal/billing/reports", "--name", "reports:sync"),
	)
}

// Run writes the command and app wiring in one pass so the next generate/build sees a complete command graph.
func (c *CommandCmd) Run() error {
	var plan makerPlan
	if c.Diff && c.Remove {
		return fmt.Errorf("--diff is only supported for creation")
	}
	target := c.resolveCommandTarget()
	if c.Remove {
		return c.remove(target)
	}
	if err := maker.ValidateGeneratedFileOpenFlags(c.Open, c.NoOpen); err != nil {
		return err
	}

	if err := c.validateCommandNameAvailable(target); err != nil {
		return err
	}

	if err := c.writeCommandFile(&plan, target); err != nil {
		return err
	}

	if err := c.injectIntoWireFile(&plan, target); err != nil {
		return err
	}

	if err := c.injectIntoRootCmd(&plan, target); err != nil {
		return err
	}

	if c.DryRun || c.Diff {
		return plan.preview("Command · "+c.Name, c.Diff)
	}
	if err := plan.apply(); err != nil {
		return err
	}
	printMakerResult("Registered", "Command "+c.Name, makerDetail("File", target.outputPath))
	return maker.MaybeOpenGeneratedFile(maker.GeneratedFileOpenOptions{
		Path:          target.outputPath,
		Line:          1,
		Open:          c.Open,
		NoOpen:        c.NoOpen,
		Mode:          c.MakeOpen,
		EditorCommand: c.EditorCommand,
	})
}

// remove deletes the generated artifact and its conventional registration when requested.
func (c *CommandCmd) remove(target commandTarget) error {
	var plan makerPlan
	if err := c.removeFromWireFile(&plan, target); err != nil {
		return err
	}
	if err := c.removeFromRootCmd(&plan, target); err != nil {
		return err
	}
	return plan.finishRemoval(target.outputPath, c.DryRun)
}

// resolveCommandTarget resolves the current CLI inputs into a generation target.
func (c *CommandCmd) resolveCommandTarget() commandTarget {
	return c.resolveCommandTargetFromName(c.Name)
}

// resolveCommandTargetFromName keeps preview, creation and removal on the same target.
func (c *CommandCmd) resolveCommandTargetFromName(name string) commandTarget {
	rawName := str.Of(name).TrimSpace().String()
	structBase, outputDir := c.resolveCommandLocation(rawName)
	structName := ensureCmdSuffix(str.Of(structBase).Pascal().String())
	commandName := c.resolveCommandName(rawName, structName)
	fileName := str.Of(structName).Snake().String() + ".go"

	return commandTarget{
		rawName:     rawName,
		structName:  structName,
		outputDir:   outputDir,
		outputPath:  filepath.Join(outputDir, fileName),
		commandName: commandName,
		helpText:    str.Of(structName).TrimSuffix("Cmd").String() + " command",
	}
}

// resolveCommandLocation maps a grouped command name to its owning package and file.
func (c *CommandCmd) resolveCommandLocation(rawName string) (string, string) {
	structBase := rawName
	outputDir := c.OutputDir
	parts := str.Of(rawName).Split(":")
	if len(parts) <= 1 {
		return structBase, outputDir
	}

	action := str.Of(parts[len(parts)-1]).TrimSpace().String()
	if action == "" {
		return structBase, outputDir
	}

	// Grouped commands colocate with their owning package by default.
	// Example: billing:reports:sync -> internal/billing/reports/SyncCmd.
	if isDefaultCommandOutputDir(outputDir) {
		if packageParts := maker.GeneratedPackagePathParts(parts[:len(parts)-1]); len(packageParts) > 0 {
			outputDir = filepath.Join(append([]string{".", "internal"}, packageParts...)...)
		}
	}
	return action, outputDir
}

// resolveCommandName selects the CLI name independently of the Go type name.
func (c *CommandCmd) resolveCommandName(rawName string, structName string) string {
	commandName := str.Of(c.CmdName).TrimSpace().String()
	if commandName != "" {
		return generatedCommandSignatureName(commandName)
	}
	if rawName != "" {
		return generatedCommandSignatureName(rawName)
	}
	base := str.Of(structName).TrimSuffix("Cmd").String()
	return generatedCommandSignatureName(base + ":cmd")
}

// writeCommandFile renders the command implementation into its owning package.
func (c *CommandCmd) writeCommandFile(plan *makerPlan, target commandTarget) error {
	if err := maker.ValidateBehaviorDestination(filepath.Dir(target.outputPath)); err != nil {
		return err
	}

	moduleName, err := getGoModuleName()
	if err != nil {
		return err
	}

	var buf bytes.Buffer
	tmpl := template.Must(template.New("cmd").Parse(commandTemplate))
	err = tmpl.Execute(&buf, map[string]string{
		"StructName":  target.structName,
		"ModulePath":  moduleName,
		"PackageName": generatedPackageName(target.outputDir, "cmd"),
		"CommandName": target.commandName,
		"HelpText":    target.helpText,
		"AliasClause": "",
		"GroupClause": "",
	})
	if err != nil {
		return err
	}

	_, err = plan.createSource("Command", target.outputPath, buf.Bytes())
	return err
}

// injectIntoWireFile registers the command constructor with the app command wire set.
func (c *CommandCmd) injectIntoWireFile(plan *makerPlan, target commandTarget) error {
	injectPath := maker.ActiveAppWireFile("inject_cmd_app.go", "./app/wire/inject_cmd.go", "./app/providers.go", "./internal/cmd/wire.go")

	moduleName, err := getGoModuleName()
	if err != nil {
		return err
	}

	packageName := generatedPackageName(target.outputDir, "cmd")
	packageRef := generatedPackageRef(target.outputDir, "cmd")
	relPath := strings.TrimPrefix(filepath.ToSlash(target.outputDir), "./")
	importPath := fmt.Sprintf("%s/%s", moduleName, relPath)
	constructor := fmt.Sprintf("New%s", target.structName)
	if !isRootCommandOutputDir(target.outputDir) {
		constructor = fmt.Sprintf("%s.New%s", packageRef, target.structName)
	} else if usesAppCommandWirePath(injectPath) {
		constructor = fmt.Sprintf("cmd.New%s", target.structName)
	}

	lines, _, err := plan.readLines(injectPath)
	if err != nil {
		return err
	}
	if !isRootCommandOutputDir(target.outputDir) {
		lines = insertImportIfMissing(lines, importPath, importAliasForPackageRef(packageName, packageRef))
	}
	lines, err = insertIntoCallBlock(injectPath, lines, commandWireSetDeclaration(injectPath), "\t"+constructor+",")
	if err != nil {
		return err
	}
	return plan.goLines(injectPath, lines)
}

// removeFromWireFile unregisters the constructor from the owning App's provider set.
func (c *CommandCmd) removeFromWireFile(plan *makerPlan, target commandTarget) error {
	injectPath := maker.ActiveAppWireFile("inject_cmd_app.go", "./app/wire/inject_cmd.go", "./app/providers.go", "./internal/cmd/wire.go")

	moduleName, err := getGoModuleName()
	if err != nil {
		return err
	}

	packageRef := generatedPackageRef(target.outputDir, "cmd")
	relPath := strings.TrimPrefix(filepath.ToSlash(target.outputDir), "./")
	importPath := fmt.Sprintf("%s/%s", moduleName, relPath)
	constructor := fmt.Sprintf("New%s", target.structName)
	if !isRootCommandOutputDir(target.outputDir) {
		constructor = fmt.Sprintf("%s.New%s", packageRef, target.structName)
	} else if usesAppCommandWirePath(injectPath) {
		constructor = fmt.Sprintf("cmd.New%s", target.structName)
	}

	lines, _, err := plan.readLines(injectPath)
	if err != nil {
		return fmt.Errorf("reading %s: %w", injectPath, err)
	}

	constructorLine := fmt.Sprintf("\t%s,", constructor)
	lines, _ = removeExactLine(lines, constructorLine)
	if !isRootCommandOutputDir(target.outputDir) {
		lines = removeGoImportIfUnused(lines, importPath)
	}
	return plan.goLines(injectPath, lines)
}

// usesAppCommandWirePath detects app-owned command wiring across current and transitional app layouts.
func usesAppCommandWirePath(path string) bool {
	normalized := filepath.ToSlash(path)
	return strings.HasPrefix(normalized, "app/") && (strings.HasSuffix(normalized, "/wire/inject_cmd_app.go") || strings.HasSuffix(normalized, "/wire/inject_cmd.go") || strings.HasSuffix(normalized, "/providers.go"))
}

// commandWireSetDeclaration returns the provider set anchor expected by the selected command injector.
func commandWireSetDeclaration(path string) string {
	normalized := filepath.ToSlash(path)
	if strings.HasPrefix(normalized, "app/") && strings.HasSuffix(normalized, "/wire/inject_cmd_app.go") {
		return "var appCommandSet = wire.NewSet("
	}
	if strings.HasPrefix(normalized, "app/") && strings.HasSuffix(normalized, "/wire/inject_cmd.go") {
		return "var cmdSet = wire.NewSet("
	}
	return "var AppCommandSet = wire.NewSet("
}

// isAppCommandsPath detects command registration files for the default app and additional apps.
func isAppCommandsPath(path string) bool {
	normalized := filepath.ToSlash(path)
	return strings.HasPrefix(normalized, "app/") && strings.HasSuffix(normalized, "/commands.go")
}

// injectIntoRootCmd registers the command on Commands so the App can expose it.
func (c *CommandCmd) injectIntoRootCmd(plan *makerPlan, target commandTarget) error {
	rootPath := maker.ActiveAppFile("commands.go", "./internal/cmd/app_commands.go")
	moduleName, err := getGoModuleName()
	if err != nil {
		return fmt.Errorf("getGoModuleName: %w", err)
	}

	lines, _, err := plan.readLines(rootPath)
	if err != nil {
		return fmt.Errorf("reading root_cmd.go: %w", err)
	}

	commandsType := appCommandsTypeName(lines)
	commandsConstructor := "New" + commandsType
	commandsLiteral := fmt.Sprintf("return &%s{", commandsType)

	outputPkg := generatedPackageName(target.outputDir, "cmd")
	packageRef := generatedPackageRef(target.outputDir, "cmd")
	usePrefix := !isRootCommandOutputDir(target.outputDir)
	useCmdPrefix := isRootCommandOutputDir(target.outputDir) && isAppCommandsPath(rootPath)

	pkgPrefix := ""
	if usePrefix {
		pkgPrefix = str.Of(packageRef).UcFirst().String()
	}

	fieldName := pkgPrefix + target.structName
	paramName := str.Of(pkgPrefix).Camel().String() + target.structName
	typeName := target.structName

	if usePrefix {
		relPath := strings.TrimPrefix(filepath.ToSlash(target.outputDir), "./")
		importPath := fmt.Sprintf("%s/%s", moduleName, relPath)
		lines = insertImportIfMissing(lines, importPath, importAliasForPackageRef(outputPkg, packageRef))
	}

	var fieldType string
	if usePrefix {
		fieldType = fmt.Sprintf("%s.%s", packageRef, typeName)
	} else if useCmdPrefix {
		fieldType = fmt.Sprintf("cmd.%s", typeName)
	} else {
		fieldType = typeName
	}
	fieldLine := fmt.Sprintf("\t%s %s", fieldName, fieldType)
	fieldLine = alignedCommandLine(lines, fieldLine)
	fieldExists := containsLine(lines, fieldLine)
	if !fieldExists {
		lines = insertBeforeClosingBrace(lines, fmt.Sprintf("type %s struct {", commandsType), fieldLine)
	}

	var paramLine string
	if usePrefix {
		paramLine = fmt.Sprintf("\t%s *%s.%s,", paramName, packageRef, typeName)
	} else if useCmdPrefix {
		paramLine = fmt.Sprintf("\t%s *cmd.%s,", paramName, typeName)
	} else {
		paramLine = fmt.Sprintf("\t%s *%s,", paramName, typeName)
	}
	paramLine = alignedCommandLine(lines, paramLine)
	paramExists := containsLine(lines, paramLine)
	if !paramExists {
		lines = insertIntoFuncParams(lines, commandsConstructor, paramLine)
	}

	returnLine := fmt.Sprintf("\t\t%s: *%s,", fieldName, paramName)
	returnLine = alignedCommandLine(lines, returnLine)
	returnExists := containsLine(lines, returnLine)
	if !returnExists {
		lines = insertBeforeClosingBrace(lines, commandsLiteral, returnLine)
	}

	registration, err := commandRegistration(lines, fieldName)
	if err != nil {
		return fmt.Errorf("%s: %w", rootPath, err)
	}
	if !containsLine(lines, registration) {
		lines = insertBeforeClosingBrace(lines, "return []command.Signature{", registration)
	} else if fieldExists && paramExists && returnExists {
		return nil
	}

	if err := plan.goLines(rootPath, lines, fieldLine, paramLine, returnLine, registration); err != nil {
		return fmt.Errorf("writing root_cmd.go: %w", err)
	}

	return nil
}

// removeFromRootCmd removes the command field and its constructor wiring together.
func (c *CommandCmd) removeFromRootCmd(plan *makerPlan, target commandTarget) error {
	rootPath := maker.ActiveAppFile("commands.go", "./internal/cmd/app_commands.go")
	moduleName, err := getGoModuleName()
	if err != nil {
		return fmt.Errorf("getGoModuleName: %w", err)
	}

	lines, _, err := plan.readLines(rootPath)
	if err != nil {
		return fmt.Errorf("reading root_cmd.go: %w", err)
	}

	packageRef := generatedPackageRef(target.outputDir, "cmd")
	usePrefix := !isRootCommandOutputDir(target.outputDir)
	useCmdPrefix := isRootCommandOutputDir(target.outputDir) && isAppCommandsPath(rootPath)

	pkgPrefix := ""
	if usePrefix {
		pkgPrefix = str.Of(packageRef).UcFirst().String()
	}

	fieldName := pkgPrefix + target.structName
	paramName := str.Of(pkgPrefix).Camel().String() + target.structName
	typeName := target.structName

	var fieldType string
	if usePrefix {
		fieldType = fmt.Sprintf("%s.%s", packageRef, typeName)
	} else if useCmdPrefix {
		fieldType = fmt.Sprintf("cmd.%s", typeName)
	} else {
		fieldType = typeName
	}
	fieldLine := fmt.Sprintf("\t%s %s", fieldName, fieldType)
	var paramLine string
	if usePrefix {
		paramLine = fmt.Sprintf("\t%s *%s.%s,", paramName, packageRef, typeName)
	} else if useCmdPrefix {
		paramLine = fmt.Sprintf("\t%s *cmd.%s,", paramName, typeName)
	} else {
		paramLine = fmt.Sprintf("\t%s *%s,", paramName, typeName)
	}
	returnLine := fmt.Sprintf("\t\t%s: *%s,", fieldName, paramName)

	registration, err := commandRegistration(lines, fieldName)
	if err != nil {
		return fmt.Errorf("%s: %w", rootPath, err)
	}
	lines, _ = removeExactLine(lines, registration)
	lines, _ = removeExactLine(lines, alignedCommandLine(lines, fieldLine))
	lines, _ = removeExactLine(lines, alignedCommandLine(lines, paramLine))
	lines, _ = removeExactLine(lines, alignedCommandLine(lines, returnLine))

	if usePrefix {
		relPath := strings.TrimPrefix(filepath.ToSlash(target.outputDir), "./")
		importPath := fmt.Sprintf("%s/%s", moduleName, relPath)
		lines = removeGoImportIfUnused(lines, importPath)
	}

	return plan.goLines(rootPath, lines)
}

// commandListMethod recognizes the editable method emitted for each App.
var commandListMethod = regexp.MustCompile(`^func \((\w+) \*?(?:App)?Commands\) CommandList\(\) \[\]command\.Signature \{`)

// commandRegistration respects the owner's receiver name and refuses to generate unreachable commands.
func commandRegistration(lines []string, field string) (string, error) {
	for _, line := range lines {
		if match := commandListMethod.FindStringSubmatch(strings.TrimSpace(line)); match != nil {
			return "\t\t&" + match[1] + "." + field + ",", nil
		}
	}
	return "", fmt.Errorf("expected a CommandList method returning []command.Signature, see docs/upgrades/commands.md")
}

// appCommandsTypeName preserves compatibility with render-once files that still use AppCommands.
func appCommandsTypeName(lines []string) string {
	for _, line := range lines {
		if strings.Contains(line, "type AppCommands struct {") {
			return "AppCommands"
		}
	}
	return "Commands"
}

// commandTemplate contains the generated command implementation template.
//
//go:embed make_command.tmpl
var commandTemplate string

// isRootCommandOutputDir reports whether outputDir points at the CLI wiring package.
func isRootCommandOutputDir(outputDir string) bool {
	return strings.TrimPrefix(filepath.ToSlash(filepath.Clean(outputDir)), "./") == "internal/cmd"
}

// isDefaultCommandOutputDir reports whether the user left the command output at its default.
func isDefaultCommandOutputDir(outputDir string) bool {
	return filepath.Clean(outputDir) == filepath.Clean(defaultCommandOutputDir)
}

// generatedCommandSignatureName normalizes inferred command names to the lowercase CLI shape the App should expose.
func generatedCommandSignatureName(name string) string {
	parts := str.Of(name).TrimSpace().Split(":")
	clean := make([]string, 0, len(parts))
	for _, part := range parts {
		segment := str.Of(part).TrimSpace().Kebab().ToLower().String()
		if segment == "" {
			continue
		}
		clean = append(clean, segment)
	}
	return strings.Join(clean, ":")
}

// alignedCommandLine accounts for gofmt padding struct tags and keyed literals.
func alignedCommandLine(lines []string, want string) string {
	fields := strings.Fields(want)
	for _, line := range lines {
		if slices.Equal(strings.Fields(line), fields) {
			return line
		}
	}
	return want
}

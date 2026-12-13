package makecmd

import (
	"bytes"
	_ "embed"
	"fmt"
	"go/format"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"text/template"
	"time"

	"goforj.dev/console"
	"goforj.dev/str/v3"

	"goforj.dev/makecmd/internal/maker"
)

// ScheduleCmd generates a scheduled task and wires it into the app scheduler.
type ScheduleCmd struct {
	Name          string `arg:"" help:"Name of the schedule (e.g. Reports:Daily)"`
	OutputDir     string `short:"d" help:"Directory to write the schedule file to. Grouped names default to their owning package path." default:"./internal/schedules"`
	Every         string `name:"every" help:"Run interval as a Go duration. Defaults to a valid starter interval." default:"1h"`
	Remove        bool   `help:"Remove the generated schedule file and wiring instead of creating it."`
	DryRun        bool   `name:"dry-run" help:"Preview remove changes without writing files."`
	Open          bool   `short:"o" help:"Open the generated schedule in your editor."`
	NoOpen        bool   `name:"no-open" help:"Do not open the generated schedule, even when FORJ_MAKE_OPEN would."`
	MakeOpen      string `name:"make-open" env:"FORJ_MAKE_OPEN" default:"never" hidden:""`
	EditorCommand string `name:"editor" env:"FORJ_EDITOR" hidden:""`
}

// defaultScheduleOutputDir is the fallback package for ungrouped schedules.
const defaultScheduleOutputDir = "./internal/schedules"

// NewScheduleCmd creates the make:schedule generator command.
func NewScheduleCmd() *ScheduleCmd {
	return &ScheduleCmd{}
}

// Signature defines CLI metadata for this command.
func (*ScheduleCmd) Signature() string {
	return `name:"make:schedule" help:"Create a new schedule" goforj:"preboot"`
}

// Help defines extended CLI help for this command.
func (*ScheduleCmd) Help() string {
	return maker.CommandExamples(
		maker.CommandExample("make:schedule", "reports:daily", "--every", "24h"),
	)
}

// Run generates the schedule file and updates scheduler wiring.
func (c *ScheduleCmd) Run() error {
	if c.DryRun && !c.Remove {
		return errCreateDryRun
	}
	target, err := c.target()
	if err != nil {
		return err
	}
	if c.Remove {
		return c.remove(target)
	}
	if err := maker.ValidateGeneratedFileOpenFlags(c.Open, c.NoOpen); err != nil {
		return err
	}

	if err := c.writeScheduleFile(target.structName, target.scheduleName, target.interval, target.outputPath); err != nil {
		return err
	}
	if err := c.injectIntoWireFile(target.structName); err != nil {
		return err
	}

	return maker.MaybeOpenGeneratedFile(maker.GeneratedFileOpenOptions{
		Path:          target.outputPath,
		Line:          1,
		Open:          c.Open,
		NoOpen:        c.NoOpen,
		Mode:          c.MakeOpen,
		EditorCommand: c.EditorCommand,
	})
}

type scheduleTarget struct {
	outputPath   string
	structName   string
	scheduleName string
	interval     string
}

// target derives the source location used by creation and removal.
func (c *ScheduleCmd) target() (scheduleTarget, error) {
	if str.Of(c.OutputDir).TrimSpace().IsBlank() {
		c.OutputDir = defaultScheduleOutputDir
	}
	interval := str.Of(c.Every).TrimSpace().String()
	if interval == "" {
		interval = "1h"
	}
	if _, err := time.ParseDuration(interval); err != nil {
		return scheduleTarget{}, fmt.Errorf("invalid --every duration %q: %w", interval, err)
	}

	rawName := str.Of(c.Name).TrimSpace().String()
	structBase := rawName
	parts := str.Of(rawName).Split(":")
	if len(parts) > 1 {
		action := str.Of(parts[len(parts)-1]).TrimSpace().String()
		if action != "" && isDefaultScheduleOutputDir(c.OutputDir) {
			if packageParts := maker.GeneratedPackagePathParts(parts[:len(parts)-1]); len(packageParts) > 0 {
				c.OutputDir = filepath.Join(append([]string{".", "internal"}, packageParts...)...)
			}
		}
		structBase = action
	}

	structName := ensureScheduleSuffix(str.Of(structBase).Pascal().String())
	fileName := str.Of(structName).Snake().String() + ".go"
	outputPath := filepath.Join(c.OutputDir, fileName)
	scheduleName := scheduleNameFromParts(parts, structName)

	return scheduleTarget{
		outputPath:   outputPath,
		structName:   structName,
		scheduleName: scheduleName,
		interval:     interval,
	}, nil
}

// remove deletes the generated artifact and its conventional registration when requested.
func (c *ScheduleCmd) remove(target scheduleTarget) error {
	if err := maker.RemoveGeneratedFile(target.outputPath, c.DryRun); err != nil {
		return err
	}
	return c.removeFromWireFile(target.structName)
}

// scheduleTmpl contains the generated schedule implementation template.
//
//go:embed schedule.tmpl
var scheduleTmpl []byte

// writeScheduleFile renders the schedule implementation.
func (c *ScheduleCmd) writeScheduleFile(structName, scheduleName, interval, outputPath string) error {
	if err := maker.ValidateBehaviorDestination(filepath.Dir(outputPath)); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(outputPath), os.ModePerm); err != nil {
		return err
	}

	var buf bytes.Buffer
	tmpl := template.Must(template.New("schedule").Parse(string(scheduleTmpl)))
	if err := tmpl.Execute(&buf, map[string]string{
		"PackageName":  generatedPackageName(c.OutputDir, "schedules"),
		"StructName":   structName,
		"ScheduleName": scheduleName,
		"Interval":     interval,
	}); err != nil {
		return err
	}

	created, err := createMakerSource("Schedule", outputPath, buf.Bytes())
	if err != nil {
		return err
	}
	if !created {
		console.Infof("Schedule already current in %s", outputPath)
		return nil
	}

	console.Successf("generated schedule %s", outputPath)
	return nil
}

// injectIntoWireFile adds the generated schedule to the app schedule collection.
func (c *ScheduleCmd) injectIntoWireFile(structName string) error {
	injectPath := maker.ActiveAppWireFile("inject_schedules_app.go", "./wire/inject_schedules_app.go")

	moduleName, err := getScheduleGoModuleName()
	if err != nil {
		return err
	}

	pkgName := generatedPackageName(c.OutputDir, "schedules")
	pkgRef := generatedPackageRef(c.OutputDir, "schedules")
	relPath := strings.TrimPrefix(filepath.ToSlash(c.OutputDir), "./")
	importPath := fmt.Sprintf("%s/%s", moduleName, relPath)
	constructor := fmt.Sprintf("%s.New%s", pkgRef, structName)
	constructorLine := fmt.Sprintf("\t%s,", constructor)
	paramName := str.Of(structName).TrimSuffix("Schedule").Camel().String() + "Schedule"
	typeRef := fmt.Sprintf("%s.%s", pkgRef, structName)
	paramLine := fmt.Sprintf("\t%s *%s,", paramName, typeRef)
	scheduleLine := fmt.Sprintf("\t\t%s,", paramName)

	data, err := os.ReadFile(injectPath)
	if err != nil {
		return fmt.Errorf("reading inject_schedules_app.go: %w", err)
	}
	lines := strings.Split(string(data), "\n")
	lines = scheduleInsertImportIfMissing(lines, importPath, importAliasForPackageRef(pkgName, pkgRef))

	for i, line := range lines {
		if strings.HasPrefix(line, "var appScheduleSet = wire.NewSet(") {
			closingIndex := -1
			for j := i + 1; j < len(lines); j++ {
				if strings.TrimSpace(lines[j]) == ")" {
					closingIndex = j
					break
				}
			}
			if closingIndex != -1 && !scheduleContainsLine(lines, constructorLine) {
				lines = append(lines[:closingIndex], append([]string{constructorLine}, lines[closingIndex:]...)...)
			}
			break
		}
	}
	if !scheduleContainsFuncParam(lines, "ProvideAppSchedules", paramName, typeRef) {
		lines = scheduleInsertIntoFuncParams(lines, "ProvideAppSchedules", paramLine)
	}
	if !scheduleContainsLine(lines, scheduleLine) {
		lines = scheduleInsertIntoCall(lines, "return schedules.NewAppSchedules(", scheduleLine)
	}

	formatted, err := format.Source([]byte(strings.Join(lines, "\n")))
	if err != nil {
		return fmt.Errorf("gofmt inject_schedules_app.go: %w", err)
	}
	if err := os.WriteFile(injectPath, formatted, 0644); err != nil {
		return fmt.Errorf("writing inject_schedules_app.go: %w", err)
	}

	console.Successf("injected into %s: %s", injectPath, constructor)
	return nil
}

// removeFromWireFile unregisters the constructor from the owning App's provider set.
func (c *ScheduleCmd) removeFromWireFile(structName string) error {
	injectPath := maker.ActiveAppWireFile("inject_schedules_app.go", "./wire/inject_schedules_app.go")
	registryPath := maker.ActiveAppFile("schedules.go")

	moduleName, err := getScheduleGoModuleName()
	if err != nil {
		return err
	}

	pkgRef := generatedPackageRef(c.OutputDir, "schedules")
	relPath := strings.TrimPrefix(filepath.ToSlash(c.OutputDir), "./")
	importPath := fmt.Sprintf("%s/%s", moduleName, relPath)
	constructor := fmt.Sprintf("%s.New%s", pkgRef, structName)
	constructorLine := fmt.Sprintf("\t%s,", constructor)
	paramName := str.Of(structName).TrimSuffix("Schedule").Camel().String() + "Schedule"
	typeRef := fmt.Sprintf("%s.%s", pkgRef, structName)
	fieldLine := fmt.Sprintf("\t%s *%s", paramName, typeRef)
	paramLine := fmt.Sprintf("\t%s *%s,", paramName, typeRef)
	assignLine := fmt.Sprintf("\t\t%s: %s,", paramName, paramName)
	scheduleLine := fmt.Sprintf("\t\t%s,", paramName)
	registerBlock := []string{
		fmt.Sprintf("\tif err := schedules.RegisterRecurring(s, r.%s); err != nil {", paramName),
		"\t\treturn err",
		"\t}",
	}

	lines, _, err := readGeneratorGoFile(injectPath)
	if err != nil {
		return fmt.Errorf("reading inject_schedules_app.go: %w", err)
	}
	original := append([]string{}, lines...)
	var removed bool
	lines, removedConstructor := removeExactLine(lines, constructorLine)
	lines, removedParam := removeExactLine(lines, paramLine)
	lines, removedSchedule := removeExactLine(lines, scheduleLine)
	removed = removedConstructor || removedParam || removedSchedule
	lines = removeGoImportIfUnused(lines, importPath, pkgRef+".")

	changed, err := writeGeneratorGoLinesIfChanged(injectPath, original, lines, c.DryRun)
	if err != nil {
		return err
	}
	if registryLines, _, err := readGeneratorGoFile(registryPath); err == nil {
		originalRegistry := append([]string{}, registryLines...)
		var removedField, removedLegacyParam, removedAssign, removedRegistration bool
		registryLines, removedField = removeExactLine(registryLines, fieldLine)
		registryLines, removedLegacyParam = removeExactLine(registryLines, paramLine)
		registryLines, removedAssign = removeExactLine(registryLines, assignLine)
		registryLines, removedRegistration = removeExactBlock(registryLines, registerBlock)
		registryLines = removeGoImportIfUnused(registryLines, importPath, pkgRef+".")
		if _, err := writeGeneratorGoLinesIfChanged(registryPath, originalRegistry, registryLines, c.DryRun); err != nil {
			return err
		}
		removed = removed || removedField || removedLegacyParam || removedAssign || removedRegistration
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("reading app/schedules.go: %w", err)
	}
	if removed {
		if c.DryRun {
			console.Infof("Would remove %s schedule wiring from %s", paramName, injectPath)
		} else {
			console.Successf("Removed %s schedule wiring from %s", paramName, injectPath)
		}
	} else if !changed {
		console.Infof("No matching schedule wiring found in %s", injectPath)
	}
	return nil
}

// ensureScheduleSuffix appends Schedule when name does not already use that suffix.
func ensureScheduleSuffix(name string) string {
	clean := str.Of(name).TrimSpace()
	if clean.IsBlank() {
		return "ExampleSchedule"
	}
	if clean.HasSuffix("Schedule") {
		return clean.String()
	}
	return clean.String() + "Schedule"
}

// isDefaultScheduleOutputDir reports whether the user left the schedule output at its default.
func isDefaultScheduleOutputDir(outputDir string) bool {
	return filepath.Clean(outputDir) == filepath.Clean(defaultScheduleOutputDir)
}

// scheduleNameFromParts converts a grouped generator name into the operational schedule name.
func scheduleNameFromParts(parts []string, structName string) string {
	if len(parts) == 0 {
		return str.Of(structName).TrimSuffix("Schedule").ToLower().String()
	}
	names := make([]string, 0, len(parts))
	for _, part := range parts {
		clean := str.Of(part).TrimSpace().Kebab().String()
		if clean == "" {
			continue
		}
		names = append(names, clean)
	}
	if len(names) == 0 {
		return str.Of(structName).TrimSuffix("Schedule").ToLower().String()
	}
	return strings.Join(names, ":")
}

// getScheduleGoModuleName reads the module path from the current go.mod.
func getScheduleGoModuleName() (string, error) {
	data, err := os.ReadFile("go.mod")
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "module ") {
			return str.Of(line).TrimPrefix("module ").TrimSpace().String(), nil
		}
	}
	return "", fmt.Errorf("module name not found in go.mod")
}

// scheduleInsertImportIfMissing adds an import path with an optional alias.
func scheduleInsertImportIfMissing(lines []string, importPath string, aliases ...string) []string {
	for _, line := range lines {
		if strings.Contains(line, importPath) {
			return lines
		}
	}

	alias := ""
	if len(aliases) > 0 {
		alias = strings.TrimSpace(aliases[0])
	}
	importLine := fmt.Sprintf("\t%q", importPath)
	if alias != "" {
		importLine = fmt.Sprintf("\t%s %q", alias, importPath)
	}
	for i, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "import (") {
			return append(lines[:i+1], append([]string{importLine}, lines[i+1:]...)...)
		}
	}
	return lines
}

// scheduleContainsLine reports whether lines contain line after trimming whitespace.
func scheduleContainsLine(lines []string, line string) bool {
	for _, l := range lines {
		if strings.TrimSpace(l) == strings.TrimSpace(line) {
			return true
		}
	}
	return false
}

// scheduleInsertIntoFuncParams inserts a parameter line before a function parameter list closes.
func scheduleInsertIntoFuncParams(lines []string, funcName string, paramLine string) []string {
	for i, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "func "+funcName) && strings.Contains(line, "(") {
			if strings.Contains(line, "()") {
				parts := strings.SplitN(line, "()", 2)
				replacement := []string{
					parts[0] + "(",
					paramLine,
					")" + parts[1],
				}
				lines = append(lines[:i], append(replacement, lines[i+1:]...)...)
				break
			}
			for j := i; j < len(lines); j++ {
				if strings.Contains(lines[j], ")") {
					lines = append(lines[:j], append([]string{paramLine}, lines[j:]...)...)
					break
				}
			}
			break
		}
	}
	return lines
}

// scheduleInsertIntoCall inserts a line before a multi-line call closes.
func scheduleInsertIntoCall(lines []string, callStart string, insert string) []string {
	for i, line := range lines {
		if strings.Contains(line, callStart) {
			if strings.Contains(line, callStart+")") {
				before, after, _ := strings.Cut(line, callStart+")")
				indent := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
				replacement := []string{
					before + callStart,
					insert,
					indent + ")" + after,
				}
				lines = append(lines[:i], append(replacement, lines[i+1:]...)...)
				break
			}
			for j := i + 1; j < len(lines); j++ {
				if strings.TrimSpace(lines[j]) == ")" {
					lines = append(lines[:j], append([]string{insert}, lines[j:]...)...)
					break
				}
			}
			break
		}
	}
	return lines
}

// insertScheduleRegisterBlock inserts generated schedule registration before the registry returns.
func insertScheduleRegisterBlock(lines []string, block []string) []string {
	inRegister := false
	for i, line := range lines {
		if strings.Contains(line, "func (r *ScheduleRegistry) Register(") {
			inRegister = true
			continue
		}
		if inRegister && strings.TrimSpace(line) == "return nil" {
			insert := append([]string{}, block...)
			insert = append(insert, "")
			return append(lines[:i], append(insert, lines[i:]...)...)
		}
	}
	return lines
}

// scheduleContainsFuncParam reports whether a function has a matching pointer parameter.
func scheduleContainsFuncParam(lines []string, funcName, param, typeName string) bool {
	pattern := fmt.Sprintf(`^\s*%s\s+\*%s,?\s*$`, regexp.QuoteMeta(param), regexp.QuoteMeta(typeName))
	inFunc := false
	for _, line := range lines {
		if strings.Contains(line, fmt.Sprintf("func %s(", funcName)) {
			inFunc = true
		}
		if inFunc && strings.Contains(line, ")") {
			break
		}
		if inFunc && regexp.MustCompile(pattern).MatchString(line) {
			return true
		}
	}
	return false
}

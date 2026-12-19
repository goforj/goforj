package makecmd

import (
	"bytes"
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"text/template"
	"time"

	"goforj.dev/command"
	"goforj.dev/makecmd/internal/maker"
	"goforj.dev/str/v3"
)

// ScheduleCmd generates a scheduled task and wires it into the app scheduler.
type ScheduleCmd struct {
	Name          string
	OutputDir     string
	Every         string
	Remove        bool
	DryRun        bool
	Diff          bool
	Open          bool
	NoOpen        bool
	MakeOpen      string
	EditorCommand string
}

// defaultScheduleOutputDir is the fallback package for ungrouped schedules.
const defaultScheduleOutputDir = "./internal/schedules"

// NewScheduleCmd creates the make:schedule generator command.
func NewScheduleCmd() *ScheduleCmd {
	return &ScheduleCmd{}
}

// Define declares CLI metadata for this command.
func (c *ScheduleCmd) Define(cmd *command.Command) {
	cmd.Name("make:schedule").Summary("Create a new schedule")
	cmd.Description(c.Help())
	cmd.Arg(&c.Name).Help("Name of the schedule (e.g. Reports:Daily)")
	cmd.Flag(&c.OutputDir).Short('d').Help("Directory to write the schedule file to. Grouped names default to their owning package path.").Default("./internal/schedules")
	cmd.Flag(&c.Every).Help("Run interval as a Go duration. Defaults to a valid starter interval.").Default("1h")
	cmd.Flag(&c.Remove).Help("Remove the generated schedule file and wiring instead of creating it.")
	cmd.Flag(&c.DryRun).Help("Preview creation or removal without writing files.")
	cmd.Flag(&c.Diff).Help("Preview creation with source changes without writing files.")
	cmd.Flag(&c.Open).Short('o').Help("Open the generated schedule in your editor.")
	cmd.Flag(&c.NoOpen).Help("Do not open the generated schedule, even when FORJ_MAKE_OPEN would.")
	cmd.Flag(&c.MakeOpen).Env("FORJ_MAKE_OPEN").Default("never").Hidden()
	cmd.Flag(&c.EditorCommand).Name("editor").Env("FORJ_EDITOR").Hidden()
}

// Preboot marks a command that can run before services are wired.
func (*ScheduleCmd) Preboot() {}

// Help defines extended CLI help for this command.
func (*ScheduleCmd) Help() string {
	return maker.CommandExamples(
		maker.CommandExample("make:schedule", "reports:daily", "--every", "24h"),
	)
}

// Run generates the schedule file and updates scheduler wiring.
func (c *ScheduleCmd) Run() error {
	var plan makerPlan
	if c.Diff && c.Remove {
		return fmt.Errorf("--diff is only supported for creation")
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

	if err := c.writeScheduleFile(&plan, target); err != nil {
		return err
	}
	if err := c.injectIntoWireFile(&plan, target); err != nil {
		return err
	}

	if c.DryRun || c.Diff {
		return plan.preview("Schedule · "+c.Name, c.Diff)
	}
	if err := plan.apply(); err != nil {
		return err
	}
	printMakerResult("Registered", "Schedule "+c.Name, makerDetail("File", target.outputPath))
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
	cadence      string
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
	duration, err := time.ParseDuration(interval)
	if err != nil {
		return scheduleTarget{}, fmt.Errorf("invalid --every duration %q: %w", interval, err)
	}

	var cadence string
	if !c.Remove {
		if duration <= 0 {
			return scheduleTarget{}, fmt.Errorf("--every must be positive")
		}
		// Older Apps keep using Name and Interval until their scheduler runtime is refreshed.
		runtime, err := os.ReadFile(filepath.Join(defaultScheduleOutputDir, "app_schedules.go"))
		if err != nil && !os.IsNotExist(err) {
			return scheduleTarget{}, err
		}
		if bytes.Contains(runtime, []byte("func Defined(")) {
			cadence = scheduleCadence(duration)
		}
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
		cadence:      cadence,
	}, nil
}

// remove deletes the generated artifact and its conventional registration when requested.
func (c *ScheduleCmd) remove(target scheduleTarget) error {
	var plan makerPlan
	if err := c.removeFromWireFile(&plan, target.structName); err != nil {
		return err
	}
	return plan.finishRemoval(target.outputPath, c.DryRun)
}

// scheduleTmpl contains the generated schedule implementation template.
//
//go:embed schedule.tmpl
var scheduleTmpl []byte

// scheduleCadence preserves exact elapsed time, including fractional and compound durations.
func scheduleCadence(duration time.Duration) string {
	switch duration {
	case time.Minute:
		return "EveryMinute()"
	case 5 * time.Minute:
		return "EveryFiveMinutes()"
	}
	for _, unit := range []struct {
		size time.Duration
		name string
	}{
		{time.Hour, "Hour"}, {time.Minute, "Minute"}, {time.Second, "Second"},
		{time.Millisecond, "Millisecond"}, {time.Microsecond, "Microsecond"}, {time.Nanosecond, "Nanosecond"},
	} {
		if duration%unit.size == 0 {
			if duration == unit.size {
				return "Every(time." + unit.name + ")"
			}
			return fmt.Sprintf("Every(%d * time.%s)", duration/unit.size, unit.name)
		}
	}
	panic("unreachable: every duration is a whole number of nanoseconds")
}

// writeScheduleFile renders the schedule implementation.
func (c *ScheduleCmd) writeScheduleFile(plan *makerPlan, target scheduleTarget) error {
	outputPath := target.outputPath
	if err := maker.ValidateBehaviorDestination(filepath.Dir(outputPath)); err != nil {
		return err
	}

	var scheduleImport, qualifier string
	if target.cadence != "" && !isDefaultScheduleOutputDir(c.OutputDir) {
		module, err := getGoModuleName()
		if err != nil {
			return err
		}
		scheduleImport, qualifier = module+"/internal/schedules", "schedules."
	}
	var buf bytes.Buffer
	tmpl := template.Must(template.New("schedule").Parse(string(scheduleTmpl)))
	if err := tmpl.Execute(&buf, map[string]any{
		"Cadence":      target.cadence,
		"Import":       scheduleImport,
		"Qualifier":    qualifier,
		"UseTime":      target.cadence == "" || strings.Contains(target.cadence, "time."),
		"PackageName":  generatedPackageName(c.OutputDir, "schedules"),
		"StructName":   target.structName,
		"ScheduleName": target.scheduleName,
		"Interval":     target.interval,
	}); err != nil {
		return err
	}

	_, err := plan.createSource("Schedule", outputPath, buf.Bytes())
	return err
}

// injectIntoWireFile adds the generated schedule to the app schedule collection.
func (c *ScheduleCmd) injectIntoWireFile(plan *makerPlan, target scheduleTarget) error {
	structName := target.structName
	injectPath := maker.ActiveAppWireFile("inject_schedules_app.go", "./wire/inject_schedules_app.go")

	moduleName, err := getGoModuleName()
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
	if target.cadence != "" {
		scheduleLine = fmt.Sprintf("\t\tschedules.Defined(%s),", paramName)
	}

	lines, _, err := plan.readLines(injectPath)
	if err != nil {
		return fmt.Errorf("reading inject_schedules_app.go: %w", err)
	}

	lines = insertImportIfMissing(lines, importPath, importAliasForPackageRef(pkgName, pkgRef))

	lines, err = insertIntoCallBlock(injectPath, lines, "var appScheduleSet = wire.NewSet(", constructorLine)
	if err != nil {
		return err
	}
	if !scheduleContainsFuncParam(lines, "ProvideAppSchedules", paramName, typeRef) {
		lines = insertIntoFuncParams(lines, "ProvideAppSchedules", paramLine)
	}
	lines, err = insertIntoCallBlock(injectPath, lines, "return schedules.NewAppSchedules(", scheduleLine)
	if err != nil {
		return err
	}
	if !scheduleContainsFuncParam(lines, "ProvideAppSchedules", paramName, typeRef) {
		return fmt.Errorf("cannot register %s in %s", paramName, injectPath)
	}
	return plan.goLines(injectPath, lines)
}

// removeFromWireFile unregisters the constructor from the owning App's provider set.
func (c *ScheduleCmd) removeFromWireFile(plan *makerPlan, structName string) error {
	injectPath := maker.ActiveAppWireFile("inject_schedules_app.go", "./wire/inject_schedules_app.go")
	registryPath := maker.ActiveAppFile("schedules.go")

	moduleName, err := getGoModuleName()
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

	lines, _, err := plan.readLines(injectPath)
	if err != nil {
		return fmt.Errorf("reading inject_schedules_app.go: %w", err)
	}

	lines, _ = removeExactLine(lines, constructorLine)
	lines, _ = removeExactLine(lines, paramLine)
	lines, _ = removeExactLine(lines, scheduleLine)
	lines, _ = removeExactLine(lines, fmt.Sprintf("\t\tschedules.Defined(%s),", paramName))

	lines = removeGoImportIfUnused(lines, importPath)

	err = plan.goLines(injectPath, lines)
	if err != nil {
		return err
	}
	if registryLines, _, err := plan.readLines(registryPath); err == nil {

		registryLines, _ = removeExactLine(registryLines, fieldLine)
		registryLines, _ = removeExactLine(registryLines, paramLine)
		registryLines, _ = removeExactLine(registryLines, assignLine)
		registryLines, _ = removeExactBlock(registryLines, registerBlock)
		registryLines = removeGoImportIfUnused(registryLines, importPath)
		if err := plan.goLines(registryPath, registryLines); err != nil {
			return err
		}

	} else if !os.IsNotExist(err) {
		return fmt.Errorf("reading app/schedules.go: %w", err)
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

package makecmd

import (
	"bytes"
	_ "embed"
	"fmt"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"text/template"

	"goforj.dev/command"
	"goforj.dev/makecmd/internal/maker"
	"goforj.dev/str/v3"
)

// SubscriberCmd generates an event subscriber and wires it into the app event buses.
type SubscriberCmd struct {
	Name          string
	OutputDir     string
	Bus           string
	Remove        bool
	DryRun        bool
	Diff          bool
	Open          bool
	NoOpen        bool
	MakeOpen      string
	EditorCommand string
}

// defaultSubscriberOutputDir is the fallback package for ungrouped subscribers.
const defaultSubscriberOutputDir = "./internal/events"

// NewSubscriberCmd creates the make:subscriber generator command.
func NewSubscriberCmd() *SubscriberCmd {
	return &SubscriberCmd{}
}

// Define declares CLI metadata for this command.
func (c *SubscriberCmd) Define(cmd *command.Command) {
	cmd.Name("make:subscriber").Summary("Create a new event subscriber")
	cmd.Description(c.Help())
	cmd.Arg(&c.Name).Help("Name of the subscriber event (e.g. Billing:InvoicePaid)")
	cmd.Flag(&c.OutputDir).Short('d').Help("Directory to write the subscriber file to. Grouped names default to their owning package path.").Default("./internal/events")
	cmd.Flag(&c.Bus).Help("Event bus to subscribe on. Defaults to the default bus.").Default("default")
	cmd.Flag(&c.Remove).Help("Remove the generated subscriber file and wiring instead of creating it.")
	cmd.Flag(&c.DryRun).Help("Preview creation or removal without writing files.")
	cmd.Flag(&c.Diff).Help("Preview creation with source changes without writing files.")
	cmd.Flag(&c.Open).Short('o').Help("Open the generated subscriber in your editor.")
	cmd.Flag(&c.NoOpen).Help("Do not open the generated subscriber, even when FORJ_MAKE_OPEN would.")
	cmd.Flag(&c.MakeOpen).Env("FORJ_MAKE_OPEN").Default("never").Hidden()
	cmd.Flag(&c.EditorCommand).Name("editor").Env("FORJ_EDITOR").Hidden()
}

// Preboot marks a command that can run before services are wired.
func (*SubscriberCmd) Preboot() {}

// Help defines extended CLI help for this command.
func (*SubscriberCmd) Help() string {
	return maker.CommandExamples(
		maker.CommandExample("make:subscriber", "billing:invoice-paid"),
		maker.CommandExample("make:subscriber", "billing:invoice-paid", "--bus", "audit"),
	)
}

// Run generates the subscriber file and updates event subscriber wiring.
func (c *SubscriberCmd) Run() error {
	var plan makerPlan
	if c.Diff && c.Remove {
		return fmt.Errorf("--diff is only supported for creation")
	}
	if err := maker.ValidateGeneratedFileOpenFlags(c.Open, c.NoOpen); err != nil {
		return err
	}

	target := c.target()
	busName := subscriberBusName(c.Bus)
	if c.Remove {
		return c.remove(target, busName)
	}

	if err := c.writeSubscriberFile(&plan, target); err != nil {
		return err
	}
	if err := c.injectIntoWireFile(&plan, target, busName); err != nil {
		return err
	}

	if c.DryRun || c.Diff {
		return plan.preview("Subscriber · "+c.Name, c.Diff)
	}
	if err := plan.apply(); err != nil {
		return err
	}
	printMakerResult("Registered", "Subscriber "+target.structName,
		makerDetail("File", target.outputPath),
		makerDetail("Bus", busName),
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

// remove deletes the generated artifact and its conventional registration when requested.
func (c *SubscriberCmd) remove(target subscriberTarget, busName string) error {
	var plan makerPlan
	if err := c.removeFromWireFile(&plan, target, busName); err != nil {
		return err
	}
	return plan.finishRemoval(target.outputPath, c.DryRun)
}

// subscriberTarget is the normalized filesystem and type metadata for a generated subscriber.
type subscriberTarget struct {
	outputDir  string
	outputPath string
	structName string
	eventName  string
}

// target resolves grouped subscriber names into colocated package output.
func (c *SubscriberCmd) target() subscriberTarget {
	if str.Of(c.OutputDir).TrimSpace().IsBlank() {
		c.OutputDir = defaultSubscriberOutputDir
	}

	rawName := str.Of(c.Name).TrimSpace().String()
	structBase := rawName
	parts := str.Of(rawName).Split(":")
	if len(parts) > 1 {
		action := str.Of(parts[len(parts)-1]).TrimSpace().String()
		if action != "" && isDefaultSubscriberOutputDir(c.OutputDir) {
			if packageParts := maker.GeneratedPackagePathParts(parts[:len(parts)-1]); len(packageParts) > 0 {
				c.OutputDir = filepath.Join(append([]string{".", "internal"}, packageParts...)...)
			}
		}
		structBase = action
	}

	baseName := str.Of(structBase).Pascal().String()
	baseName = str.Of(baseName).TrimSuffix("Subscriber").String()
	eventName := ensureEventSuffix(baseName)
	subscriberName := ensureSubscriberSuffix(str.Of(baseName).TrimSuffix("Event").String())
	fileName := str.Of(subscriberName).Snake().String() + ".go"

	return subscriberTarget{
		outputDir:  c.OutputDir,
		outputPath: filepath.Join(c.OutputDir, fileName),
		structName: subscriberName,
		eventName:  eventName,
	}
}

// writeSubscriberFile renders the subscriber implementation.
func (c *SubscriberCmd) writeSubscriberFile(plan *makerPlan, target subscriberTarget) error {
	if err := maker.ValidateBehaviorDestination(filepath.Dir(target.outputPath)); err != nil {
		return err
	}

	var buf bytes.Buffer
	tmpl := template.Must(template.New("subscriber").Parse(string(subscriberTmpl)))
	if err := tmpl.Execute(&buf, map[string]string{
		"PackageName": generatedPackageName(target.outputDir, "events"),
		"StructName":  target.structName,
		"EventName":   target.eventName,
	}); err != nil {
		return err
	}

	_, err := plan.createSource("Subscriber", target.outputPath, buf.Bytes())
	return err
}

// injectIntoWireFile registers the subscriber constructor and event bus subscription.
func (c *SubscriberCmd) injectIntoWireFile(plan *makerPlan, target subscriberTarget, busName string) error {
	injectPath := maker.ActiveAppWireFile("inject_subscribers_app.go", "./app/wire/inject_event_subscribers.go", "./wire/inject_subscribers_app.go", "./wire/inject_event_subscribers.go")

	moduleName, err := getGoModuleName()
	if err != nil {
		return err
	}

	packageName := generatedPackageName(target.outputDir, "events")
	relPath := strings.TrimPrefix(filepath.ToSlash(target.outputDir), "./")
	importPath := fmt.Sprintf("%s/%s", moduleName, relPath)
	lines, text, err := plan.readLines(injectPath)
	if err != nil {
		return fmt.Errorf("reading inject_subscribers_app.go: %w", err)
	}
	packageRef, err := subscriberImportReference(text, importPath, generatedPackageRef(target.outputDir, "cmd"))
	if err != nil {
		return err
	}

	constructor := fmt.Sprintf("%s.New%s", packageRef, target.structName)
	constructorLine := fmt.Sprintf("\t%s,", constructor)
	paramName := str.Of(packageRef + target.structName).Camel().String()
	typeRef := fmt.Sprintf("%s.%s", packageRef, target.structName)
	paramLine := fmt.Sprintf("\t%s *%s,", paramName, typeRef)
	busVar := paramName + "Bus"
	handlerLine := fmt.Sprintf("\tif _, err := %s.Subscribe(context.Background(), %s.Handle); err != nil {", busVar, paramName)
	subscriptionLines := []string{
		fmt.Sprintf("\t%s := eventManager.Named(%q)", busVar, busName),
		fmt.Sprintf("\tif %s == nil {", busVar),
		fmt.Sprintf("\t\treturn nil, fmt.Errorf(\"event bus %%q is not configured\", %q)", busName),
		"\t}",
		handlerLine,
		"\t\treturn nil, err",
		"\t}",
	}

	lines = insertImportIfMissing(lines, importPath, importAliasForPackageRef(packageName, packageRef))
	lines = insertImportIfMissing(lines, "fmt", "")
	lines = insertImportIfMissing(lines, "context", "")
	lines, err = insertIntoCallBlock(injectPath, lines, "var appSubscriberSet = wire.NewSet(", constructorLine)
	if err != nil {
		return err
	}
	if !containsLine(lines, paramLine) {
		lines = insertIntoFuncParams(lines, "ProvideEventSubscribers", paramLine)
	}
	if !containsLine(lines, handlerLine) {
		lines = subscriberInsertBeforeReturn(lines, subscriptionLines)
	}

	if err := plan.goLines(injectPath, lines, paramLine, handlerLine, subscriptionLines[0]); err != nil {
		return fmt.Errorf("writing inject_subscribers_app.go: %w", err)
	}

	return nil
}

// removeFromWireFile unregisters the constructor from the owning App's provider set.
func (c *SubscriberCmd) removeFromWireFile(plan *makerPlan, target subscriberTarget, busName string) error {
	injectPath := maker.ActiveAppWireFile("inject_subscribers_app.go", "./app/wire/inject_event_subscribers.go", "./wire/inject_subscribers_app.go", "./wire/inject_event_subscribers.go")

	moduleName, err := getGoModuleName()
	if err != nil {
		return err
	}

	relPath := strings.TrimPrefix(filepath.ToSlash(target.outputDir), "./")
	importPath := fmt.Sprintf("%s/%s", moduleName, relPath)
	lines, text, err := plan.readLines(injectPath)
	if err != nil {
		return fmt.Errorf("reading inject_subscribers_app.go: %w", err)
	}
	packageRef, err := subscriberImportReference(text, importPath, generatedPackageRef(target.outputDir, "cmd"))
	if err != nil {
		return err
	}

	constructor := fmt.Sprintf("%s.New%s", packageRef, target.structName)
	constructorLine := fmt.Sprintf("\t%s,", constructor)
	paramName := str.Of(packageRef + target.structName).Camel().String()
	typeRef := fmt.Sprintf("%s.%s", packageRef, target.structName)
	paramLine := fmt.Sprintf("\t%s *%s,", paramName, typeRef)
	busVar := paramName + "Bus"
	handlerLine := fmt.Sprintf("\tif _, err := %s.Subscribe(context.Background(), %s.Handle); err != nil {", busVar, paramName)
	subscriptionLines := []string{
		fmt.Sprintf("\t%s := eventManager.Named(%q)", busVar, busName),
		fmt.Sprintf("\tif %s == nil {", busVar),
		fmt.Sprintf("\t\treturn nil, fmt.Errorf(\"event bus %%q is not configured\", %q)", busName),
		"\t}",
		handlerLine,
		"\t\treturn nil, err",
		"\t}",
	}

	lines, _ = removeExactLine(lines, constructorLine)
	lines, _ = removeExactLine(lines, paramLine)
	lines, _ = removeExactBlock(lines, subscriptionLines)

	lines = removeGoImportIfUnused(lines, importPath)
	lines = removeGoImportIfUnused(lines, "fmt")
	lines = removeGoImportIfUnused(lines, "context")

	return plan.goLines(injectPath, lines)
}

// ensureSubscriberSuffix appends Subscriber when name does not already use that suffix.
func ensureSubscriberSuffix(name string) string {
	clean := str.Of(name).TrimSpace()
	if clean.IsBlank() {
		return "ExampleSubscriber"
	}
	if clean.HasSuffix("Subscriber") {
		return clean.String()
	}
	return clean.String() + "Subscriber"
}

// isDefaultSubscriberOutputDir reports whether the user left the subscriber output at its default.
func isDefaultSubscriberOutputDir(outputDir string) bool {
	return filepath.Clean(outputDir) == filepath.Clean(defaultSubscriberOutputDir)
}

// subscriberBusName returns the event bus selected for subscriber registration.
func subscriberBusName(busName string) string {
	if clean := str.Of(busName).TrimSpace().ToLower(); !clean.IsBlank() {
		return clean.String()
	}
	return "default"
}

// subscriberInsertBeforeReturn inserts subscription code before the ready marker return.
func subscriberInsertBeforeReturn(lines []string, insert []string) []string {
	for i, line := range lines {
		if strings.TrimSpace(line) == "return &EventSubscribersReady{}, nil" {
			return append(lines[:i], append(insert, lines[i:]...)...)
		}
	}
	return lines
}

// subscriberTmpl contains the generated subscriber implementation template.
//
//go:embed subscriber.tmpl
var subscriberTmpl []byte

// subscriberImportReference reserves one reference per path and reuses it on removal.
func subscriberImportReference(source, importPath, preferred string) (string, error) {
	file, err := parser.ParseFile(token.NewFileSet(), "inject_subscribers_app.go", source, parser.ImportsOnly)
	if err != nil {
		return "", err
	}
	used := make(map[string]bool, len(file.Imports))
	for _, spec := range file.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			return "", err
		}
		reference := filepath.Base(path)
		if spec.Name != nil {
			reference = spec.Name.Name
		}
		if path == importPath {
			if reference == "_" || reference == "." {
				return "", fmt.Errorf("use a named import for the subscriber package %s", importPath)
			}
			return reference, nil
		}
		used[reference] = true
	}
	if !used[preferred] {
		return preferred, nil
	}
	for index := 2; ; index++ {
		candidate := preferred + strconv.Itoa(index)
		if !used[candidate] {
			return candidate, nil
		}
	}
}

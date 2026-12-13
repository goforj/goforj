package makecmd

import (
	"bytes"
	_ "embed"
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"text/template"

	"goforj.dev/console"
	"goforj.dev/str/v3"

	"goforj.dev/makecmd/internal/maker"
)

// SubscriberCmd generates an event subscriber and wires it into the app event buses.
type SubscriberCmd struct {
	Name          string `arg:"" help:"Name of the subscriber event (e.g. Billing:InvoicePaid)"`
	OutputDir     string `short:"d" help:"Directory to write the subscriber file to. Grouped names default to their owning package path." default:"./internal/events"`
	Bus           string `name:"bus" help:"Event bus to subscribe on. Defaults to the default bus." default:"default"`
	Remove        bool   `help:"Remove the generated subscriber file and wiring instead of creating it."`
	DryRun        bool   `name:"dry-run" help:"Preview remove changes without writing files."`
	Open          bool   `short:"o" help:"Open the generated subscriber in your editor."`
	NoOpen        bool   `name:"no-open" help:"Do not open the generated subscriber, even when FORJ_MAKE_OPEN would."`
	MakeOpen      string `name:"make-open" env:"FORJ_MAKE_OPEN" default:"never" hidden:""`
	EditorCommand string `name:"editor" env:"FORJ_EDITOR" hidden:""`
}

// defaultSubscriberOutputDir is the fallback package for ungrouped subscribers.
const defaultSubscriberOutputDir = "./internal/events"

// NewSubscriberCmd creates the make:subscriber generator command.
func NewSubscriberCmd() *SubscriberCmd {
	return &SubscriberCmd{}
}

// Signature defines CLI metadata for this command.
func (*SubscriberCmd) Signature() string {
	return `name:"make:subscriber" help:"Create a new event subscriber" goforj:"preboot"`
}

// Help defines extended CLI help for this command.
func (*SubscriberCmd) Help() string {
	return maker.CommandExamples(
		maker.CommandExample("make:subscriber", "billing:invoice-paid"),
		maker.CommandExample("make:subscriber", "billing:invoice-paid", "--bus", "audit"),
	)
}

// Run generates the subscriber file and updates event subscriber wiring.
func (c *SubscriberCmd) Run() error {
	if c.DryRun && !c.Remove {
		return errCreateDryRun
	}
	if err := maker.ValidateGeneratedFileOpenFlags(c.Open, c.NoOpen); err != nil {
		return err
	}

	target := c.target()
	busName := subscriberBusName(c.Bus)
	if c.Remove {
		return c.remove(target, busName)
	}

	if err := c.writeSubscriberFile(target); err != nil {
		return err
	}
	if err := c.injectIntoWireFile(target, busName); err != nil {
		return err
	}

	console.Successf("subscribed %s on %s", target.structName, busName)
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
	if err := maker.RemoveGeneratedFile(target.outputPath, c.DryRun); err != nil {
		return err
	}
	return c.removeFromWireFile(target, busName)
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
func (c *SubscriberCmd) writeSubscriberFile(target subscriberTarget) error {
	if err := maker.ValidateBehaviorDestination(filepath.Dir(target.outputPath)); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(target.outputPath), os.ModePerm); err != nil {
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

	created, err := createMakerSource("Subscriber", target.outputPath, buf.Bytes())
	if err != nil {
		return err
	}
	if !created {
		console.Infof("Subscriber already current in %s", target.outputPath)
		return nil
	}

	console.Successf("generated subscriber %s", target.outputPath)
	return nil
}

// injectIntoWireFile registers the subscriber constructor and event bus subscription.
func (c *SubscriberCmd) injectIntoWireFile(target subscriberTarget, busName string) error {
	injectPath := maker.ActiveAppWireFile("inject_subscribers_app.go", "./app/wire/inject_event_subscribers.go", "./wire/inject_subscribers_app.go", "./wire/inject_event_subscribers.go")

	moduleName, err := getGoModuleName()
	if err != nil {
		return err
	}

	packageName := generatedPackageName(target.outputDir, "events")
	relPath := strings.TrimPrefix(filepath.ToSlash(target.outputDir), "./")
	importPath := fmt.Sprintf("%s/%s", moduleName, relPath)
	lines, text, err := readGeneratorGoFile(injectPath)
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
	lines = insertImportIfMissing(lines, "fmt")
	lines = insertImportIfMissing(lines, "context")
	lines = insertIntoCallBlock(lines, "var appSubscriberSet = wire.NewSet(", constructorLine)
	if !containsLine(lines, paramLine) {
		lines = insertIntoFuncParams(lines, "ProvideEventSubscribers", paramLine)
	}
	if !containsLine(lines, handlerLine) {
		lines = subscriberInsertBeforeReturn(lines, subscriptionLines)
	}

	if err := writeGeneratorGoLines(injectPath, lines); err != nil {
		return fmt.Errorf("writing inject_subscribers_app.go: %w", err)
	}

	console.Successf("injected into %s: %s", injectPath, constructor)
	return nil
}

// removeFromWireFile unregisters the constructor from the owning App's provider set.
func (c *SubscriberCmd) removeFromWireFile(target subscriberTarget, busName string) error {
	injectPath := maker.ActiveAppWireFile("inject_subscribers_app.go", "./app/wire/inject_event_subscribers.go", "./wire/inject_subscribers_app.go", "./wire/inject_event_subscribers.go")

	moduleName, err := getGoModuleName()
	if err != nil {
		return err
	}

	relPath := strings.TrimPrefix(filepath.ToSlash(target.outputDir), "./")
	importPath := fmt.Sprintf("%s/%s", moduleName, relPath)
	lines, text, err := readGeneratorGoFile(injectPath)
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

	original := append([]string{}, lines...)
	var removed bool
	lines, removedConstructor := removeExactLine(lines, constructorLine)
	lines, removedParam := removeExactLine(lines, paramLine)
	lines, removedBlock := removeExactBlock(lines, subscriptionLines)
	removed = removedConstructor || removedParam || removedBlock
	lines = removeGoImportIfUnused(lines, importPath, packageRef+".")
	lines = removeGoImportIfUnused(lines, "fmt", "fmt.")
	lines = removeGoImportIfUnused(lines, "context", "context.")

	changed, err := writeGeneratorGoLinesIfChanged(injectPath, original, lines, c.DryRun)
	if err != nil {
		return err
	}
	if removed {
		if c.DryRun {
			console.Infof("Would remove %s subscriber wiring from %s", paramName, injectPath)
		} else {
			console.Successf("Removed %s subscriber wiring from %s", paramName, injectPath)
		}
	} else if !changed {
		console.Infof("No matching subscriber wiring found in %s", injectPath)
	}
	return nil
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

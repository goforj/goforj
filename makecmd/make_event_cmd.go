package makecmd

import (
	"bytes"
	_ "embed"
	"fmt"
	"path/filepath"
	"strings"
	"text/template"

	"goforj.dev/console"
	"goforj.dev/str/v3"

	"goforj.dev/makecmd/internal/maker"
)

// EventCmd creates a typed event.
type EventCmd struct {
	Name          string `arg:"" help:"Name of the event (e.g. UserRegistered)"`
	OutputDir     string `short:"d" help:"Directory to write the event file to. Grouped names default to their owning package path." default:"./internal/events"`
	Remove        bool   `help:"Remove the generated event file instead of creating it."`
	DryRun        bool   `name:"dry-run" help:"Preview creation or removal without writing files."`
	Diff          bool   `help:"Preview creation with source changes without writing files."`
	Open          bool   `short:"o" help:"Open the generated event in your editor."`
	NoOpen        bool   `name:"no-open" help:"Do not open the generated event, even when FORJ_MAKE_OPEN would."`
	MakeOpen      string `name:"make-open" env:"FORJ_MAKE_OPEN" default:"never" hidden:""`
	EditorCommand string `name:"editor" env:"FORJ_EDITOR" hidden:""`
}

// defaultEventOutputDir is the fallback package for ungrouped events.
const defaultEventOutputDir = "./internal/events"

// NewEventCmd creates a new EventCmd.
func NewEventCmd() *EventCmd {
	return &EventCmd{}
}

// Signature defines CLI metadata for this command.
func (*EventCmd) Signature() string {
	return `name:"make:event" help:"Create a new event" goforj:"preboot"`
}

// Run executes the event generator.
func (c *EventCmd) Run() error {
	var plan makerPlan
	if c.Diff && c.Remove {
		return fmt.Errorf("--diff is only supported for creation")
	}
	target := c.target()
	if c.Remove {
		return maker.RemoveGeneratedFile(target.outputPath, c.DryRun)
	}
	if err := maker.ValidateGeneratedFileOpenFlags(c.Open, c.NoOpen); err != nil {
		return err
	}

	if err := maker.ValidateBehaviorDestination(filepath.Dir(target.outputPath)); err != nil {
		return err
	}

	var buf bytes.Buffer
	tmpl := template.Must(template.New("event").Parse(string(eventTmpl)))
	if err := tmpl.Execute(&buf, map[string]string{
		"PackageName": generatedPackageName(c.OutputDir, "events"),
		"StructName":  target.structName,
		"TopicName":   target.topicName,
	}); err != nil {
		return err
	}

	created, err := plan.createSource("Event", target.outputPath, buf.Bytes())
	if err != nil {
		return err
	}
	if c.DryRun || c.Diff {
		return plan.preview("Event · "+c.Name, c.Diff)
	}
	if err := plan.apply(); err != nil {
		return err
	}
	if created {
		printMakerResult("Created", "Event "+target.structName, makerDetail("File", target.outputPath), makerDetail("Topic", target.topicName))
	} else {
		console.Infof("Event already current in %s", target.outputPath)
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

type eventTarget struct {
	outputPath string
	structName string
	topicName  string
}

// target resolves file placement and the event's stable operator-facing topic.
func (c *EventCmd) target() eventTarget {
	rawName := str.Of(c.Name).TrimSpace().String()
	structBase := rawName
	parts := str.Of(rawName).Split(":")
	if len(parts) > 1 {
		action := str.Of(parts[len(parts)-1]).TrimSpace().String()
		if action != "" && isDefaultEventOutputDir(c.OutputDir) {
			if packageParts := maker.GeneratedPackagePathParts(parts[:len(parts)-1]); len(packageParts) > 0 {
				c.OutputDir = filepath.Join(append([]string{".", "internal"}, packageParts...)...)
			}
		}
		structBase = action
	}

	structName := ensureEventSuffix(str.Of(structBase).Pascal().String())
	fileName := str.Of(structName).Snake().String() + ".go"
	outputPath := filepath.Join(c.OutputDir, fileName)

	return eventTarget{
		outputPath: outputPath,
		structName: structName,
		topicName:  generatedEventTopic(rawName, structName),
	}
}

// generatedEventTopic converts grouped generator names into dotted event topics.
func generatedEventTopic(rawName string, structName string) string {
	parts := str.Of(rawName).TrimSpace().Split(":")
	if len(parts) < 2 {
		return str.Of(structName).TrimSuffix("Event").ToLower().String()
	}

	names := make([]string, 0, len(parts))
	for _, part := range parts {
		name := str.Of(part).TrimSpace().Kebab().ToLower().String()
		if name != "" {
			names = append(names, name)
		}
	}
	if len(names) < 2 {
		return str.Of(structName).TrimSuffix("Event").ToLower().String()
	}
	return strings.Join(names, ".")
}

// ensureEventSuffix appends Event when name does not already use that suffix.
func ensureEventSuffix(name string) string {
	clean := str.Of(name).TrimSpace()
	if clean.IsBlank() {
		return "ExampleEvent"
	}
	if clean.HasSuffix("Event") {
		return clean.String()
	}
	return clean.String() + "Event"
}

// isDefaultEventOutputDir reports whether the user left the event output at its default.
func isDefaultEventOutputDir(outputDir string) bool {
	return filepath.Clean(outputDir) == filepath.Clean(defaultEventOutputDir)
}

// eventTmpl contains the generated event implementation template.
//
//go:embed event.tmpl
var eventTmpl []byte

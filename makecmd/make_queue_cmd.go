package makecmd

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"goforj.dev/command"
	"goforj.dev/console"
	"goforj.dev/makecmd/internal/maker"
	"goforj.dev/str/v3"
)

const (
	// defaultQueueEnvFile is the local env file updated by make:queue.
	defaultQueueEnvFile = ".env"
	// queueEnvSectionHeader is the env section where queue config belongs.
	queueEnvSectionHeader = "# Queue"
	// queueNamedInsertAfter is the comment that anchors named queue config.
	queueNamedInsertAfter = "# Named queues can prioritize work by allocating workers:"
)

// QueueCmd configures a named queue in the App env file.
type QueueCmd struct {
	Name        string
	Workers     int
	BackendName string
	EnvFile     string
	Remove      bool
	DryRun      bool
	Diff        bool
}

// NewQueueCmd creates the make:queue generator command.
func NewQueueCmd() *QueueCmd {
	return &QueueCmd{}
}

// Signature defines CLI metadata for this command.
func (c *QueueCmd) Signature(spec *command.Command) {
	spec.Define("make:queue", "Create a named queue")
	spec.Description(c.Help())
	spec.Arg(&c.Name).Optional().Help("Queue resource name (e.g. emails)")
	spec.Flag(&c.Workers).Help("Worker allocation for this queue")
	spec.Flag(&c.BackendName).Name("name").Help("Backend queue name. Defaults to the queue resource name.")
	spec.Flag(&c.EnvFile).Help("Env file to update").Default(".env")
	spec.Flag(&c.Remove).Help("Remove this queue's env keys instead of configuring them.")
	spec.Flag(&c.DryRun).Help("Preview creation or removal without writing files.")
	spec.Flag(&c.Diff).Help("Preview the proposed queue assignments without printing other env values.")
}

// Preboot marks a command that can run before services are wired.
func (*QueueCmd) Preboot() {}

// Help defines extended CLI help for this command.
func (*QueueCmd) Help() string {
	return maker.CommandExamples(
		maker.CommandExample("make:queue", "emails", "--workers", "6"),
		maker.CommandExample("make:queue", "reports", "--workers", "2", "--name", "production-report-jobs"),
	)
}

// Run configures the queue env keys.
func (c *QueueCmd) Run() error {
	if c.Diff && c.Remove {
		return fmt.Errorf("--diff is only supported for creation")
	}
	if c.Remove {
		return c.remove()
	}

	maker := queueResourceMaker(c.envFile())
	input := ResourceInput{
		"name":    c.Name,
		"backend": c.BackendName,
	}
	if c.Workers > 0 {
		input["workers"] = strconv.Itoa(c.Workers)
	}
	if c.DryRun || c.Diff {
		values, err := maker.resolveValues(input)
		if err != nil {
			return err
		}
		_, changes, err := planEnvSection(maker.Env.File, maker.Env.Section, maker.Env.InsertAfter, maker.BuildWrites(values))
		if err != nil {
			return err
		}
		// Never print the surrounding environment or previous values, even for a diff.
		console.Println(console.RenderSection("Preview · Queue · " + values["name"]))
		if allEnvChangesSkipped(changes) {
			console.Println("  Already current · No files written")
			return nil
		}
		console.Printf("  %s\n", maker.Env.File)
		for _, change := range changes {
			if change.Status == envChangeSkipped {
				continue
			}
			marker := "+"
			if change.Status == envChangeUpdated {
				marker = "~"
			}
			value := ""
			if c.Diff {
				value = "=" + change.Value
			}
			console.Printf("  %s %s%s\n", marker, change.Key, value)
		}
		console.Println("\n  No files written")
		return nil
	}
	result, err := maker.Run(input)
	if err != nil {
		return err
	}
	c.printResult(result)
	return nil
}

// remove deletes the generated artifact and its conventional registration when requested.
func (c *QueueCmd) remove() error {
	if err := validateQueueResourceName(c.Name); err != nil {
		return err
	}

	envFile := c.envFile()
	before, err := inspectFile(envFile)
	if err != nil {
		return err
	}
	if !before.exists {
		console.Infof("No env file found: %s", envFile)
		return nil
	}
	resourceKey := queueResourceEnvKey(c.Name)
	keys := []string{
		fmt.Sprintf("QUEUE_%s_NAME", resourceKey),
		fmt.Sprintf("QUEUE_%s_WORKERS", resourceKey),
	}
	lines := strings.Split(string(before.data), "\n")
	updated := make([]string, 0, len(lines))
	removed := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		removeLine := false
		for _, key := range keys {
			if strings.HasPrefix(trimmed, key+"=") {
				removeLine = true
				break
			}
		}
		if removeLine {
			removed = true
			continue
		}
		updated = append(updated, line)
	}

	if !removed {
		console.Infof("No queue env keys found for %s in %s", c.Name, envFile)
		return nil
	}
	if c.DryRun {
		console.Infof("Would remove queue %s env keys from %s", c.Name, envFile)
		return nil
	}
	after := before
	after.data = []byte(strings.Join(updated, "\n"))
	if err := replaceState(envFile, before, after); err != nil {
		return err
	}
	printQueueResult("Removed", c.Name, envFile, nil)
	return nil
}

// envFile returns the env file selected for this command.
func (c *QueueCmd) envFile() string {
	if clean := strings.TrimSpace(c.EnvFile); clean != "" {
		return clean
	}
	return defaultQueueEnvFile
}

// printResult emits persistent console output for the queue configuration.
func (c *QueueCmd) printResult(result ResourceMakerResult) {
	queueName := result.Values["name"]
	if allEnvChangesSkipped(result.Changes) {
		console.Infof("Queue %s already configured", queueName)
		return
	}
	var details []console.KeyValue
	for _, change := range result.Changes {
		if change.Status != envChangeSkipped {
			details = append(details, makerDetail(change.Key, change.Value))
		}
	}
	printQueueResult("Configured", queueName, c.envFile(), details)
}

// printQueueResult recommends regeneration only for the environment the generator reads.
func printQueueResult(action, name, path string, changes []console.KeyValue) {
	details := append([]console.KeyValue{makerDetail("File", path)}, changes...)
	if filepath.Clean(path) == defaultQueueEnvFile {
		details = append(details, makerDetail("Next", console.Colorize(console.ColorCyan, "forj generate")+" to refresh accessors and env contracts"))
	}
	printMakerResult(action, "Queue "+name, details...)
}

// queueResourceMaker builds the reusable resource maker spec for named queues.
func queueResourceMaker(envFile string) ResourceMaker {
	return ResourceMaker{
		CommandName: "make:queue",
		Kind:        "queue",
		Fields: []ResourceField{
			{
				Name:        "name",
				Label:       "queue name",
				Prompt:      "Resource name",
				Description: "App-facing queue identifier used by code and env keys. Example: emails.",
				Required:    true,
				Validate:    validateQueueResourceName,
			},
			{
				Name:        "workers",
				Label:       "workers",
				Prompt:      "Workers",
				Description: "Number of workers allocated to this queue.",
				Required:    true,
				Validate:    validateQueueWorkers,
			},
			{
				Name:                  "backend",
				Label:                 "backend queue name",
				Prompt:                "Backend queue name",
				Description:           "Backend queue name. Defaults to the resource name.",
				PromptWhenInteractive: true,
				Default: func(values ResourceValues) string {
					return values["name"]
				},
				Validate: validateQueueBackendName,
			},
		},
		Env: ResourceEnv{
			File:        envFile,
			Section:     queueEnvSectionHeader,
			InsertAfter: queueNamedInsertAfter,
		},
		Examples: []string{
			maker.CommandExample("make:queue", "emails", "--workers", "6"),
		},
		BuildWrites: queueEnvWrites,
	}
}

// queueEnvWrites builds the env writes for a named queue.
func queueEnvWrites(values ResourceValues) []EnvWrite {
	resourceKey := queueResourceEnvKey(values["name"])
	return []EnvWrite{
		{Key: fmt.Sprintf("QUEUE_%s_NAME", resourceKey), Value: values["backend"]},
		{Key: fmt.Sprintf("QUEUE_%s_WORKERS", resourceKey), Value: values["workers"]},
	}
}

// queueResourceEnvKey normalizes a queue resource name for env key construction.
func queueResourceEnvKey(name string) string {
	return str.Of(name).TrimSpace().Snake().ToUpper().String()
}

// validateQueueResourceName validates the App-facing queue resource name.
func validateQueueResourceName(value string) error {
	if str.Of(value).TrimSpace().IsBlank() {
		return fmt.Errorf("queue name is required")
	}
	if queueResourceEnvKey(value) == "" {
		return fmt.Errorf("queue name must contain letters or numbers")
	}
	return nil
}

// validateQueueBackendName validates the backend queue name.
func validateQueueBackendName(value string) error {
	if str.Of(value).TrimSpace().IsBlank() {
		return fmt.Errorf("backend queue name is required")
	}
	return nil
}

// validateQueueWorkers validates the queue worker allocation.
func validateQueueWorkers(value string) error {
	workers, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil {
		return fmt.Errorf("workers must be a number")
	}
	if workers <= 0 {
		return fmt.Errorf("workers must be greater than 0")
	}
	return nil
}

// allEnvChangesSkipped reports whether every env write was already configured.
func allEnvChangesSkipped(changes []EnvChange) bool {
	if len(changes) == 0 {
		return false
	}
	for _, change := range changes {
		if change.Status != envChangeSkipped {
			return false
		}
	}
	return true
}

package help

import (
	"bytes"
	"strings"

	"goforj.dev/command"
	"goforj.dev/str/v3"
)

// Preview renders one of the real help formatters against an example command tree.
func Preview(format string) string {
	format = str.Of(format).TrimSpace().ToLower().String()
	ctx := previewModel(format)
	var out bytes.Buffer
	switch format {
	case formatGuided:
		renderGuidedFormatter(&out, ctx)
	case formatExternalCLI:
		renderExternalCLIFormatter(&out, ctx)
	default:
		renderFrameworkFormatter(&out, ctx)
	}
	return strings.TrimRight(out.String(), "\n")
}

// previewModel describes the sample commands without running application code.
func previewModel(format string) *command.Help {
	h := &command.Help{
		Name:        "tasks",
		Summary:     "Track project tasks from the terminal",
		Description: "Examples:\n  tasks add \"Review PR\" --tag code\n  tasks list --all\n  tasks done 42",
		Commands: []command.Help{
			{
				Name: "add", Summary: "Add a task", Group: "tasks",
				Description: "Examples:\n  tasks add \"Review PR\"\n  tasks add \"Ship release notes\" --due tomorrow --tag docs",
				Args:        []command.Input{{Name: "title", Required: true, Help: "Task title"}},
				Flags: []command.Input{
					{Name: "due", Help: "Due date"},
					{Name: "tag", Short: 't', Help: "Task tag"},
				},
			},
			{
				Name: "list", Summary: "List open tasks", Group: "tasks",
				Flags: []command.Input{{Name: "all", Short: 'a', Help: "Include completed tasks"}},
			},
			{
				Name: "done", Summary: "Mark a task complete", Group: "tasks",
				Args: []command.Input{{Name: "id", Required: true, Help: "Task ID"}},
			},
		},
	}
	if format == formatFramework || format == "" {
		h = &command.Help{Name: "app", Summary: "Application command surface", Commands: []command.Help{
			{Name: "about", Summary: "Show app environment and services"},
			{Name: "make:command", Summary: "Create a new CLI command"},
			{Name: "make:migration", Summary: "Create a new migration"},
			{Name: "cache:shell", Summary: "Open a configured cache shell"},
			{Name: "db:shell", Summary: "Open a configured database shell"},
			{Name: "migrate", Summary: "Run database migrations"},
		}}
	}
	h.Path = h.Name
	for i := range h.Commands {
		h.Commands[i].Path = h.Name + " " + h.Commands[i].Name
	}
	return h
}

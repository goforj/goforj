package forj

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"goforj.dev/console"
	"goforj.dev/internal/devservices"
	"goforj.dev/internal/devwatch"
	"goforj.dev/project"
)

// devOptionalServices owns the Compose process until it exits or dev shuts down.
type devOptionalServices struct {
	cancel   context.CancelFunc
	done     chan struct{}
	failures chan error
}

// run starts the required profiles first so two Compose processes cannot race to create the network.
func (s *devOptionalServices) run(ctx context.Context, components project.Components, tasks []project.DevTask, out io.Writer, progress *devStartupProgress) error {
	if s == nil || len(tasks) != 1 || !isGeneratedDockerComposeUpTask(tasks[0]) || !components.Docker {
		return runDevTasks(tasks, progress)
	}
	required, optional := devComposeGroups(components)
	if optional == "" {
		return runDevTasks(tasks, progress)
	}
	// Track ownership before the first container starts, including interrupts during database startup.
	ctx, s.cancel = context.WithCancel(ctx)
	task := tasks[0]
	block := newDevTaskOutputBlock(task.Name, out, console.Default().StderrWriter(), nil)
	block.successNote = optionalComposeMessage(optional)
	if required != "" {
		foreground := task
		foreground.Cmd = "COMPOSE_PROFILES=" + shellSingleQuote(required) + " " + task.Cmd
		if err := runDevSetupTask(foreground, block, progress); err != nil {
			return err
		}
	} else if _, err := block.finish(true, 0); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	s.done = make(chan struct{})
	s.failures = make(chan error, 1)
	tail := newDevTaskOutputTail(40)
	command := devwatch.Command{
		Args: strings.Fields(task.Cmd), Env: map[string]string{"COMPOSE_PROFILES": optional},
		Stdout: tail, Stderr: tail,
	}
	go func() {
		defer close(s.done)
		supervisor := devwatch.NewSupervisor(devwatch.SupervisorOptions{StopTimeout: time.Second})
		defer supervisor.Close()
		if _, err := supervisor.Run(ctx, "Optional Docker services", command); err != nil && ctx.Err() == nil {
			s.failures <- devComposeFailure(err.Error(), tail.String())
		}
	}()
	return nil
}

// optionalComposeMessage counts each service once even when multiple active profiles select it.
func optionalComposeMessage(profiles string) string {
	services, _ := composeServiceProfiles("docker-compose.yml")
	count := 0
	for _, selected := range services {
		if selected == nil {
			continue
		}
		for _, profile := range *selected {
			if exactCSVToken(profiles, profile) {
				count++
				break
			}
		}
	}
	label := "Services"
	if count == 1 {
		label = "1 service"
	} else if count > 1 {
		label = fmt.Sprintf("%d services", count)
	}
	return console.Colorize(console.ColorCyan, "↗") + " " + console.Colorize(console.ColorBoldWhite, label) + " " + console.Colorize(console.ColorGray, "starting in the background")
}

// stop joins startup before Compose stop can race it on an immediate restart.
func (s *devOptionalServices) stop() {
	if s.cancel != nil {
		s.cancel()
		if s.done != nil {
			<-s.done
		}
		s.cancel = nil
	}
}

// devComposeGroups leaves custom Compose models and ambiguous profile selections intact.
func devComposeGroups(components project.Components) (string, string) {
	profiles, _, reliable := composeEnvironmentValue("COMPOSE_PROFILES")
	if !reliable || !composeUsesGeneratedDefaultFiles() {
		return "", ""
	}
	var required, optional []string
	for _, profile := range strings.Split(profiles, ",") {
		profile = strings.TrimSpace(profile)
		switch profile {
		case "grafana", "victoriametrics", "mailpit":
			optional = append(optional, profile)
		default:
			// Compose rejects a standalone group if none of its profiles selects a service.
			database := profile == "mysql" && components.DatabaseMySQL ||
				profile == "postgres" && components.DatabasePostgres
			if _, known := devservices.DefinitionByProfile(profile); !known && !database {
				return "", ""
			}
			required = append(required, profile)
		}
	}
	if len(optional) == 0 {
		return "", ""
	}
	if remove, _, reliable := composeEnvironmentValue("COMPOSE_REMOVE_ORPHANS"); !reliable || composeEnvironmentFlagEnabled(remove) {
		return "", ""
	}
	for _, path := range []string{"docker-compose.override.yml", "docker-compose.override.yaml", "compose.override.yml", "compose.override.yaml"} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			return "", ""
		}
	}
	// An owner can add dependencies or unprofiled services even under the stock service names.
	source, err := os.ReadFile("docker-compose.yml")
	if err != nil || len(source) == 0 || !bytes.Equal(source, generatedDevCompose(components)) {
		return "", ""
	}
	return strings.Join(required, ","), strings.Join(optional, ",")
}

// generatedDevCompose uses the renderer's catalog so template changes cannot silently bypass a custom dependency.
func generatedDevCompose(components project.Components) []byte {
	const path = "docker-compose.yml.tmpl"
	source, err := templatesFS.ReadFile(path)
	if err != nil {
		return nil
	}
	tmpl, err := parseProjectTemplate(path, source)
	if err != nil {
		return nil
	}
	var buf bytes.Buffer
	data := struct{ Components, Resources project.Components }{components, components}
	if err := tmpl.Execute(&buf, data); err != nil {
		return nil
	}
	return buf.Bytes()
}

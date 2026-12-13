package forj

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"goforj.dev/console"
	"goforj.dev/internal/devservices"
	"goforj.dev/internal/devwatch"
	"goforj.dev/project"
)

// devBackgroundServices owns the Compose process until it exits or dev shuts down.
type devBackgroundServices struct {
	cancel   context.CancelFunc
	done     chan struct{}
	profiles string
	err      error // Read only after done closes.
}

// run lets the build overlap Compose when all required services have readiness checks.
// Unprobed services retain foreground startup and create the network before the background group.
func (s *devBackgroundServices) run(ctx context.Context, config *project.Config, tasks []project.DevTask, out io.Writer, progress *devStartupProgress) error {
	if s == nil || len(tasks) != 1 || !isGeneratedDockerComposeUpTask(tasks[0]) || !config.Render.Components.Docker {
		return runDevTasks(tasks, progress)
	}
	required, background := devComposeGroups(ctx, config)
	if err := ctx.Err(); err != nil {
		return err
	}
	if background == "" {
		return runDevTasks(tasks, progress)
	}
	// Track ownership before the first container starts, including interrupts during database startup.
	ctx, s.cancel = context.WithCancel(ctx)
	task := tasks[0]
	block := newDevTaskOutputBlock(task.Name, out, console.Default().StderrWriter(), nil)
	block.successNote = backgroundComposeMessage(background)
	if required != "" {
		foreground := task
		foreground.Cmd = "COMPOSE_PROFILES=" + shellSingleQuote(required) + " " + task.Cmd
		if err := runDevSetupTask(foreground, block, progress); err != nil {
			return err
		}
		progress = nil // The foreground task already recorded this Compose phase.
	} else if _, err := block.finish(true, 0); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	s.done = make(chan struct{})
	s.profiles = background
	tail := newDevTaskOutputTail(40)
	command := devwatch.Command{
		Args: strings.Fields(task.Cmd), Env: map[string]string{"COMPOSE_PROFILES": background},
		Stdout: tail, Stderr: tail,
	}
	finish := progress.phase("task", task.Name)
	go func() {
		defer close(s.done)
		supervisor := devwatch.NewSupervisor(devwatch.SupervisorOptions{StopTimeout: time.Second})
		defer supervisor.Close()
		_, err := supervisor.Run(ctx, "Docker Compose", command)
		finish(err == nil && ctx.Err() == nil)
		if err != nil && ctx.Err() == nil {
			s.err = devComposeFailure(err.Error(), tail.String())
		}
	}()
	return nil
}

// waitForDatabase avoids exec against a container Compose hasn't created yet.
// The normal authenticated probe takes over as soon as the container runs.
func (s *devBackgroundServices) waitForDatabase(ctx context.Context, driver string) error {
	if !exactCSVToken(s.profiles, driver) {
		return nil
	}
	// Keep image pulls outside the database connection timeout.
	retry := 100 * time.Millisecond
	for {
		var failure error
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-s.done:
			if s.err == nil {
				return nil
			}
			// An unrelated service may have failed after the database started.
			failure = s.err
		default:
		}
		running, ok := runningDevServices(ctx, driver)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if ok && running {
			return nil
		}
		if failure != nil {
			return failure
		}
		// Older Compose frontends may lack status filtering. Fall back to awaiting up.
		if !ok {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-s.done:
				continue // Recheck the database after a failed up.
			}
		}
		timer := time.NewTimer(retry)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-s.done:
			timer.Stop()
		case <-timer.C:
			retry = min(2*retry, devDatabaseMaxRetry)
		}
	}
}

// runningDevServices distinguishes an empty selection from a failed Docker query.
func runningDevServices(ctx context.Context, services ...string) (running, ok bool) {
	args := append([]string{"ps", "--status", "running", "-q"}, services...)
	// Bound only the status query, including the Docker CLI's Compose plugin.
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	supervisor := devwatch.NewSupervisor(devwatch.SupervisorOptions{StopTimeout: 100 * time.Millisecond})
	defer supervisor.Close()
	var output strings.Builder
	_, err := supervisor.Run(ctx, "Docker Compose status", devwatch.Command{
		Args: devComposeCommand(args...).Args(), Stdout: &output, Stderr: io.Discard,
	})
	if err != nil {
		return false, false
	}
	return strings.TrimSpace(output.String()) != "", true
}

// backgroundComposeMessage counts each service once even when multiple active profiles select it.
func backgroundComposeMessage(profiles string) string {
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
func (s *devBackgroundServices) stop() {
	if s.cancel != nil {
		s.cancel()
		if s.done != nil {
			<-s.done
		}
		s.cancel = nil
	}
}

// devComposeGroups leaves custom Compose models and ambiguous profile selections intact.
func devComposeGroups(ctx context.Context, config *project.Config) (string, string) {
	components := config.Render.Components
	profiles, _, reliable := composeEnvironmentValue("COMPOSE_PROFILES")
	if !reliable || !composeUsesGeneratedDefaultFiles() {
		return "", ""
	}
	var required, optional []string
	probed := true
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
			if !database {
				probed = false
			}
			required = append(required, profile)
		}
	}
	if probed && len(required) > 0 {
		databases, err := devDatabasesForApps(config, activeDevAppsForConfig(config))
		if err != nil {
			return "", ""
		}
		for _, profile := range required {
			if !slices.ContainsFunc(databases, func(db devDatabase) bool { return db.Driver == profile }) {
				probed = false
				break
			}
		}
	}
	if !probed && len(optional) == 0 {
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
	if probed && len(required) > 0 {
		// An already running database may be replaced by up. Never provision the old container.
		running, ok := runningDevServices(ctx, required...)
		probed = ok && !running
	}
	if probed {
		return "", profiles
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

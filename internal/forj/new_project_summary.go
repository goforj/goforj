package forj

import (
	"fmt"
	"os"
	"strings"

	"goforj.dev/console"
	"goforj.dev/internal/clioutput"
)

// atlasSessionHint keeps the restart advice next to Atlas instead of repeating it for every updated file.
func atlasSessionHint(changed bool) string {
	if !changed {
		return ""
	}
	return console.Style(" · Start a new agent session", console.ColorGray)
}

// hasDevWatches mirrors the dev command's startup check before suggesting a long-running process.
func (p *ProjectRenderer) hasDevWatches() bool {
	return len(p.config.Dev.Apps) > 0 || len(p.config.Dev.Watches) > 0
}

// creationSummary keeps the first runnable command and project-specific setup in the terminal after the loader exits.
func (p *ProjectRenderer) creationSummary(atlas string) string {
	c := p.config.Render.Components
	total := p.stats.counts()
	// Match the completed steps in the wizard. A second status label would repeat "created".
	mark := console.DefaultMarks().Success
	if !console.SupportsUnicode() {
		mark = console.ASCIIMarks().Success
	}
	heading := " " + console.Colorize(console.ColorGreen, mark) + " " + console.Style(p.config.ProjectName+" created", console.StyleBold)
	emphasis := func(text string) string { return console.Style(text, console.StyleBold) }
	counts := fmt.Sprintf("%d files", total.created)
	if total.skipped > 0 {
		counts += fmt.Sprintf(" · %d existing files preserved", total.skipped)
	}
	lines := []string{heading + "   " + console.Style(counts, console.ColorGray)}
	if atlas != "Skip" {
		lines = append(lines, "   Atlas · "+atlas)
	}
	lines = append(lines, "", "   Review .env, .env.host and .env.local before starting.")
	if c.HasDatabase() {
		lines = append(lines, "   Check the initial migrations in migrations/.")
	}
	lines = append(lines, "")
	if cwd, err := os.Getwd(); err != nil || cwd != p.workspace.root {
		lines = append(lines, "   "+emphasis("cd "+clioutput.ShellQuote(p.workspace.root)))
	}
	if p.hasDevWatches() {
		lines = append(lines, "   "+emphasis("forj dev"))
	} else {
		lines = append(lines, "   "+emphasis("go run ./cmd/app --help"))
	}
	if steps := p.frontendSteps(); len(steps) > 0 {
		lines = append(lines, "")
		for _, step := range steps {
			lines = append(lines, "   "+step)
		}
	}
	for _, task := range p.config.Dev.Pre {
		if task.Cmd == "docker-compose up -d" {
			if p.hasDevWatches() {
				lines = append(lines, "", "   "+console.Style("forj dev starts local services. Run forj up to start only those services.", console.ColorGray))
			} else {
				lines = append(lines, "", "   Start local services with "+emphasis("forj up"))
			}
			break
		}
	}
	if newProjectDevelopmentToolsSummary(c) != "" {
		lines = append(lines, "")
		if c.Mail && c.Docker {
			lines = append(lines, "   Mailpit           "+emphasis("http://localhost:8025"))
		}
		if c.Observability && c.Docker {
			lines = append(lines, "   VictoriaMetrics   "+emphasis("http://localhost:8428"))
		}
		if c.Grafana && c.Docker {
			lines = append(lines, "   Grafana           "+emphasis("http://localhost:13001")+"   admin / admin")
		}
	}
	if p.projectRenderComponents().HasRuntime() {
		lines = append(lines, "", "   Preview production with "+emphasis("forj deploy --dry-run"))
	}
	return strings.Join(lines, "\n")
}

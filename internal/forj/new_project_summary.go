package forj

import (
	"fmt"
	"os"
	"strings"

	"goforj.dev/console"
)

// hasDevWatches mirrors the dev command's startup check before suggesting a long-running process.
func (p *ProjectRenderer) hasDevWatches() bool {
	return len(p.config.Dev.Apps) > 0 || len(p.config.Dev.Watches) > 0
}

// creationSummary keeps the first runnable command and project-specific setup in the terminal after the loader exits.
func (p *ProjectRenderer) creationSummary(atlas string) string {
	c := p.config.Render.Components
	total := p.stats.counts()
	heading := fmt.Sprintf("%s %s created", console.SuccessMark(), p.config.ProjectName)
	counts := fmt.Sprintf("%d files", total.created)
	if total.skipped > 0 {
		counts += fmt.Sprintf(" · %d existing files preserved", total.skipped)
	}
	lines := []string{" " + titleStyle.Render(heading) + "   " + helpStyle.Render(counts)}
	if atlas != "Skip" {
		lines = append(lines, "   Atlas · "+atlas)
	}
	lines = append(lines, "", "   Review .env, .env.host and .env.local before starting.")
	if c.HasDatabase() {
		lines = append(lines, "   Check the initial migrations in migrations/.")
	}
	lines = append(lines, "")
	if cwd, err := os.Getwd(); err != nil || cwd != p.workspace.root {
		lines = append(lines, "   "+commandStyle.Render("cd "+shellSingleQuote(p.workspace.root)))
	}
	if p.hasDevWatches() {
		lines = append(lines, "   "+commandStyle.Render("forj dev"))
	} else {
		lines = append(lines, "   "+commandStyle.Render("go run ./cmd/app --help"))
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
				lines = append(lines, "", "   "+helpStyle.Render("forj dev starts local services with docker-compose up -d."))
			} else {
				lines = append(lines, "", "   Start local services with "+commandStyle.Render(task.Cmd))
			}
			break
		}
	}
	if newProjectDevelopmentToolsSummary(c) != "" {
		lines = append(lines, "")
		if c.Mail && c.Docker {
			lines = append(lines, "   Mailpit           "+commandStyle.Render("http://localhost:8025"))
		}
		if c.Observability && c.Docker {
			lines = append(lines, "   VictoriaMetrics   "+commandStyle.Render("http://localhost:8428"))
		}
		if c.Grafana && c.Docker {
			lines = append(lines, "   Grafana           "+commandStyle.Render("http://localhost:13001")+"   admin / admin")
		}
	}
	return strings.Join(lines, "\n")
}

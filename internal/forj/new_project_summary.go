package forj

import (
	"fmt"
	"os"
	"strings"

	"goforj.dev/console"
)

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
	for _, step := range p.frontendSteps() {
		lines = append(lines, "   "+step)
	}
	lines = append(lines, "")
	if cwd, err := os.Getwd(); err != nil || cwd != p.workspace.root {
		lines = append(lines, "   "+commandStyle.Render("cd "+shellSingleQuote(p.workspace.root)))
	}
	lines = append(lines, "   "+commandStyle.Render("forj dev"))
	for _, task := range p.config.Dev.Pre {
		if task.Cmd == "docker-compose up -d" {
			lines = append(lines, "", "   "+helpStyle.Render("forj dev starts local services with docker-compose up -d."))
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

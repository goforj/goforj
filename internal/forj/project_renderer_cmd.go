package forj

import (
	"fmt"

	"goforj.dev/command"
	"goforj.dev/console"
	"goforj.dev/internal/logger"
)

// RenderCmd is the command used to run the scaffolder.
type RenderCmd struct {
	logger   *logger.AppLogger
	renderer *ProjectRenderer

	Components     []string
	Only           string
	Verbose        bool
	Timings        bool
	Plan           bool
	JSON           bool
	FromRenderer   string
	TargetRenderer string
	Snapshot       bool
}

// Define declares the command-line contract used for registration.
func (c *RenderCmd) Define(cmd *command.Command) {
	cmd.Name("render").Summary("Run the project renderer")
	cmd.Hidden()
	cmd.Flag(&c.Components).Help("Components to render")
	cmd.Flag(&c.Only).Help("Render OpenAPI handlers (openapi), or inspect framework upgrades with --plan")
	cmd.Flag(&c.Verbose).Short('v').Help("Show detailed project rendering counts")
	cmd.Flag(&c.Timings).Help("Print render phase timings")
	cmd.Flag(&c.Plan).Help("Inspect a framework upgrade without changing the project")
	cmd.Flag(&c.JSON).Help("Print the experimental framework upgrade plan as JSON")
	cmd.Flag(&c.FromRenderer).Help("Comparison renderer executable supporting the framework snapshot protocol")
	cmd.Flag(&c.TargetRenderer).Help("Target renderer executable; defaults to this binary")
	cmd.Flag(&c.Snapshot).Help("Emit the experimental framework renderer snapshot protocol").Hidden()
}

// NewCmd creates a new RenderCmd.
func NewCmd(logger *logger.AppLogger, renderer *ProjectRenderer) *RenderCmd {
	return &RenderCmd{
		logger:   logger,
		renderer: renderer,
	}
}

// Run executes the command.
func (c *RenderCmd) Run() error {
	inspection, err := c.frameworkInspectionRequested()
	if err != nil {
		return err
	}
	if inspection {
		return c.runFrameworkUpgradeInspectionStdout()
	}
	if c.Only != "" {
		if c.Only != "openapi" {
			return fmt.Errorf("unknown render surface %q; supported: openapi", c.Only)
		}
		if len(c.Components) != 0 {
			return fmt.Errorf("--only cannot be combined with --components")
		}
		if err := renderOpenAPI("."); err != nil {
			return err
		}
		c.logger.Info().Msg("OpenAPI files and route registration updated; run forj build to rebuild App binaries")
		return nil
	}

	c.renderer.SetTimings(c.Timings)
	defer c.renderer.SetTimings(false)

	i := ComponentRenderInput{verbose: c.Verbose}
	cmp := &i.components
	if len(c.Components) == 0 {
		c.logger.Debug().Msg("Using render configuration from .goforj.yml")
		i.renderAll = true
	} else {
		c.logger.Debug().Any("components", c.Components).Msg("Rendering specified components")
		for _, name := range c.Components {
			switch name {
			case "cli":
				cmp.CLI = true
			case "docker":
				cmp.Docker = true
			case "auth":
				cmp.Auth = true
			case "web_api":
				cmp.WebAPI = true
			case "web_ui":
				cmp.WebUI = true
			case "database":
				cmp.DatabaseMySQL = true
			case "database_mysql":
				cmp.DatabaseMySQL = true
			case "database_postgres":
				cmp.DatabasePostgres = true
			case "database_sqlite":
				cmp.DatabaseSQLite = true
			case "scheduler":
				cmp.Scheduler = true
			case "search":
				cmp.Search = true
			case "jobs":
				cmp.Jobs = true
			default:
				return fmt.Errorf("unknown component: %s", name)
			}
		}
	}

	if !console.IsInteractive() || runningInsideDevCommand() {
		return c.renderer.Render(i)
	}
	loader := console.NewLoader("Rendering project files")
	if err := loader.Start(); err != nil {
		// Another display already owns the line. Rendering can still proceed.
		return c.renderer.Render(i)
	}
	if err := c.renderer.renderWithLoader(i, loader); err != nil {
		return err
	}
	c.renderer.printOverallSummary(i.verbose)
	return nil
}

// renderWithLoader releases the active line before the caller prints results or diagnostics.
func (p *ProjectRenderer) renderWithLoader(input ComponentRenderInput, loader *console.Loader) error {
	defer loader.Stop()
	input.progress = loader.Update
	return p.Render(input)
}

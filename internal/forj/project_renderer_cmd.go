package forj

import (
	"fmt"

	"goforj.dev/internal/logger"
)

// RenderCmd is the command used to run the scaffolder.
type RenderCmd struct {
	logger   *logger.AppLogger
	renderer *ProjectRenderer

	Components     []string `help:"Components to render"`
	Only           string   `help:"Render OpenAPI handlers (openapi), or inspect framework upgrades with --plan"`
	Verbose        bool     `name:"verbose" short:"v" help:"Show detailed project rendering counts"`
	Timings        bool     `help:"Print render phase timings"`
	Plan           bool     `help:"Inspect a framework upgrade without changing the project"`
	JSON           bool     `help:"Print the experimental framework upgrade plan as JSON"`
	FromRenderer   string   `help:"Comparison renderer executable supporting the framework snapshot protocol"`
	TargetRenderer string   `help:"Target renderer executable; defaults to this binary"`
	Snapshot       bool     `help:"Emit the experimental framework renderer snapshot protocol" hidden:""`
}

// Signature returns the command-line contract used for registration.
func (*RenderCmd) Signature() string {
	return `name:"render" help:"Run the project renderer" hidden:""`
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

	err = c.renderer.Render(i)
	if err != nil {
		return err
	}
	return nil
}

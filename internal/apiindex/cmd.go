package apiindex

import (
	"fmt"
	"io"
	"os"
	"strings"

	"goforj.dev/command"
)

// defaultRunner captures the immediate-publication operation used by the standalone command.
type defaultRunner interface {
	// RunDefault defines the run default behavior required from implementations.
	RunDefault(options Options) (string, error)
}

// Cmd runs API indexing independently from the complete build pipeline.
type Cmd struct {
	runner defaultRunner
	// Strict fails when API indexing reports warnings or errors.
	Strict bool
	// Tags selects additional Go build tags for this indexing invocation.
	Tags   string
	stdout io.Writer
}

// NewCmd creates the standalone command around the API-index runner.
func NewCmd(runner *Runner) *Cmd {
	return &Cmd{runner: runner, stdout: os.Stdout}
}

// Define declares CLI metadata that keeps API indexing in the build command group.
func (c *Cmd) Define(cmd *command.Command) {
	cmd.Name("build:api-index")
	cmd.Summary("Build API index and OpenAPI artifacts")
	cmd.Group("build")
	cmd.Flag(&c.Strict).Help("Fail when API indexing reports warnings or errors")
	cmd.Flag(&c.Tags).Help("Select Go build tags as a comma-separated list")
}

// Run generates API artifacts for the active app without running the other build steps.
func (c *Cmd) Run() error {
	buildTags := parseBuildTags(c.Tags)
	if strings.TrimSpace(c.Tags) != "" && len(buildTags) == 0 {
		return fmt.Errorf("build:api-index --tags requires at least one non-empty tag")
	}
	status, err := c.runner.RunDefault(Options{Strict: c.Strict, BuildTags: buildTags})
	if err != nil {
		return fmt.Errorf("%s: %w", status, err)
	}
	_, err = fmt.Fprintln(c.stdout, status)
	return err
}

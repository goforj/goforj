package forj

import (
	"fmt"
	"strings"

	"goforj.dev/command"
	"goforj.dev/console"
	"goforj.dev/internal/envcontract"
	"goforj.dev/internal/envfile"
)

// EnvInitCmd creates a private local environment from the committed project contract.
type EnvInitCmd struct{}

// Define exposes local environment initialization as a source-aware framework command.
func (c *EnvInitCmd) Define(cmd *command.Command) {
	cmd.Name("env:init")
	cmd.Summary("Create .env with fresh local secrets")
}

// Run initializes the local environment without replacing an existing developer file.
func (*EnvInitCmd) Run() error {
	created, err := envcontract.Initialize(".")
	if err != nil {
		return err
	}
	if !created {
		console.Infof(".env already exists")
		return nil
	}
	console.Successf("Created .env with fresh local secrets")
	return nil
}

// EnvSetCmd stores one local value through a non-echoed terminal prompt.
type EnvSetCmd struct {
	Key        string
	readSecret func(string) (string, error)
}

// Define exposes local value entry without accepting secret material in argv.
func (c *EnvSetCmd) Define(cmd *command.Command) {
	cmd.Name("env:set")
	cmd.Summary("Set a private local environment value")
	cmd.Arg(&c.Key).Help("Environment key to set")
}

// NewEnvSetCmd creates the command with terminal-owned hidden input.
func NewEnvSetCmd() *EnvSetCmd {
	return &EnvSetCmd{readSecret: console.AskSecret}
}

// Run prompts without echo and updates only the private local environment.
func (c *EnvSetCmd) Run() error {
	key := strings.TrimSpace(c.Key)
	if !envfile.IsValidKey(key) {
		return fmt.Errorf("environment key %q must contain only letters, digits, and underscores and cannot start with a digit", key)
	}
	if c.readSecret == nil {
		c.readSecret = console.AskSecret
	}
	value, err := c.readSecret(fmt.Sprintf("Value for %s", key))
	if err != nil {
		return err
	}
	if err := envcontract.SetLocal(".", key, value); err != nil {
		return err
	}
	console.Successf("Updated %s in .env", key)
	return nil
}

// EnvCheckCmd verifies that committed example and testing contracts are synchronized.
type EnvCheckCmd struct{}

// Define exposes a read-only environment contract check suitable for CI.
func (c *EnvCheckCmd) Define(cmd *command.Command) {
	cmd.Name("env:check")
	cmd.Summary("Check committed environment contracts")
}

// Run reports success only when synchronization would produce no committed diff.
func (*EnvCheckCmd) Run() error {
	if err := envcontract.Check("."); err != nil {
		return err
	}
	console.Successf("Environment contracts are current")
	return nil
}

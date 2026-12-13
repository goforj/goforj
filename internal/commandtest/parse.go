// Package commandtest exercises real command binding without starting the selected service.
package commandtest

import (
	"context"

	"goforj.dev/command"
)

// Parse returns the selected name after validating and binding the arguments.
func Parse(ctx context.Context, args []string, commands ...command.Definition) (string, error) {
	app := command.New("forj")
	app.Add(commands...)
	var selected string
	app.Use(func(command.Handler) command.Handler {
		return func(_ context.Context, c *command.Command) error { selected = c.CanonicalName(); return nil }
	})
	err := app.Run(ctx, args)
	return selected, err
}

// Execute runs a registered command with its real handler.
func Execute(ctx context.Context, args []string, commands ...command.Definition) error {
	app := command.New("forj")
	app.Add(commands...)
	return app.Run(ctx, args)
}

//go:build wireinject
// +build wireinject

package wire

import (
	"github.com/goforj/wire"
	"goforj.dev/internal/forj"
	"goforj.dev/internal/logger"
)

// InitializeApplication initializes the application with all its dependencies.
func InitializeApplication() (App, error) {
	wire.Build(
		forj.WireSet,
		generalSet,
		cmdSet,
		logger.ProvideAppLogger,
		NewApplication,
	)

	return App{}, nil
}

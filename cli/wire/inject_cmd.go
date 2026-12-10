package wire

import (
	"github.com/goforj/wire"
	"goforj.dev/internal/cmd"
)

var cmdSet = wire.NewSet(
	cmd.NewRootCmd,
	cmd.NewHelloWorldCmd,
)

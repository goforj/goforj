package wire

import (
	"github.com/goforj/wire"
	"goforj.dev/internal/forj"
)

var generalSet = wire.NewSet(
	forj.NewProjectRenderer,
)

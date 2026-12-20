// Package calibration warms the dependencies shared by Atlas convention checks.
// A package with no tests lets go test prepare compiler and vet caches without
// executing third-party tests or including any generated Project code.
package calibration

import (
	_ "go/parser"
	_ "go/types"
	_ "net/http/httptest"
	_ "os/exec"
	_ "testing"

	_ "github.com/goforj/auth/authapp"
	_ "goforj.dev/command"
	_ "goforj.dev/env/v3"
	_ "goforj.dev/orm"
	_ "goforj.dev/otlp"
	_ "goforj.dev/sqlite"
	_ "goforj.dev/validation"
	_ "goforj.dev/web/adapter/echoweb"
)

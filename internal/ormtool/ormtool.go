// Package ormtool runs the same pinned ORM generator for dev builds and model scaffolding.
package ormtool

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
)

// Module pins the standalone generator independently of the runtime.
const Module = "goforj.dev/orm/cmd/ormgen@v0.6.0"

// Run supplies the schema source only to the generator process.
func Run(dir, dialect, source string, environment []string, args ...string) error {
	cmd := exec.Command("go", append([]string{"run", Module}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(environment, "ORM_DATABASE="+source)
	output, err := cmd.CombinedOutput()
	if err != nil {
		if bytes.Contains(output, []byte(`exec: "sqlc":`)) {
			return fmt.Errorf("ormgen %s needs sqlc on PATH for named SQL, install sqlc v1.31.1: %w", args[0], err)
		}
		if dialect != "sqlite" {
			return fmt.Errorf("ormgen %s failed for %s (connection details withheld): %w", args[0], dialect, err)
		}
		return fmt.Errorf("ormgen %s: %w: %s", args[0], err, bytes.TrimSpace(output))
	}
	return nil
}

// Download keeps generator dependencies and checksums outside the App's module.
func Download(environment []string) error {
	dir, err := os.MkdirTemp("", "forj-ormgen-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	cmd := exec.Command("go", "mod", "download", Module)
	cmd.Dir = dir
	cmd.Env = append(environment, "GOWORK=off")
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("download %s: %w: %s", Module, err, bytes.TrimSpace(out))
	}
	return nil
}

// Package ormtool runs the same pinned ORM generator for dev builds and model scaffolding.
package ormtool

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"

	"goforj.dev/internal/dbscaffold"
)

// Generator identifies the binary that produces bindings for one runtime.
type Generator struct {
	Library dbscaffold.Library
}

// ForProject matches the generator to the installed ORM before staging any files.
func ForProject(root string) (Generator, error) {
	library, err := dbscaffold.Detect(root, dbscaffold.Standalone)
	if err != nil {
		return Generator{}, err
	}
	return Generator{Library: library}, nil
}

// PackagePath keeps the generator on the same module family as the generated types.
func (g Generator) PackagePath() string {
	return string(g.Library) + "/cmd/ormgen"
}

// Version pins each generator independently of application-selected runtime upgrades.
func (g Generator) Version() string {
	if g.Library.Unified() {
		return dbscaffold.Version
	}
	return "v0.7.0"
}

// Module returns the exact tool used for both dev synchronization and make:model.
func (g Generator) Module() string { return g.PackagePath() + "@" + g.Version() }

// SessionEnv points dev build subprocesses at a private directory for package checks.
const SessionEnv = "FORJ_DEV_ORM_SESSION"

// StartSession scopes successful package checks to one dev process.
func StartSession() (func(), error) {
	dir, err := os.MkdirTemp("", "forj-dev-orm-*")
	if err != nil {
		return nil, err
	}
	previous, set := os.LookupEnv(SessionEnv)
	if err := os.Setenv(SessionEnv, dir); err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	return func() {
		if set {
			os.Setenv(SessionEnv, previous)
		} else {
			os.Unsetenv(SessionEnv)
		}
		os.RemoveAll(dir)
	}, nil
}

// Sync restricts dev generation to the staged package.
func Sync(bin, dir, dialect, source, stage string, env []string) error {
	cmd := exec.Command(bin, "sync", "-native", "-driver", dialect, "-dir", stage)
	return run(cmd, dir, dialect, source, env, "sync")
}

// Run supplies the schema source only to the generator process.
func (g Generator) Run(dir, dialect, source string, environment []string, args ...string) error {
	cmd := exec.Command("go", append([]string{"run", g.Module()}, args...)...)
	return run(cmd, dir, dialect, source, environment, args[0])
}

// run keeps schema source handling identical between the maker and dev.
func run(cmd *exec.Cmd, dir, dialect, source string, environment []string, action string) error {
	cmd.Dir = dir
	cmd.Env = append(environment, "ORM_DATABASE="+source)
	output, err := cmd.CombinedOutput()
	if err != nil {
		if bytes.Contains(output, []byte(`exec: "sqlc":`)) {
			return fmt.Errorf("ormgen %s needs sqlc on PATH for named SQL, install sqlc v1.32.0: %w", action, err)
		}
		if dialect != "sqlite" {
			return fmt.Errorf("ormgen %s failed for %s (connection details withheld): %w", action, dialect, err)
		}
		return fmt.Errorf("ormgen %s: %w: %s", action, err, bytes.TrimSpace(output))
	}
	return nil
}

// Download keeps generator dependencies and checksums outside the App's module.
func (g Generator) Download(environment []string) error {
	dir, err := os.MkdirTemp("", "forj-ormgen-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	cmd := exec.Command("go", "mod", "download", g.Module())
	cmd.Dir = dir
	cmd.Env = append(environment, "GOWORK=off")
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("download %s: %w: %s", g.Module(), err, bytes.TrimSpace(out))
	}
	return nil
}

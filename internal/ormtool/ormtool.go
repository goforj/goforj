// Package ormtool runs the same pinned ORM generator for dev builds and model scaffolding.
package ormtool

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
)

// Version pins the tool independently of the ORM runtime.
const Version = "v0.6.0"

// PackagePath identifies the nested generator module.
const PackagePath = "goforj.dev/orm/cmd/ormgen"

// Module is the exact Go tool target for both dev and make:model.
const Module = PackagePath + "@" + Version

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
func Run(dir, dialect, source string, environment []string, args ...string) error {
	cmd := exec.Command("go", append([]string{"run", Module}, args...)...)
	return run(cmd, dir, dialect, source, environment, args[0])
}

// run keeps schema source handling identical between the maker and dev.
func run(cmd *exec.Cmd, dir, dialect, source string, environment []string, action string) error {
	cmd.Dir = dir
	cmd.Env = append(environment, "ORM_DATABASE="+source)
	output, err := cmd.CombinedOutput()
	if err != nil {
		if bytes.Contains(output, []byte(`exec: "sqlc":`)) {
			return fmt.Errorf("ormgen %s needs sqlc on PATH for named SQL, install sqlc v1.31.1: %w", action, err)
		}
		if dialect != "sqlite" {
			return fmt.Errorf("ormgen %s failed for %s (connection details withheld): %w", action, dialect, err)
		}
		return fmt.Errorf("ormgen %s: %w: %s", action, err, bytes.TrimSpace(output))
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

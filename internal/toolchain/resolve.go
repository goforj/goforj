// Package toolchain selects the GoForj executable for a Project without modifying its modules.
package toolchain

import (
	"context"
	"debug/buildinfo"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"goforj.dev/version"
	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"
	"golang.org/x/mod/semver"
)

// Target identifies one framework release. An empty Path selects the running executable.
type Target struct {
	Version string
	Path    string
}

// ProjectVersion reads only the framework requirement and its applicable replacement.
// A Project cannot use a replace directive to choose an arbitrary executable or module.
func ProjectVersion(root string) (string, error) {
	path := filepath.Join(root, "go.mod")
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	file, err := modfile.Parse(path, data, nil)
	if err != nil {
		return "", err
	}
	for _, req := range file.Require {
		if req.Mod.Path != "goforj.dev" {
			continue
		}
		v := req.Mod.Version
		for _, r := range file.Replace {
			if r.Old.Path != req.Mod.Path || (r.Old.Version != "" && r.Old.Version != req.Mod.Version) {
				continue
			}
			if r.New.Path != req.Mod.Path || r.New.Version == "" {
				return "", fmt.Errorf("goforj.dev has a local or fork replacement; use GOFORJ_TOOLCHAIN=local with a trusted forj build")
			}
			v = r.New.Version
		}
		if v == "" || semver.Canonical(v) != v || strings.HasSuffix(v, "-dirty") {
			return "", fmt.Errorf("invalid GoForj version %q", v)
		}
		return v, nil
	}
	return "", nil
}

// Resolve uses the same version policy for application commands and Atlas children.
func Resolve(ctx context.Context, root string) (Target, error) {
	switch mode := os.Getenv("GOFORJ_TOOLCHAIN"); mode {
	case "local":
		return Target{Version: version.Version}, nil
	case "", "auto":
	default:
		return Target{}, fmt.Errorf("unknown GOFORJ_TOOLCHAIN %q (expected auto or local)", mode)
	}
	v, err := ProjectVersion(root)
	if err != nil {
		return Target{}, err
	}
	if v == "" || v == version.Version && !version.Dirty {
		return Target{Version: v}, nil
	}
	dir, err := os.UserCacheDir()
	if err != nil {
		return Target{}, err
	}
	path, err := cached(ctx, filepath.Join(dir, "goforj", "toolchains", runtime.GOOS+"-"+runtime.GOARCH), v)
	if err != nil {
		return Target{}, fmt.Errorf("resolve forj %s: %w", v, err)
	}
	return Target{Version: v, Path: path}, nil
}

// cached publishes only complete builds. Concurrent installers may race to publish the same version.
func cached(ctx context.Context, dir, v string) (string, error) {
	name := "forj"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	path := filepath.Join(dir, v, name)
	if _, err := os.Lstat(path); err == nil {
		return path, verify(path, v)
	} else if !os.IsNotExist(err) {
		return "", err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp(dir, ".install-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	pkg := "goforj.dev/forj"
	if module.IsPseudoVersion(v) {
		pkg = "goforj.dev/cmd/forj"
	}
	cmd := exec.CommandContext(ctx, "go", "install", pkg+"@"+v)
	cmd.Dir = tmp
	cmd.Env = append(cmd.Environ(), "GOBIN="+tmp, "GOWORK=off", "GOFLAGS=", "GOOS="+runtime.GOOS, "GOARCH="+runtime.GOARCH)
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("go install %s@%s: %w: %s", pkg, v, err, strings.TrimSpace(string(out)))
	}
	if err := verify(filepath.Join(tmp, name), v); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, filepath.Dir(path)); err != nil {
		if verify(path, v) != nil {
			return "", err
		}
	}
	return path, nil
}

// verify checks build metadata before execution, including the framework behind a packaged CLI.
func verify(path, v string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("expected a regular executable at %s", path)
	}
	build, err := buildinfo.ReadFile(path)
	if err != nil {
		return fmt.Errorf("inspect %s: %w", path, err)
	}
	if build.Main.Version == v && build.Main.Replace == nil {
		if build.Path == "goforj.dev/cmd/forj" && build.Main.Path == "goforj.dev" {
			return nil
		}
		if build.Path == "goforj.dev/forj" && build.Main.Path == "goforj.dev/forj" {
			for _, dep := range build.Deps {
				if dep.Path == "goforj.dev" && dep.Version == v && dep.Replace == nil {
					return nil
				}
			}
		}
	}
	return fmt.Errorf("cached executable %s does not match goforj.dev %s", path, v)
}

// Environment keeps nested forj calls on the selected build and prevents recursive dispatch.
func (t Target) Environment(env []string) []string {
	if t.Path != "" {
		env = append(env, "PATH="+filepath.Dir(t.Path)+string(os.PathListSeparator)+os.Getenv("PATH"))
	}
	return append(env, "GOFORJ_TOOLCHAIN=local")
}

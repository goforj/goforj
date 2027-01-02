// Package companion runs optional framework commands without linking their drivers into forj.
package companion

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"

	"goforj.dev/internal/launcher"
	"goforj.dev/internal/ormtool"
	"golang.org/x/mod/semver"
)

// Capture tool locations before the CLI loads any project-provided environment.
var (
	goTool, goToolErr  = exec.LookPath("go")
	cacheDir, cacheErr = os.UserCacheDir()
)

// Run sends a validated request over stdin, keeping configuration out of process arguments.
func Run(ctx context.Context, name, operation string, request any, output io.Writer) error {
	return run(ctx, name, operation, request, output, nil)
}

// RunStreaming forwards long-running command diagnostics as they arrive.
func RunStreaming(ctx context.Context, name, operation string, request any) error {
	return run(ctx, name, operation, request, os.Stdout, os.Stderr)
}

// run captures errors for callers that can recover silently, such as Atlas using cached docs.
func run(ctx context.Context, name, operation string, request any, output, stderr io.Writer) error {
	body, err := json.Marshal(request)
	if err != nil {
		return err
	}
	executable, err := resolve(ctx, name)
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, executable, operation)
	cmd.Stdin = bytes.NewReader(body)
	cmd.Stdout = output
	return execute(ctx, name, cmd, stderr)
}

// execute preserves the exit error when the caller already received the diagnostic stream.
func execute(ctx context.Context, name string, cmd *exec.Cmd, stderr io.Writer) error {
	var diagnostics bytes.Buffer
	cmd.Stderr = stderr
	if stderr == nil {
		cmd.Stderr = &diagnostics
	}
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if message := strings.TrimSpace(diagnostics.String()); message != "" {
			return fmt.Errorf("%s: %s", name, message)
		}
		return fmt.Errorf("%s: %w", name, err)
	}
	_, err := diagnostics.WriteTo(os.Stderr)
	return err
}

// frameworkVersion selects the framework module, including when the installer
// is published from the separate goforj.dev/forj module.
func frameworkVersion(info *debug.BuildInfo) string {
	for _, dep := range info.Deps {
		if dep.Path == "goforj.dev" && dep.Replace == nil && semver.IsValid(dep.Version) {
			return dep.Version
		}
	}
	if info.Main.Path == "goforj.dev" && info.Path == "goforj.dev/cmd/forj" && semver.IsValid(info.Main.Version) {
		for _, setting := range info.Settings {
			if setting.Key == "vcs.revision" {
				return ""
			}
		}
		return info.Main.Version
	}
	return ""
}

// resolve never searches the caller's working directory or PATH for a helper.
// Development builds use the same checkout as the running framework.
func resolve(ctx context.Context, name string) (string, error) {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "", fmt.Errorf("missing framework build information")
	}
	version := frameworkVersion(info)
	_, source, _, _ := runtime.Caller(0)
	root := filepath.Dir(filepath.Dir(filepath.Dir(source)))
	if version == "" && !filepath.IsAbs(root) {
		return "", fmt.Errorf("cannot locate development sources for %s, rebuild forj without -trimpath", name)
	}
	if cacheErr != nil {
		return "", cacheErr
	}
	return prepare(ctx, name, version, root, filepath.Join(cacheDir, "goforj", "companions"))
}

// prepare publishes completed release binaries atomically. Local builds rely
// on the Go build cache so a modified checkout cannot reuse a stale helper.
func prepare(ctx context.Context, name, version, root, cache string) (string, error) {
	return prepareTool(ctx, name, version, root, cache, "goforj.dev/cmd/"+name, nil)
}

// ORMGen reuses the companion cache across dev sessions. The generator is a
// separately versioned module even for local framework builds.
func ORMGen(ctx context.Context, tool ormtool.Generator, env []string) (string, error) {
	if cacheErr != nil {
		return "", cacheErr
	}
	cache := filepath.Join(cacheDir, "goforj", "companions")
	// Independent generators may have the same version and executable name.
	cache = filepath.Join(cache, filepath.FromSlash(tool.PackagePath()))
	return prepareTool(ctx, "ormgen", tool.Version(), "", cache, tool.PackagePath(), func() error {
		return tool.Download(env)
	})
}

// prepareTool publishes a binary only after the pinned install completes.
func prepareTool(ctx context.Context, name, version, root, cache, module string, download func() error) (string, error) {
	binary := name
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	key := version
	if version == "" {
		// Worktrees on different branches must never overwrite each other's build.
		key = fmt.Sprintf("dev-%x", sha256.Sum256([]byte(root)))
	}
	dir := filepath.Join(cache, runtime.GOOS+"-"+runtime.GOARCH, key)
	target := filepath.Join(dir, binary)
	if version != "" && cachedExecutable(target) {
		return target, nil
	}
	if goToolErr != nil {
		return "", fmt.Errorf("Go is required to install %s: %w", name, goToolErr)
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	if version == "" {
		// go install compares build IDs before relinking, including transitive edits.
		if err := install(ctx, root, dir, "-mod=readonly", "./cmd/"+name); err != nil {
			return "", err
		}
		return target, nil
	}
	stage, err := os.MkdirTemp(dir, "build-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(stage)
	if download != nil {
		if err := download(); err != nil {
			return "", err
		}
	}
	if err := install(ctx, stage, stage, module+"@"+version); err != nil {
		return "", err
	}
	if err := os.Rename(filepath.Join(stage, binary), target); err != nil {
		// A concurrent first invocation may already have published this version.
		if !cachedExecutable(target) {
			return "", err
		}
	}
	return target, nil
}

// cachedExecutable rejects broken cache entries before dispatch, including links outside the cache.
func cachedExecutable(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular() && info.Size() > 0 &&
		(runtime.GOOS == "windows" || info.Mode()&0100 != 0)
}

// install builds with the launcher's toolchain environment. Only the running
// helper should see the selected App's environment overrides.
func install(ctx context.Context, dir, bin string, args ...string) error {
	cmd := exec.CommandContext(ctx, goTool, append([]string{"install"}, args...)...)
	cmd.Dir = dir
	for key, value := range launcher.Snapshot() {
		cmd.Env = append(cmd.Env, key+"="+value)
	}
	cmd.Env = append(cmd.Env, "GOBIN="+bin, "GOWORK=off", "GOFLAGS=", "CGO_ENABLED=0", "GOOS="+runtime.GOOS, "GOARCH="+runtime.GOARCH)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("install %s: %w\n%s", args[len(args)-1], err, out)
	}
	return nil
}

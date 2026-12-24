package build

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"goforj.dev/project"
)

// runCachePath separates source runs from builds that publish a dev restart.
func runCachePath(root, pkg string) string {
	name := filepath.Base(pkg)
	if !project.IsSafeAppName(name) || pkg != "./cmd/"+name {
		return ""
	}
	// Never publish or remove launch links through a redirected cache tree.
	dir := root
	for _, part := range []string{"bin", ".forj-build-cache", name + ".run"} {
		dir = filepath.Join(dir, part)
		info, err := os.Lstat(dir)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || !info.IsDir() {
			return ""
		}
	}
	return filepath.Join(dir, name)
}

// reuseExecutable pins a candidate before checking it, so a concurrent build
// cannot swap the checked executable between go list and process startup.
func (c *RunCmd) reuseExecutable(root, pkg string, prepared *preparedRunBinary, cache string) bool {
	name := filepath.Base(pkg)
	published := filepath.Join(root, "bin", name)
	first, second := published, cache
	if cached, err := os.Stat(cache); err == nil {
		if live, err := os.Stat(published); err != nil || cached.ModTime().After(live.ModTime()) {
			first, second = cache, published
		}
	}
	dir, lease := leaseLaunchDir(cache)
	if lease == nil {
		dir = filepath.Join(prepared.tempDir, "probe")
		if err := os.Mkdir(dir, 0o700); err != nil {
			return false
		}
	}
	target := filepath.Join(dir, name+filepath.Ext(prepared.executable))
	for _, source := range []string{first, second} {
		if !pinExecutable(source, target) || !c.currentTarget(root, pkg, target) {
			continue
		}
		if lease == nil {
			err := os.Rename(target, prepared.executable)
			if err != nil {
				fmt.Fprintf(os.Stderr, "PROBE pin launch: %v\n", err)
			}
			return err == nil
		}
		// Go expects the package basename under GOBIN. Keep argv[0] consistent
		// with a cold launch even when the App has a different name.
		launch := filepath.Join(dir, runPreflightExecutableName())
		if launch != target && !pinExecutable(target, launch) {
			break
		}
		prepared.executable = launch
		prepared.lease = lease
		return true
	}
	if lease != nil {
		_ = lease.Close()
	}
	return false
}

// pinExecutable preserves the launch inode when the current link already
// points at the selected build. A cache miss still requires Go validation.
func pinExecutable(source, target string) bool {
	info, err := os.Lstat(source)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o111 == 0 {
		return false
	}
	if previous, err := os.Lstat(target); err == nil {
		if os.SameFile(previous, info) {
			return true
		}
		if !previous.Mode().IsRegular() || os.Remove(target) != nil {
			return false
		}
	}
	if err := os.Link(source, target); err == nil {
		return true
	}
	return copyBuiltBinary(source, target) == nil
}

// currentTarget lets Go check the complete link action, including dependencies,
// build flags and embedded assets. GOBIN applies only to this probe.
func (c *RunCmd) currentTarget(root, pkg, target string) bool {
	const format = `{{.Name}}|{{.Stale}}|{{.Target}}|{{.StaleReason}}`
	cmd := exec.Command("go", "list", "-f", format, pkg)
	cmd.Dir = root
	cmd.Env = c.Env
	cmd.Env = append(cmd.Environ(), "GOBIN="+filepath.Dir(target))
	if runtime.GOOS == "darwin" && runtime.GOARCH == "arm64" {
		cmd.Env = probeEnvironment(cmd.Env, runtime.GOMAXPROCS(0))
	}
	output, err := cmd.Output()
	fields := strings.Split(strings.TrimSpace(string(output)), "|")
	current := err == nil && len(fields) >= 3 && fields[0] == "main" && fields[1] == "false" && fields[2] == target
	if !current {
		var detail []byte
		if exit, ok := err.(*exec.ExitError); ok {
			detail = exit.Stderr
		}
		fmt.Fprintf(os.Stderr, "PROBE currentTarget target=%q output=%q err=%v stderr=%q\n", target, output, err, detail)
	}
	return current
}

// probeEnvironment limits package loading contention on Apple Silicon.
// Only the short-lived go list process receives the limit.
func probeEnvironment(env []string, procs int) []string {
	if procs <= 4 || slices.ContainsFunc(env, func(entry string) bool {
		return strings.HasPrefix(entry, "GOMAXPROCS=")
	}) {
		return env
	}
	return append(env, "GOMAXPROCS=4")
}

// cacheRunBinary atomically retains a successful compile without touching the
// watched binary or ready stamp. A read-only cache must not prevent a run.
func cacheRunBinary(source, cache string) {
	dir := filepath.Dir(cache)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return
	}
	plan := atomicBuildPlan{
		build:   source,
		publish: filepath.Join(dir, uniqueBuildPublicationName(filepath.Base(cache))),
		final:   cache,
	}
	defer plan.cleanup()
	if err := publishBuiltBinary(&plan); err != nil {
		fmt.Fprintf(os.Stderr, "PROBE publish cache=%q err=%v\n", cache, err)
	}
}

// cachedLaunch verifies the exact executable under the same lease used for startup.
func cachedLaunch(root, pkg, context string) (preparedRunBinary, bool) {
	if context == "" {
		return preparedRunBinary{}, false
	}
	cache := runCachePath(root, pkg)
	m := readManifest(cache)
	if m.Digest == "" || m.API == "" || m.API != apiOutputStamp(root, pkg) ||
		m.Digest != runInputs(root, context, m.Paths, 0) {
		return preparedRunBinary{}, false
	}
	dir, lease := leaseLaunchDir(cache)
	if lease == nil {
		return preparedRunBinary{}, false
	}
	launch := filepath.Join(dir, runPreflightExecutableName())
	stamp := executableStamp(launch)
	if stamp == "" || stamp != m.Executable {
		_ = lease.Close()
		return preparedRunBinary{}, false
	}
	return preparedRunBinary{executable: launch, lease: lease, reused: true}, true
}

// saveLaunch publishes only after the API candidate and launch both succeeded.
// An interrupted or competing write must never yield a mixed receipt.
func saveLaunch(root, pkg string, value runManifest) {
	value.API = apiOutputStamp(root, pkg)
	if value.API == "" {
		return
	}
	cache := runCachePath(root, pkg)
	if cache == "" {
		return
	}
	f, err := os.CreateTemp(filepath.Dir(cache), ".receipt-*")
	if err != nil {
		return
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(value)
	if closeErr := f.Close(); err == nil && closeErr == nil {
		_ = os.Rename(f.Name(), cache+".receipt")
	}
}

// pinBuild keeps the checked build available under a stable launch name.
// Removing the private link first ensures later cleanup cannot change its ctime.
func (p *preparedRunBinary) pinBuild(cache string) {
	if cache == "" {
		return
	}
	dir, lease := leaseLaunchDir(cache)
	if lease == nil {
		return
	}
	launch := filepath.Join(dir, runPreflightExecutableName())
	if !pinExecutable(p.executable, launch) || os.Remove(p.executable) != nil {
		_ = lease.Close()
		return
	}
	p.executable, p.lease = launch, lease
}

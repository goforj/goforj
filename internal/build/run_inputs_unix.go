//go:build darwin || linux

package build

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/mod/modfile"
	"golang.org/x/sys/unix"
)

// runContext binds a manifest to the selected build environment and Project configuration.
func (c *RunCmd) runContext(root, pkg string) string {
	if c.Timings || c.APIIndexStrict || debugEnabled() || buildProgressEnabled() || runCachePath(root, pkg) == "" {
		return ""
	}
	data, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return ""
	}
	mod, err := modfile.Parse("go.mod", data, nil)
	if err != nil || len(mod.Replace) > 0 {
		return ""
	}
	env := c.Env
	if env == nil {
		env = os.Environ()
	}
	var settings []string
	for _, entry := range env {
		key, value, _ := strings.Cut(entry, "=")
		// The selected package identifies the App. Spelling out the default
		// App changes child help and routing variables without changing the build.
		switch key {
		case "FORJ_APP", "FORJ_COMMAND_PREFIX", "FORJ_MULTI_APP_HELP", "FORJ_NATIVE_COMMAND_NAMES":
			continue
		}
		if key == "GOFLAGS" && value != "" {
			return ""
		}
		if (key == "GOENV" || key == "GOWORK") && value != "" && value != "off" {
			return ""
		}
		buildSetting := strings.HasPrefix(key, "GO") || strings.HasPrefix(key, "CGO") ||
			strings.HasPrefix(key, "FORJ_") || strings.HasPrefix(key, "VITE_")
		if buildSetting || slices.Contains([]string{"PATH", "HOME", "CC", "CXX", "PKG_CONFIG", "NODE_ENV"}, key) {
			settings = append(settings, entry)
		}
	}
	slices.Sort(settings)
	digest := sha256.New()
	fmt.Fprintf(digest, "%q %q %q %q", root, pkg, ActiveApp().Name, settings)
	for dir := root; ; dir = filepath.Dir(dir) {
		if !missingInput(filepath.Join(dir, "go.work")) {
			return ""
		}
		if dir == filepath.Dir(dir) {
			break
		}
	}
	config, err := os.UserConfigDir()
	if err != nil || !missingInput(filepath.Join(config, "go", "env")) || !missingInput(filepath.Join(root, "vendor")) {
		return ""
	}
	cli, err := os.Executable()
	if err != nil {
		return ""
	}
	tool, err := exec.LookPath("go")
	if err != nil {
		return ""
	}
	for _, path := range []string{cli, tool} {
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil {
			return ""
		}
		stamp := executableStamp(resolved)
		if stamp == "" {
			return ""
		}
		fmt.Fprintf(digest, "%q %s", resolved, stamp)
	}

	for _, name := range []string{
		"go.mod", "go.sum", ".goforj.yml", ".env", ".env.example", ".env.local", ".env.host", ".env.testing",
		".git/HEAD", ".git/packed-refs", "_data/forj/pending-generation.json",
	} {
		path := filepath.Join(root, name)
		if missingInput(path) {
			continue
		}
		stamp := executableStamp(path)
		if stamp == "" {
			return ""
		}
		fmt.Fprintf(digest, "%q %s", name, stamp)
	}
	if data, err := os.ReadFile(filepath.Join(root, ".git", "HEAD")); err == nil {
		if ref, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "ref: "); ok && filepath.IsLocal(ref) {
			fmt.Fprint(digest, executableStamp(filepath.Join(root, ".git", ref)))
		}
	}
	for _, dir := range loadWirePaths(root) {
		fmt.Fprintf(digest, "%q %t", dir, hasDir(dir))
	}
	return hex.EncodeToString(digest.Sum(nil))
}

// runInputs checks the saved paths directly. Directory change times catch new
// entries, and file change times catch edits even when a tool restores mtimes.
func runInputs(root, context string, paths []string, before int64) string {
	if context == "" || len(paths) == 0 {
		return ""
	}
	digest := sha256.New()
	digest.Write([]byte(context))
	buf := make([]byte, 0, 512)
	for _, rel := range paths {
		if !filepath.IsLocal(rel) {
			return ""
		}
		var st unix.Stat_t
		err := unix.Lstat(filepath.Join(root, rel), &st)
		if err == unix.ENOENT && filepath.Base(rel) == "go.mod" {
			fmt.Fprintf(digest, "missing %q", rel)
			continue
		}
		if err != nil {
			return ""
		}
		kind := st.Mode & unix.S_IFMT
		if kind != unix.S_IFREG && kind != unix.S_IFDIR {
			return ""
		}
		if before != 0 && st.Ctim.Nano() >= before {
			return ""
		}
		buf = append(buf[:0], rel...)
		buf = append(buf, 0)
		for _, value := range []uint64{
			uint64(st.Dev), st.Ino, uint64(st.Mode), uint64(st.Size),
			uint64(st.Mtim.Nano()), uint64(st.Ctim.Nano()),
		} {
			buf = binary.LittleEndian.AppendUint64(buf, value)
		}
		digest.Write(buf)
	}
	return hex.EncodeToString(digest.Sum(nil))
}

// missingInput treats inaccessible build configuration as a reason to consult Go.
func missingInput(path string) bool {
	_, err := os.Lstat(path)
	return os.IsNotExist(err)
}

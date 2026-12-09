package testkit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/mod/module"
	"golang.org/x/mod/zip"
)

// publishedFrameworkFixtureVersion stays above timestamped v0.45.6 framework minimums without claiming a future major release.
const publishedFrameworkFixtureVersion = "v0.45.6-integration"

// UsePublishedIntegrationForj supplies the working tree as a downloaded module
// and a matching release CLI without replacements or shared-cache fixture entries.
func UsePublishedIntegrationForj(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	root := integrationRepoRoot(t)
	fixture := t.TempDir()
	proxy := filepath.Join(fixture, "proxy")
	// The synthetic release must satisfy the minimum framework version used by generated Apps.
	const version = publishedFrameworkFixtureVersion
	if err := writePublishedForjProxy(root, proxy, version); err != nil {
		t.Fatal(err)
	}
	priorCache, buildCache := GoCachePaths()
	priorProxy := goEnv("GOPROXY")
	if priorProxy == "" {
		priorProxy = "https://proxy.golang.org,direct"
	}
	t.Setenv("GOPROXY", fileProxyURL(proxy)+","+fileProxyURL(filepath.Join(priorCache, "cache", "download"))+","+priorProxy)
	fixtureCache := filepath.Join(fixture, "modcache")
	t.Setenv("GOMODCACHE", fixtureCache)
	noSumDB := goEnv("GONOSUMDB")
	if noSumDB != "" {
		noSumDB += ","
	}
	t.Setenv("GONOSUMDB", noSumDB+frameworkModule)
	t.Cleanup(func() {
		command := exec.Command("go", "clean", "-modcache")
		command.Env = WithEnvOverrides(BuildEnv(), map[string]string{"GOMODCACHE": fixtureCache})
		if output, err := command.CombinedOutput(); err != nil {
			t.Errorf("clean published fixture cache: %v\n%s", err, output)
		}
	})
	// Only the fixture download bypasses GONOPROXY. Other modules keep their auth routing.
	download := exec.CommandContext(ctx, "go", "mod", "download", "-json", frameworkModule+"@"+version)
	download.Dir = fixture
	download.Env = WithEnvOverrides(BuildEnv(), map[string]string{"GONOPROXY": "none"})
	output, err := download.Output()
	if err != nil {
		t.Fatalf("download published framework fixture: %v\n%s", err, output)
	}
	var downloaded struct{ Dir string }
	if err := json.Unmarshal(output, &downloaded); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(fixture, "forj")
	build := exec.CommandContext(ctx, "go", "build", "-ldflags", "-X github.com/goforj/goforj/version.Version="+version, "-o", binary, "./cmd/forj")
	build.Dir = downloaded.Dir
	build.Env = WithEnvOverrides(BuildEnv(), map[string]string{"GOCACHE": buildCache})
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build published framework fixture: %v\n%s", err, output)
	}
	t.Setenv("FORJ_INTEGRATION_FORJ_PATH", binary)
}

// worktreeModuleFile supplies current source bytes using Git's repository-relative paths.
type worktreeModuleFile struct {
	root *os.Root
	name string
	info os.FileInfo
}

// Path returns the slash-separated path required by the module zip format.
func (f worktreeModuleFile) Path() string { return f.name }

// Lstat preserves file modes so the module archiver can exclude symbolic links.
func (f worktreeModuleFile) Lstat() (os.FileInfo, error) { return f.info, nil }

// Open reads pending changes from the same checkout used by ordinary framework tests.
func (f worktreeModuleFile) Open() (io.ReadCloser, error) { return f.root.Open(f.name) }

// writePublishedForjProxy packages tracked and nonignored working files, including pending edits.
func writePublishedForjProxy(root, proxy, version string) error {
	command := exec.Command("git", "-C", root, "ls-files", "--cached", "--others", "--exclude-standard", "--deduplicate", "-z")
	names, err := command.Output()
	if err != nil {
		return fmt.Errorf("list framework fixture sources: %w", err)
	}
	checkout, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer checkout.Close()
	manifest, err := checkout.ReadFile("go.mod")
	if err != nil {
		return err
	}
	var files []zip.File
	for name := range strings.SplitSeq(strings.TrimSuffix(string(names), "\x00"), "\x00") {
		info, err := checkout.Lstat(name)
		if errors.Is(err, os.ErrNotExist) {
			continue // A tracked file can be deleted in the working tree.
		}
		if err != nil {
			return fmt.Errorf("read framework fixture source %q: %w", name, err)
		}
		files = append(files, worktreeModuleFile{checkout, name, info})
	}
	directory := filepath.Join(proxy, frameworkModule, "@v")
	if err := os.MkdirAll(directory, 0o755); err != nil {
		return err
	}
	archive, err := os.Create(filepath.Join(directory, version+".zip"))
	if err != nil {
		return err
	}
	archiveErr := zip.Create(archive, module.Version{Path: frameworkModule, Version: version}, files)
	closeErr := archive.Close()
	if archiveErr != nil {
		return archiveErr
	}
	if closeErr != nil {
		return closeErr
	}
	info, err := json.Marshal(struct {
		Version string
		Time    time.Time
	}{version, time.Now().UTC()})
	if err != nil {
		return err
	}
	for name, data := range map[string][]byte{"list": []byte(version + "\n"), version + ".mod": manifest, version + ".info": info} {
		if err := os.WriteFile(filepath.Join(directory, name), data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// fileProxyURL escapes filesystem paths for the Go file proxy protocol.
func fileProxyURL(path string) string {
	path = filepath.ToSlash(path)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return (&url.URL{Scheme: "file", Path: path}).String()
}

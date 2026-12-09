package testkit

import (
	"context"
	"encoding/json"
	"fmt"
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

// UsePublishedIntegrationForj supplies the checked-out commit as a downloaded module
// and a matching release CLI without replacements or shared-cache fixture entries.
func UsePublishedIntegrationForj(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	root := integrationRepoRoot(t)
	fixture := t.TempDir()
	proxy := filepath.Join(fixture, "proxy")
	const modulePath = "github.com/goforj/goforj"
	const version = "v0.0.0-integration"
	if err := writePublishedForjProxy(root, proxy, version); err != nil {
		t.Fatal(err)
	}
	priorCache, buildCache := GoCachePaths()
	priorProxy := goEnv("GOPROXY")
	if priorProxy == "" {
		priorProxy = "https://proxy.golang.org,direct"
	}
	t.Setenv("GOPROXY", fileProxyURL(proxy)+","+fileProxyURL(filepath.Join(priorCache, "cache", "download"))+","+priorProxy)
	t.Setenv("GOMODCACHE", filepath.Join(fixture, "modcache"))
	noSumDB := goEnv("GONOSUMDB")
	if noSumDB != "" {
		noSumDB += ","
	}
	t.Setenv("GONOSUMDB", noSumDB+modulePath)
	t.Cleanup(func() {
		command := exec.Command("go", "clean", "-modcache")
		command.Env = BuildEnv()
		if output, err := command.CombinedOutput(); err != nil {
			t.Errorf("clean published fixture cache: %v\n%s", err, output)
		}
	})
	// Only the fixture download bypasses GONOPROXY. Other modules keep their auth routing.
	download := exec.CommandContext(ctx, "go", "mod", "download", "-json", modulePath+"@"+version)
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

// writePublishedForjProxy archives HEAD through Go's module rules, including linked worktrees.
func writePublishedForjProxy(root, proxy, version string) error {
	revision, err := exec.Command("git", "-C", root, "rev-parse", "HEAD").Output()
	if err != nil {
		return fmt.Errorf("resolve fixture commit: %w", err)
	}
	common, err := exec.Command("git", "-C", root, "rev-parse", "--path-format=absolute", "--git-common-dir").Output()
	if err != nil {
		return fmt.Errorf("resolve fixture Git directory: %w", err)
	}
	const modulePath = "github.com/goforj/goforj"
	directory := filepath.Join(proxy, modulePath, "@v")
	if err := os.MkdirAll(directory, 0o755); err != nil {
		return err
	}
	archive, err := os.Create(filepath.Join(directory, version+".zip"))
	if err != nil {
		return err
	}
	archiveErr := zip.CreateFromVCS(archive, module.Version{Path: modulePath, Version: version}, filepath.Dir(strings.TrimSpace(string(common))), strings.TrimSpace(string(revision)), "")
	closeErr := archive.Close()
	if archiveErr != nil {
		return archiveErr
	}
	if closeErr != nil {
		return closeErr
	}
	// Read go.mod from the same commit as the archive, including when the worktree is dirty.
	manifest, err := exec.Command("git", "-C", root, "show", "HEAD:go.mod").Output()
	if err != nil {
		return err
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

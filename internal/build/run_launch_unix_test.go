//go:build darwin || linux

package build

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"goforj.dev/internal/logger"
)

// TestStableRunLaunch verifies that overlapping invocations cannot replace a
// pending launch and that the next invocation gets the original path back.
func TestStableRunLaunch(t *testing.T) {
	root := runFixture(t)
	const pkg = "./cmd/app"
	checkRun(t, root, pkg, "one!", false)
	run := RunCmd{}
	first, err := run.preflightBinary(root, pkg)
	if err != nil {
		t.Fatal(err)
	}
	defer first.cleanup()
	if first.lease == nil || !first.reused {
		t.Fatal("expected a leased launch path")
	}
	before, err := os.Stat(first.executable)
	if err != nil {
		t.Fatal(err)
	}
	second, err := run.preflightBinary(root, pkg)
	if err != nil {
		t.Fatal(err)
	}
	defer second.cleanup()
	if second.lease != nil || !second.reused || filepath.Dir(second.executable) != second.tempDir {
		t.Fatal("concurrent launch did not use a private path")
	}
	first.releaseLaunch()
	third, err := run.preflightBinary(root, pkg)
	if err != nil {
		t.Fatal(err)
	}
	defer third.cleanup()
	after, err := os.Stat(third.executable)
	if err != nil {
		t.Fatal(err)
	}
	if third.lease == nil || first.executable != third.executable || !os.SameFile(before, after) {
		t.Fatal("unchanged launch path or executable was replaced")
	}
}

// TestLaunchDirectoryConflict keeps an unavailable cache from blocking the command.
func TestLaunchDirectoryConflict(t *testing.T) {
	root := runFixture(t)
	const pkg = "./cmd/app"
	checkRun(t, root, pkg, "one!", false)
	dir := filepath.Join(filepath.Dir(runCachePath(root, pkg)), ".launch")
	if err := os.Rename(dir, dir+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir, []byte("reserved"), 0600); err != nil {
		t.Fatal(err)
	}
	checkRun(t, root, pkg, "one!", true)
}

// TestRunReceipt verifies a real run skips preparation only while the original
// inputs and validated executable survive, including edits with restored mtimes.
func TestRunReceipt(t *testing.T) {
	root := runFixture(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GOENV", "off")
	t.Setenv("GOMODCACHE", t.TempDir())
	t.Setenv("DEBUG", "")
	t.Setenv("FORJ_DEBUG", "")
	t.Setenv("FORJ_BUILD_PROGRESS", "")
	indexer := stubAPIIndexer{root: root}
	run := NewRunCmd(logger.NewSilentLogger(), indexer)
	run.Root = root
	visits := 0
	run.pipeline.prepareWire = func(string) (string, error) { visits++; return "", nil }
	const pkg = "./cmd/app"
	for i := 0; i < 2; i++ {
		if err := run.Run(); err != nil {
			t.Fatal(err)
		}
	}
	if visits != 1 {
		t.Fatalf("unchanged app prepared %d times", visits)
	}
	key := run.runContext(root, pkg)
	manifest := readManifest(runCachePath(root, pkg))
	path := filepath.Join(root, "cmd/app/data.txt")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("?"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if next := runInputs(root, key, manifest.Paths, 0); next == "" || next == manifest.Digest {
		t.Fatal("missed same-length edit")
	}
	if err := run.Run(); err != nil {
		t.Fatal(err)
	}
	if visits != 2 {
		t.Fatal("changed asset skipped preparation")
	}
	key = run.runContext(root, pkg)
	binary, ok := cachedLaunch(root, pkg, key)
	if !ok {
		t.Fatal("missing refreshed receipt")
	}
	binary.cleanup()
	if err := os.Remove(filepath.Join(root, "build", "api_index.json")); err != nil {
		t.Fatal(err)
	}
	if stale, ok := cachedLaunch(root, pkg, key); ok {
		stale.cleanup()
		t.Fatal("missing API output matched receipt")
	}
	if err := indexer.writeArtifacts(); err != nil {
		t.Fatal(err)
	}
	saveLaunch(root, pkg, readManifest(runCachePath(root, pkg)))
	if err := os.Rename(binary.executable, binary.executable+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(binary.executable, []byte("invalid"), 0755); err != nil {
		t.Fatal(err)
	}
	if stale, ok := cachedLaunch(root, pkg, key); ok {
		stale.cleanup()
		t.Fatal("replacement matched old receipt")
	}
}

// TestRunInputBoundaries exercises changes that require a fresh Go evaluation.
func TestRunInputBoundaries(t *testing.T) {
	root := runFixture(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("DEBUG", "")
	t.Setenv("FORJ_DEBUG", "")
	t.Setenv("FORJ_BUILD_PROGRESS", "")
	run := RunCmd{}
	key := func() string { return run.runContext(root, "./cmd/app") }
	original := key()
	if original == "" {
		t.Fatal("no input digest")
	}
	for _, name := range []string{".goforj.yml", "go.sum"} {
		path := filepath.Join(root, name)
		if err := os.WriteFile(path, []byte("new"), 0644); err != nil {
			t.Fatal(err)
		}
		if key() == original {
			t.Fatalf("missed %s", name)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if key() != original {
			t.Fatalf("unexpected inputs after deleting %s", name)
		}
	}
	run.APIIndexStrict = true
	if key() != "" {
		t.Fatal("strict mode must run indexing")
	}
	run.APIIndexStrict = false
	for _, env := range []string{"GOFLAGS=-tags=test", "GOWORK=/outside/go.work", "GOENV=/outside/env"} {
		run.Env = []string{env}
		if key() != "" {
			t.Fatalf("unexpected fast path for %s", env)
		}
	}
	run.Env = nil
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/desk\nreplace example.com/local => ../local\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if key() != "" {
		t.Fatal("external source tree bypassed Go")
	}
}

// TestRunReceiptExcludedEmbed tracks explicit embeds even inside frontend dependency directories.
func TestRunReceiptExcludedEmbed(t *testing.T) {
	root := runFixture(t)
	run := RunCmd{}
	const pkg = "./cmd/app"
	if run.discoverManifest(root, pkg, "inputs").Digest == "" {
		t.Fatal("standard assets were not covered")
	}
	dir := filepath.Join(root, "cmd", "app", "node_modules")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "data.txt"), []byte("hello"), 0644); err != nil {
		t.Fatal(err)
	}
	main := filepath.Join(root, "cmd", "app", "main.go")
	body, err := os.ReadFile(main)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(main, bytes.Replace(body, []byte("embed data.txt"), []byte("embed node_modules/data.txt"), 1), 0644); err != nil {
		t.Fatal(err)
	}
	m := run.discoverManifest(root, pkg, "inputs")
	if m.Digest == "" || !slices.Contains(m.Paths, "cmd/app/node_modules/data.txt") {
		t.Fatal("explicit embed missing from manifest")
	}
}

// TestRunManifestScope verifies discovery never depends on arbitrary Project subtrees.
func TestRunManifestScope(t *testing.T) {
	root := runFixture(t)
	run := RunCmd{}
	const pkg = "./cmd/app"
	before := run.discoverManifest(root, pkg, "key")
	if before.Digest == "" {
		t.Fatal("no manifest")
	}
	unrelated := filepath.Join(root, "internal", "datasets")
	if err := os.MkdirAll(unrelated, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(unrelated, filepath.Join(root, "big-link")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(unrelated, "irrelevant.go"), []byte("invalid"), 0644); err != nil {
		t.Fatal(err)
	}
	after := run.discoverManifest(root, pkg, "key")
	if before.Digest != after.Digest || !slices.Equal(before.Paths, after.Paths) {
		t.Fatal("unreferenced tree changed the manifest")
	}
	for _, rel := range after.Paths {
		if strings.Contains(rel, "datasets") || strings.Contains(rel, "big-link") {
			t.Fatal(rel)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "internal/message/added.go"), []byte("package message"), 0644); err != nil {
		t.Fatal(err)
	}
	if runInputs(root, "key", before.Paths, 0) == before.Digest {
		t.Fatal("new dependency file missed")
	}
	if runInputs(root, "key", []string{"../outside"}, 0) != "" {
		t.Fatal("accepted external path")
	}
	if runInputs(root, "key", []string{"big-link"}, 0) != "" {
		t.Fatal("accepted symlink")
	}
	if runInputs(root, "key", before.Paths, 1) != "" {
		t.Fatal("accepted changes during discovery")
	}
}

// TestRunManifestEmbedGlob covers files created inside previously empty directories.
func TestRunManifestEmbedGlob(t *testing.T) {
	root := runFixture(t)
	dir := filepath.Join(root, "cmd/app")
	nested := filepath.Join(dir, "assets", "nested", "empty")
	if err := os.MkdirAll(nested, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "assets", "existing.txt"), []byte("old"), 0644); err != nil {
		t.Fatal(err)
	}
	files := runInventory{}
	if !files.addEmbed(root, dir, "assets/*") || !files["cmd/app/assets/nested/empty"] {
		t.Fatal("missing glob directory")
	}
	if files.addEmbed(root, dir, "assets/*/*.txt") || files.addEmbed(root, dir, "../outside") {
		t.Fatal("unsafe pattern accepted")
	}
	paths := []string{"cmd/app/assets", "cmd/app/assets/nested/empty"}
	key := runInputs(root, "key", paths, 0)
	path := filepath.Join(nested, "new.txt")
	if err := os.WriteFile(path, []byte("new"), 0644); err != nil {
		t.Fatal(err)
	}
	if key == "" || key == runInputs(root, "key", paths, 0) {
		t.Fatal("new embedded file missed")
	}
	if err := os.Remove(filepath.Join(dir, "assets", "existing.txt")); err != nil {
		t.Fatal(err)
	}
	if runInputs(root, "key", []string{"cmd/app/assets/existing.txt"}, 0) != "" {
		t.Fatal("missing asset accepted")
	}
}

// TestRunManifestFrontend keeps configured source and emitted assets in scope.
func TestRunManifestFrontend(t *testing.T) {
	root := runFixture(t)
	dir := filepath.Join(root, "cmd/app/frontend")
	for _, name := range []string{"src/main.ts", "node_modules/lib/index.js", "dist/index.html"} {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(name), 0644); err != nil {
			t.Fatal(err)
		}
	}
	files := runInventory{}
	if !files.addTree(root, dir, true) || !files["cmd/app/frontend/src/main.ts"] ||
		!files["cmd/app/frontend/dist/index.html"] || files["cmd/app/frontend/node_modules/lib/index.js"] {
		t.Fatalf("unexpected frontend inventory %v", files)
	}
	if err := os.Symlink(dir, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	if files.addTree(root, filepath.Join(root, "link", "src"), true) || files.addTree(root, root, true) {
		t.Fatal("unbounded frontend root")
	}
}

// BenchmarkRunManifestHit isolates validation and launch locking from compilation and child startup.
func BenchmarkRunManifestHit(b *testing.B) {
	root := runFixture(b)
	b.Setenv("HOME", b.TempDir())
	b.Setenv("XDG_CONFIG_HOME", b.TempDir())
	b.Setenv("GOENV", "off")
	b.Setenv("DEBUG", "")
	b.Setenv("FORJ_DEBUG", "")
	b.Setenv("FORJ_BUILD_PROGRESS", "")
	const pkg = "./cmd/app"
	run := RunCmd{}
	m := run.discoverManifest(root, pkg, run.runContext(root, pkg))
	if m.Digest == "" {
		b.Fatal("manifest unavailable")
	}
	cache := runCachePath(root, pkg)
	dir, lease := leaseLaunchDir(cache)
	if lease == nil {
		b.Fatal("launch unavailable")
	}
	path := filepath.Join(dir, runPreflightExecutableName())
	if err := os.WriteFile(path, []byte("fixture"), 0755); err != nil {
		b.Fatal(err)
	}
	m.Executable = executableStamp(path)
	if err := lease.Close(); err != nil {
		b.Fatal(err)
	}
	saveLaunch(root, pkg, m)
	b.ReportAllocs()
	for b.Loop() {
		prepared, ok := cachedLaunch(root, pkg, run.runContext(root, pkg))
		if !ok {
			b.Fatal("unexpected miss")
		}
		prepared.releaseLaunch()
	}
}

// TestRunManifestNestedModule covers a module boundary above a dependency.
func TestRunManifestNestedModule(t *testing.T) {
	root := runFixture(t)
	run := RunCmd{}
	m := run.discoverManifest(root, "./cmd/app", "key")
	if m.Digest == "" {
		t.Fatal("no initial manifest")
	}
	path := filepath.Join(root, "internal", "go.mod")
	if err := os.WriteFile(path, []byte("module example.org/other\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if runInputs(root, "key", m.Paths, 0) == m.Digest {
		t.Fatal("new parent module kept an old dependency current")
	}
}

// TestRunLaunchApp keeps cache bookkeeping separate from the App binary.
func TestRunLaunchApp(t *testing.T) {
	root := runFixture(t)
	if err := os.Rename(filepath.Join(root, "cmd/admin"), filepath.Join(root, "cmd/launch")); err != nil {
		t.Fatal(err)
	}
	checkRun(t, root, "./cmd/launch", "admin", false)
	checkRun(t, root, "./cmd/launch", "admin", true)
}

// TestRunRedirectedCache keeps a linked directory outside the publication path.
func TestRunRedirectedCache(t *testing.T) {
	for _, rel := range []string{"bin", "bin/.forj-build-cache", "bin/.forj-build-cache/app.run"} {
		t.Run(rel, func(t *testing.T) {
			root := runFixture(t)
			external := t.TempDir()
			link := filepath.Join(root, rel)
			if err := os.MkdirAll(filepath.Dir(link), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(external, link); err != nil {
				t.Fatal(err)
			}
			if runCachePath(root, "./cmd/app") != "" {
				t.Fatal("accepted redirected cache")
			}
			saveLaunch(root, "./cmd/app", runManifest{})
			checkRun(t, root, "./cmd/app", "one!", false)
			if entries, err := os.ReadDir(external); err != nil || len(entries) > 0 {
				t.Fatalf("external files %v, %v", entries, err)
			}
		})
	}
}

// TestDefaultAppInvocationAliases keeps presentation and command spelling out of build identity.
func TestDefaultAppInvocationAliases(t *testing.T) {
	root := runFixture(t)
	t.Setenv("FORJ_APP", "")
	t.Setenv("FORJ_DEBUG", "")
	t.Setenv("DEBUG", "")
	t.Setenv("FORJ_BUILD_PROGRESS", "")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	run := RunCmd{Env: []string{"FORJ_COMMAND_PREFIX=forj"}}
	key := run.runContext(root, "./cmd/app")
	t.Setenv("FORJ_APP", "app")
	run.Env = []string{"FORJ_APP=app", "FORJ_COMMAND_PREFIX=forj app", "FORJ_MULTI_APP_HELP=1", "FORJ_NATIVE_COMMAND_NAMES=run"}
	if key == "" || run.runContext(root, "./cmd/app") != key {
		t.Fatal("explicit default App missed the unqualified cache")
	}
	t.Setenv("FORJ_APP", "admin")
	if run.runContext(root, "./cmd/admin") == key {
		t.Fatal("named App reused default inputs")
	}
	t.Setenv("FORJ_APP", "app")
	run.Env = append(run.Env, "CGO_ENABLED=0")
	if run.runContext(root, "./cmd/app") == key {
		t.Fatal("ignored a compiler setting")
	}
}

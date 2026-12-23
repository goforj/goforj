package build

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

// runFixture keeps build inputs separate from the launcher's private executables.
func runFixture(t testing.TB) string {
	t.Helper()
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "")
	root := t.TempDir()
	for path, body := range map[string]string{
		"go.mod": "module example.com/desk\n\ngo 1.25\n",
		"internal/message/message.go": `package message

func Text() string { return "one" }`,
		"cmd/app/main.go": `package main

import (
 _ "embed"
 "fmt"
 "example.com/desk/internal/message"
)

//go:embed data.txt
var data string

func main() { fmt.Print(message.Text(), data) }`,
		"cmd/app/data.txt": "!",
		"cmd/admin/main.go": `package main

import "fmt"

func main() { fmt.Print("admin") }`,
	} {
		target := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// checkRun checks actual behavior as well as the preflight decision.
func checkRun(t *testing.T, root, pkg, want string, reuse bool) {
	t.Helper()
	run := RunCmd{}
	binary, err := run.preflightBinary(root, pkg)
	if err != nil {
		t.Fatal(err)
	}
	defer binary.cleanup()
	if filepath.Base(binary.executable) != runPreflightExecutableName() {
		t.Fatalf("unexpected launch path: %s", binary.executable)
	}
	if binary.reused != reuse {
		t.Fatalf("%s reused = %v, want %v", pkg, binary.reused, reuse)
	}
	output, err := exec.Command(binary.executable).CombinedOutput()
	if err != nil || string(output) != want {
		t.Fatalf("run = %q, %v, want %q", output, err, want)
	}
}

// TestRunCacheInvalidation checks inputs the launcher cannot infer from main.go's timestamp.
func TestRunCacheInvalidation(t *testing.T) {
	root := runFixture(t)
	const pkg = "./cmd/app"
	checkRun(t, root, pkg, "one!", false)
	checkRun(t, root, pkg, "one!", true)
	checkRun(t, root, "./cmd/admin", "admin", false)
	checkRun(t, root, "./cmd/admin", "admin", true)
	if err := os.WriteFile(filepath.Join(root, "cmd/app/data.txt"), []byte("?"), 0644); err != nil {
		t.Fatal(err)
	}
	checkRun(t, root, pkg, "one?", false)
	dep := filepath.Join(root, "internal/message/message.go")
	if err := os.WriteFile(dep, []byte(`package message
 func Text() string {return "two"}`), 0644); err != nil {
		t.Fatal(err)
	}
	checkRun(t, root, pkg, "two?", false)
	checkRun(t, root, pkg, "two?", true)
	t.Setenv("GOFLAGS", "-ldflags=-s")
	checkRun(t, root, pkg, "two?", false)
	checkRun(t, root, pkg, "two?", true)
	if err := os.WriteFile(dep, []byte("package message\nfunc Text() string {return missing()}"), 0644); err != nil {
		t.Fatal(err)
	}
	run := RunCmd{}
	if binary, err := run.preflightBinary(root, pkg); err == nil {
		binary.cleanup()
		t.Fatal("invalid dependency ran stale executable")
	}
}

// TestRunUsesPublishedBuild keeps launches isolated from replacement by a dev watcher.
func TestRunUsesPublishedBuild(t *testing.T) {
	root := runFixture(t)
	const pkg = "./cmd/app"
	cmd := Cmd{}
	if _, err := cmd.runPlainGoBuild(root, []string{"-o", "bin/app", pkg}); err != nil {
		t.Fatal(err)
	}
	run := RunCmd{}
	prepared, err := run.preflightBinary(root, pkg)
	if err != nil {
		t.Fatal(err)
	}
	defer prepared.cleanup()
	if !prepared.reused {
		t.Fatal("current published build was recompiled")
	}
	if _, err := cmd.runPlainGoBuild(root, []string{"-o", "bin/app", "./cmd/admin"}); err != nil {
		t.Fatal(err)
	}
	if got, err := exec.Command(prepared.executable).CombinedOutput(); err != nil || string(got) != "one!" {
		t.Fatalf("pinned executable = %q, %v", got, err)
	}
	checkRun(t, root, pkg, "one!", false)
	checkRun(t, root, pkg, "one!", true)
	// Windows requires an executable suffix even when go build -o publishes bin/app.
	published := filepath.Join(t.TempDir(), runPreflightExecutableName())
	if err := copyBuiltBinary(filepath.Join(root, "bin", "app"), published); err != nil {
		t.Fatal(err)
	}
	if got, err := exec.Command(published).CombinedOutput(); err != nil || string(got) != "admin" {
		t.Fatalf("published build changed: %q, %v", got, err)
	}
}

// TestRunCacheUnavailable preserves source runs with unusable or absent cache storage.
func TestRunCacheUnavailable(t *testing.T) {
	root := runFixture(t)
	if err := os.WriteFile(filepath.Join(root, "bin"), []byte("occupied"), 0644); err != nil {
		t.Fatal(err)
	}
	checkRun(t, root, "./cmd/app", "one!", false)
	if path := runCachePath(root, "."); path != "" {
		t.Fatalf("unexpected cache for a nonstandard entrypoint: %s", path)
	}
}

// TestRunCacheRejectsInvalidBinary ensures broken cache entries are replaced by a real build.
func TestRunCacheRejectsInvalidBinary(t *testing.T) {
	root := runFixture(t)
	const pkg = "./cmd/app"
	cache := runCachePath(root, pkg)
	if err := os.MkdirAll(filepath.Dir(cache), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cache, []byte("incomplete"), 0755); err != nil {
		t.Fatal(err)
	}
	checkRun(t, root, pkg, "one!", false)
	checkRun(t, root, pkg, "one!", true)
}

// TestProbeEnvironment preserves the caller's CPU budget and explicit overrides.
func TestProbeEnvironment(t *testing.T) {
	env := []string{"GOBIN=/probe"}
	if got := probeEnvironment(env, 4); !slices.Equal(got, env) {
		t.Fatalf("small machine environment = %v", got)
	}
	if got := probeEnvironment(env, 16); !slices.Equal(got, []string{"GOBIN=/probe", "GOMAXPROCS=4"}) {
		t.Fatalf("probe environment = %v", got)
	}
	explicit := []string{"GOMAXPROCS=8", "GOBIN=/probe"}
	if got := probeEnvironment(explicit, 16); !slices.Equal(got, explicit) {
		t.Fatalf("overrode explicit environment: %v", got)
	}
}

// BenchmarkRunPreflight measures executable selection without timing a build or App startup.
func BenchmarkRunPreflight(b *testing.B) {
	root := runFixture(b)
	const pkg = "./cmd/app"
	run := RunCmd{}
	first, err := run.preflightBinary(root, pkg)
	if err != nil {
		b.Fatal(err)
	}
	first.cleanup()
	cache := runCachePath(root, pkg)
	b.Run("current", func(b *testing.B) {
		for b.Loop() {
			prepared, err := run.preflightBinary(root, pkg)
			if err != nil {
				b.Fatal(err)
			}
			prepared.cleanup()
			if !prepared.reused {
				b.Fatal("warm run invoked the compiler")
			}
		}
	})
	b.Run("both-stale", func(b *testing.B) {
		cmd := Cmd{}
		if _, err := cmd.runPlainGoBuild(root, []string{"-o", "bin/app", "./cmd/admin"}); err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "cmd/app/data.txt"), []byte("changed"), 0644); err != nil {
			b.Fatal(err)
		}
		for b.Loop() {
			dir, err := os.MkdirTemp("", "forj-run-bench-")
			if err != nil {
				b.Fatal(err)
			}
			prepared := preparedRunBinary{
				tempDir:    dir,
				executable: filepath.Join(dir, runPreflightExecutableName()),
			}
			reused := run.reuseExecutable(root, pkg, &prepared, cache)
			prepared.releaseLaunch()
			if err := os.RemoveAll(dir); err != nil {
				b.Fatal(err)
			}
			if reused {
				b.Fatal("stale executable reused")
			}
		}
	})
}

package cli

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"goforj.dev/internal/apiindex"
	"goforj.dev/internal/build"
	"goforj.dev/internal/logger"
)

// TestCurrentAppHelpRebuilds checks runtime-only output, cache sharing, and failed rebuilds.
func TestCurrentAppHelpRebuilds(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("FORJ_APP", "")
	t.Setenv("GOFLAGS", "")
	t.Setenv("GOWORK", "off")
	t.Setenv("GOENV", "off")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("FORJ_DEBUG", "")
	t.Setenv("DEBUG", "")
	t.Setenv("FORJ_BUILD_PROGRESS", "")
	writeDiscoveryFile(t, "go.mod", "module example.org/help\n\ngo 1.25\n")
	writeDiscoveryFile(t, ".goforj.yml", "project_name: Desk\nmodule_name: example.org/help\nrender:\n  components: [cli]\n")
	writeDiscoveryFile(t, "app/root.go", "package app\ntype RootCmd struct{}")
	const main = `package main
import ("fmt"; "os")
func main(){
 if len(os.Args)!=2 || os.Args[1]!="--help"{panic("expected help")}
 fmt.Printf("desk · %s\n\ndesk\n  desk:one    First summary\n",os.Getenv("FORJ_APP"))
}`
	writeDiscoveryFile(t, "cmd/app/main.go", main)
	run := build.NewRunCmd(logger.NewSilentLogger(), apiindex.NewRunner(build.ActiveApp))
	show := func() string {
		t.Helper()
		return captureStdout(t, func() { printCurrentAppHelp([]string{"app"}, *run) })
	}
	if out := show(); !strings.Contains(out, "First summary") {
		t.Fatalf("initial runtime help %q", out)
	}
	if runtime.GOOS == "darwin" || runtime.GOOS == "linux" {
		receipt := "bin/.forj-build-cache/app.run/app.receipt"
		before, err := os.Stat(receipt)
		if err != nil {
			t.Fatal(err)
		}
		run.Args = []string{"--help"}
		run.Env = delegatedAppEnv()
		run.Root = "."
		if err := run.Run(); err != nil {
			t.Fatal(err)
		}
		after, err := os.Stat(receipt)
		if err != nil || !os.SameFile(before, after) {
			t.Fatalf("delegation did not reuse help manifest: %v", err)
		}
	}
	writeDiscoveryFile(t, "cmd/app/main.go", strings.Replace(main, "First summary", "Newer summary", 1))
	if out := show(); !strings.Contains(out, "Newer summary") || strings.Contains(out, "First summary") {
		t.Fatalf("stale runtime help %q", out)
	}
	writeDiscoveryFile(t, "app/admin/root.go", "package admin\ntype RootCmd struct{}")
	writeDiscoveryFile(t, "cmd/admin/main.go", main)
	out, err := currentAppHelp(*run, "admin", true)
	if err != nil || !strings.Contains(out, "desk · admin") || os.Getenv("FORJ_APP") != "" {
		t.Fatalf("named App selection %q, %v", out, err)
	}
	writeDiscoveryFile(t, "cmd/app/main.go", "package main\nfunc main(){missing()}")
	writeDiscoveryFile(t, "app/root.go", "package app\ntype RootCmd struct{ Ready Cmd `cmd:\"\" name:\"ready\" help:\"Source fallback\"` }; type Cmd struct{}")
	if out := show(); strings.Contains(out, "Newer summary") || !strings.Contains(out, "ready") {
		t.Fatalf("failed build fallback %q", out)
	}
	writeDiscoveryFile(t, "cmd/tool/main.go", main)
	captureStdout(t, func() { printCurrentAppHelp([]string{"tool"}, *run) })
	if _, err := os.Stat(filepath.Join("bin", ".forj-build-cache", "tool.run")); !os.IsNotExist(err) {
		t.Fatal("standalone utility prepared as an App")
	}
}

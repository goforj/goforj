package forj

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"goforj.dev/internal/appassets"
	"goforj.dev/internal/build"
	"goforj.dev/project"
)

// devStarterFixture uses the generated task identities with a local npm stand-in.
func devStarterFixture(t *testing.T) (*project.Config, string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("uses shell executable fixtures")
	}
	root := t.TempDir()
	t.Chdir(root)
	dir := filepath.Join("cmd", "app", "frontend")
	writeDevSPAReceiptTestFile(t, root, filepath.Join(dir, "package.json"), `{"scripts":{"build":"vite build"}}`)
	writeDevSPAReceiptTestFile(t, root, filepath.Join(dir, "package-lock.json"), "{}")
	tools := t.TempDir()
	t.Setenv("PATH", tools+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("CALLS", filepath.Join(root, "calls"))
	for tool, script := range map[string]string{"node": "exit 0", "npm": `
echo "$1" >> "$CALLS"
if [ "$1" = install ]; then
 mkdir -p node_modules/vite
 touch node_modules/.package-lock.json node_modules/vite/index.js
else
 mkdir -p dist
 echo built > dist/index.html
fi`} {
		if err := os.WriteFile(filepath.Join(tools, tool), []byte("#!/bin/sh\nset -e\n"+script), 0755); err != nil {
			t.Fatal(err)
		}
	}
	spa := conventionalDevSPAConfig(dir)
	spa.Vite = true
	return &project.Config{Dev: project.DevConfig{
		Pre:  []project.DevTask{generatedDevFrontendInstallTask(project.DefaultApp())},
		Apps: map[string]project.DevApp{"app": {SPAs: map[string]project.DevSPA{"frontend": spa}}},
	}}, dir
}

// TestDevFrontendReuse exercises the actual install and build boundaries across launches.
func TestDevFrontendReuse(t *testing.T) {
	config, dir := devStarterFixture(t)
	prep := newDevDatabasePreparation(t.Context(), config)
	want := ""
	start := func(rebuild bool) {
		t.Helper()
		if err := prepareDevAssets(prep, config.Dev.Pre, io.Discard, io.Discard, nil); err != nil {
			t.Fatal(err)
		}
		if rebuild {
			want += "install\nrun\n"
		}
		if calls, err := os.ReadFile("calls"); err != nil || string(calls) != want {
			t.Fatalf("npm calls %q, want %q (%v)", calls, want, err)
		}
	}
	start(true)
	writeDevSPAReceiptTestFile(t, ".", filepath.Join(dir, "node_modules/.vite/deps/cache"), "transient")
	start(false)
	for _, file := range []string{"src/main.ts", "package-lock.json", "node_modules/vite/index.js", "dist/index.html"} {
		writeDevSPAReceiptTestFile(t, ".", filepath.Join(dir, file), "changed input "+file)
		start(true)
	}
	writeDevSPAReceiptTestFile(t, ".", ".env.local", "VITE_URL=other")
	start(true)
	t.Setenv("VITE_URL", "override")
	start(true)
	if err := os.RemoveAll(filepath.Join(dir, "node_modules")); err != nil {
		t.Fatal(err)
	}
	start(true)
	start(false)
	// A linked package can change without the link itself changing.
	if err := os.Symlink(t.TempDir(), filepath.Join(dir, "node_modules", "linked")); err != nil {
		t.Fatal(err)
	}
	start(true)
	start(true)
}

// TestDevFrontendOwnerTasksKeepOrder prevents implicit caching of arbitrary side effects.
func TestDevFrontendOwnerTasksKeepOrder(t *testing.T) {
	config, dir := devStarterFixture(t)
	for _, data := range []string{`{"scripts":{"build":"vite build","postinstall":"seed"}}`, `{"scripts":{"build":"run-custom"}}`, `{"scripts":{"build":"vite build"},"workspaces":["packages/*"]}`, `{`} {
		writeDevSPAReceiptTestFile(t, ".", filepath.Join(dir, "package.json"), data)
		if _, ok := starterFrontend(config, config.Dev.Pre); ok {
			t.Fatalf("unexpected fast path for %s", data)
		}
	}
	writeDevSPAReceiptTestFile(t, ".", filepath.Join(dir, "package.json"), `{"scripts":{"build":"vite build"}}`)
	tasks := append([]project.DevTask{{Name: "Run Docker Compose", Cmd: "docker compose up -d"}}, config.Dev.Pre...)
	if _, ok := starterFrontend(config, tasks); !ok {
		t.Fatal("generated Compose setup was not recognized")
	}
	tasks[0].Cmd += " --build"
	if _, ok := starterFrontend(config, tasks); ok {
		t.Fatal("custom Compose task accepted")
	}
	config.Dev.Apps["app"].SPAs["admin"] = conventionalDevSPAConfig("admin")
	if _, ok := starterFrontend(config, config.Dev.Pre); ok {
		t.Fatal("shared setup with multiple SPAs accepted")
	}
}

// TestDevComposeAndInstall requires real overlap and waits for both tasks before returning.
func TestDevComposeAndInstall(t *testing.T) {
	config, dir := devStarterFixture(t)
	install := config.Dev.Pre[0]
	script := filepath.Join(filepath.SplitList(os.Getenv("PATH"))[0], "npm")
	setNPM := func(body string) {
		t.Helper()
		if err := os.WriteFile(script, []byte("#!/bin/sh\n"+body+"\n"), 0755); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	setNPM(`touch started; while ! test -f release; do sleep 0.02; done; touch finished`)
	compose := project.DevTask{Name: "Run Docker Compose", Cmd: "cd " + filepath.ToSlash(dir) + ` && for i in {1..80}; do if test -f started; then touch release; exit 0; fi; sleep 0.02; done; exit 1`}
	if err := runDevComposeAndInstall(ctx, compose, install, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "finished")); err != nil {
		t.Fatal(err)
	}
	setNPM("echo install-failed >&2; exit 2")
	compose.Cmd = "true"
	if err := runDevComposeAndInstall(ctx, compose, install, nil); err == nil || !strings.Contains(err.Error(), "install-failed") {
		t.Fatalf("lost npm diagnostic: %v", err)
	}
	compose.Cmd = "echo compose-failed >&2; exit 3"
	if err := runDevComposeAndInstall(ctx, compose, install, nil); err == nil || !strings.Contains(err.Error(), "compose-failed") {
		t.Fatalf("lost compose diagnostic: %v", err)
	}
}

// TestDevFrontendEditDuringCompose prevents a slow image pull from hiding a new source edit.
func TestDevFrontendEditDuringCompose(t *testing.T) {
	config, dir := devStarterFixture(t)
	prep := newDevDatabasePreparation(t.Context(), config)
	tools := filepath.SplitList(os.Getenv("PATH"))[0]
	helper := filepath.Join(tools, "docker-compose")
	tasks := append([]project.DevTask{{Name: "Run Docker Compose", Cmd: "docker-compose up -d"}}, config.Dev.Pre...)
	for _, script := range []string{"true", "true", "echo edit > " + filepath.ToSlash(dir) + "/index.html"} {
		if err := os.WriteFile(helper, []byte("#!/bin/sh\n"+script+"\n"), 0755); err != nil {
			t.Fatal(err)
		}
		if err := prepareDevAssets(prep, tasks, io.Discard, io.Discard, nil); err != nil {
			t.Fatal(err)
		}
	}
	if calls, err := os.ReadFile("calls"); err != nil || string(calls) != "install\nrun\ninstall\nrun\n" {
		t.Fatalf("unexpected npm calls %q: %v", calls, err)
	}
}

// TestStarterBuildJob limits concurrent setup to an unmodified managed build.
func TestStarterBuildJob(t *testing.T) {
	config, dir := devStarterFixture(t)
	command := conventionalDevAppBuildCommand(config, project.DefaultApp())
	app := config.Dev.Apps["app"]
	app.Build = &command
	config.Dev.Apps["app"] = app
	check := func(want bool) {
		t.Helper()
		if _, ok := starterBuildJob(config, config.Dev.Pre); ok != want {
			t.Fatalf("fresh starter eligibility = %v, want %v", ok, want)
		}
	}
	check(true)
	command.Env = map[string]string{"APP_NAME": "custom"}
	check(false)
	command.Env = nil
	command.WorkDir = "other"
	check(false)
	command.WorkDir = ""
	original := command.Exec
	command.Exec += " && echo custom"
	check(false)
	command.Exec = original
	check(true)
	if err := os.Mkdir(filepath.Join(dir, "node_modules"), 0755); err != nil {
		t.Fatal(err)
	}
	check(false)
}

// TestStaleStarterBuild keeps a frontend edit from serializing Compose and Go preparation.
func TestStaleStarterBuild(t *testing.T) {
	config, dir := devStarterFixture(t)
	prep := newDevDatabasePreparation(t.Context(), config)
	if err := prepareDevAssets(prep, config.Dev.Pre, io.Discard, io.Discard, nil); err != nil {
		t.Fatal(err)
	}
	tasks := append([]project.DevTask{{Name: "Run Docker Compose", Cmd: "docker-compose up -d"}}, config.Dev.Pre...)
	writeDevSPAReceiptTestFile(t, ".", filepath.Join(dir, "index.html"), "updated")
	plan, ok := starterBuildJob(config, tasks)
	if !ok || plan.phase != build.DevBuildPhaseStarter {
		t.Fatal("stale assets should rebuild alongside Compose")
	}
	// A successful child process alone cannot prove the edited inputs were bundled.
	tool := filepath.Join(filepath.SplitList(os.Getenv("PATH"))[0], "forj")
	if err := os.WriteFile(tool, []byte("#!/bin/sh\nmkdir -p bin && echo app > bin/app\n"), 0755); err != nil {
		t.Fatal(err)
	}
	tasks[0].Cmd = "true"
	if built, err := runStarterBuild(t.Context(), plan, tasks, io.Discard, io.Discard, nil); err != nil || built {
		t.Fatalf("expected a rebuild with outdated frontend output, built=%v err=%v", built, err)
	}
	if _, err := os.Stat("bin/.app.ready"); !os.IsNotExist(err) {
		t.Fatal("outdated frontend marked ready")
	}
	tasks[0].Cmd = "docker-compose up -d"
	receipt := filepath.Join("bin", ".forj-build-cache", "spas", "app", "frontend.json")
	if err := os.Remove(receipt); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(receipt, 0755); err != nil {
		t.Fatal(err)
	}
	if _, ok := starterBuildJob(config, tasks); ok {
		t.Fatal("unreadable receipt must keep ordered setup")
	}
	if err := os.Remove(receipt); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(dir, "node_modules", "linked")); err != nil {
		t.Fatal(err)
	}
	if _, ok := starterBuildJob(config, tasks); ok {
		t.Fatal("linked dependencies must keep ordered setup")
	}
}

// TestFreshStarterBuild checks the first-run handoff without depending on Docker, npm or a wall-clock speed target.
func TestFreshStarterBuild(t *testing.T) {
	config, _ := devStarterFixture(t)
	job, ok := starterBuildJob(config, config.Dev.Pre)
	if !ok {
		t.Fatal("starter did not select the managed build")
	}
	script := filepath.Join(filepath.SplitList(os.Getenv("PATH"))[0], "forj")
	fake := `#!/bin/bash
set -e
test "$FORJ_COMMAND_ORIGIN" = dev_command
test "$FORJ_DEV_BUILD_PHASE" = starter
touch building
for i in {1..100}; do
 if test -f compose; then
   mkdir -p bin
   echo app > bin/app
   exit 0
 fi
 sleep 0.02
done
exit 1
`
	if err := os.WriteFile(script, []byte(fake), 0755); err != nil {
		t.Fatal(err)
	}
	compose := project.DevTask{Name: "Run Docker Compose", Cmd: `for i in {1..100}; do if test -f building; then touch compose; exit 0; fi; sleep 0.02; done; exit 1`}
	tasks := append([]project.DevTask{compose}, config.Dev.Pre...)
	if _, err := runStarterBuild(t.Context(), job, tasks, io.Discard, io.Discard, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat("bin/.app.ready"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat("calls"); !os.IsNotExist(err) {
		t.Fatal("dev independently ran npm alongside the managed build")
	}
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho failed-type-check >&2\nexit 1\n"), 0755); err != nil {
		t.Fatal(err)
	}
	var stderr strings.Builder
	if _, err := runStarterBuild(t.Context(), job, config.Dev.Pre, io.Discard, &stderr, nil); err == nil || !strings.Contains(stderr.String(), "failed-type-check") {
		t.Fatalf("lost compiler diagnostics: %v %s", err, stderr.String())
	}
	if _, err := os.Stat("bin/.app.ready"); !os.IsNotExist(err) {
		t.Fatal("failed build left a stale ready stamp")
	}
}

// TestWarmStarterBuild checks that Compose overlaps Go verification and that a late edit rebuilds before launch.
func TestWarmStarterBuild(t *testing.T) {
	for _, edit := range []bool{false, true} {
		name := "cached"
		if edit {
			name = "edited"
		}
		t.Run(name, func(t *testing.T) {
			config, dir := devStarterFixture(t)
			prep := newDevDatabasePreparation(t.Context(), config)
			if err := prepareDevAssets(prep, config.Dev.Pre, io.Discard, io.Discard, nil); err != nil {
				t.Fatal(err)
			}
			config.Dev.Pre = append([]project.DevTask{{Name: "Run Docker Compose", Cmd: "docker-compose up -d"}}, config.Dev.Pre...)
			tools := filepath.SplitList(os.Getenv("PATH"))[0]
			compose := `#!/bin/bash
set -e
for i in {1..100}; do
  if test -f building; then
    touch compose
    break
  fi
  sleep .02
done
test -f compose
`
			if edit {
				compose += "echo changed > " + filepath.ToSlash(dir) + "/index.html\n"
			}
			build := `#!/bin/bash
set -e
test -z "$FORJ_DEV_BUILD_PHASE"
touch building
for i in {1..100}; do
  if test -f compose; then
    echo build >> "$CALLS"
    mkdir -p bin
    echo app > bin/app
    exit 0
  fi
  sleep .02
done
exit 1
`
			for tool, script := range map[string]string{"docker-compose": compose, "forj": build} {
				if err := os.WriteFile(filepath.Join(tools, tool), []byte(script), 0755); err != nil {
					t.Fatal(err)
				}
			}
			if err := runDevInitialLifecycle(t.Context(), config, io.Discard, io.Discard, &devInitialLaunch{}, nil); err != nil {
				t.Fatal(err)
			}
			want := "install\nrun\nbuild\n"
			if edit {
				want += "install\nrun\nbuild\n"
			}
			if calls, err := os.ReadFile("calls"); err != nil || string(calls) != want {
				t.Fatalf("calls %q, want %q (%v)", calls, want, err)
			}
		})
	}
}

// TestStarterReceiptDuringBuild rejects edits after bundling while ignoring TypeScript's own output.
func TestStarterReceiptDuringBuild(t *testing.T) {
	config, dir := devStarterFixture(t)
	asset, ok := starterFrontend(config, config.Dev.Pre)
	if !ok {
		t.Fatal("missing starter")
	}
	for _, name := range []string{"node_modules/.package-lock.json", "dist/index.html", "vite.config.ts"} {
		writeDevSPAReceiptTestFile(t, ".", filepath.Join(dir, name), "original")
	}
	asset.DevKey = appassets.DevKey(".", dir)
	if asset.DevKey == "" {
		t.Fatal("missing input fingerprint")
	}
	writeDevSPAReceiptTestFile(t, ".", filepath.Join(dir, "tsconfig.tsbuildinfo"), "tsc")
	if err := appassets.Record(".", asset); err != nil {
		t.Fatal(err)
	}
	writeDevSPAReceiptTestFile(t, ".", filepath.Join(dir, "vite.config.ts"), "changed input")
	if err := appassets.Record(".", asset); err == nil {
		t.Fatal("recorded stale output after a late edit")
	}
	asset.DevKey = ""
	if current, err := appassets.Current(".", asset); err != nil || current {
		t.Fatalf("ordinary build accepted stale assets: current=%v err=%v", current, err)
	}
}

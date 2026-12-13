package build

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"goforj.dev/internal/appassets"
)

// TestAppAssetCommandWritersHideSuccessfulPreparation verifies npm's routine success chatter stays behind build progress.
func TestAppAssetCommandWritersHideSuccessfulPreparation(t *testing.T) {
	var visibleStdout bytes.Buffer
	var visibleStderr bytes.Buffer
	stdout, stderr, reveal := appAssetCommandWriters("prepare", &visibleStdout, &visibleStderr)
	_, _ = io.WriteString(stdout, "up to date in 305ms\n")
	_, _ = io.WriteString(stderr, "dependency warning\n")
	if visibleStdout.Len() != 0 || visibleStderr.Len() != 0 {
		t.Fatalf("successful preparation output was visible: stdout=%q stderr=%q", visibleStdout.String(), visibleStderr.String())
	}
	reveal()
	if visibleStdout.String() != "up to date in 305ms\n" || visibleStderr.String() != "dependency warning\n" {
		t.Fatalf("revealed preparation output = stdout %q stderr %q", visibleStdout.String(), visibleStderr.String())
	}
}

// TestAppAssetCommandWritersLeaveBuildOutputVisible verifies frontend compiler diagnostics retain their existing streaming behavior.
func TestAppAssetCommandWritersLeaveBuildOutputVisible(t *testing.T) {
	var visibleStdout bytes.Buffer
	var visibleStderr bytes.Buffer
	stdout, stderr, reveal := appAssetCommandWriters("build", &visibleStdout, &visibleStderr)
	_, _ = io.WriteString(stdout, "built\n")
	_, _ = io.WriteString(stderr, "warning\n")
	reveal()
	if visibleStdout.String() != "built\n" || visibleStderr.String() != "warning\n" {
		t.Fatalf("build output = stdout %q stderr %q", visibleStdout.String(), visibleStderr.String())
	}
}

// TestPrepareAppAssetsBuildsOnlyWhenMetadataIsStale verifies the transparent fast path and successful receipt boundary.
func TestPrepareAppAssetsBuildsOnlyWhenMetadataIsStale(t *testing.T) {
	root := t.TempDir()
	asset := appassets.Asset{App: "app", Name: "frontend", Root: filepath.Join("frontend"), Prepare: "frontend-install", Command: "frontend-build"}
	writeBuildAssetTestFile(t, root, "frontend/src/app.ts", "app")
	commands := make([]string, 0, 2)
	runner := func(root string, asset appassets.Asset, phase string, command string) error {
		commands = append(commands, phase+":"+command)
		if phase == "build" {
			writeBuildAssetTestFile(t, root, "frontend/dist/app.js", "built")
		}
		return nil
	}

	status, err := prepareAppAssetsWithRunner(root, []appassets.Asset{asset}, runner)
	if err != nil {
		t.Fatalf("prepare stale asset: %v", err)
	}
	if status != "1 built" || len(commands) != 2 || commands[0] != "prepare:frontend-install" || commands[1] != "build:frontend-build" {
		t.Fatalf("first preparation = %q with commands %v, want dependency setup then build", status, commands)
	}
	status, err = prepareAppAssetsWithRunner(root, []appassets.Asset{asset}, runner)
	if err != nil {
		t.Fatalf("prepare current asset: %v", err)
	}
	if status != "current" || len(commands) != 2 {
		t.Fatalf("second preparation = %q with commands %v, want cache hit", status, commands)
	}
}

// TestTemplEditReusesDevInstall prevents lockfile writes from triggering a second watcher build.
func TestTemplEditReusesDevInstall(t *testing.T) {
	root := t.TempDir()
	asset := appassets.Asset{App: "app", Name: "frontend", Root: "frontend", Prepare: "npm install", Command: "npm run build", Templ: true, SkipInstall: true}
	writeBuildAssetTestFile(t, root, "internal/starterui/dashboard.templ", "text-lg")
	writeBuildAssetTestFile(t, root, "frontend/src/style.css", "styles")
	_, err := prepareAppAssetsWithRunner(root, []appassets.Asset{asset}, func(_ string, _ appassets.Asset, phase, _ string) error {
		if phase != "build" {
			t.Fatalf("unexpected phase %s", phase)
		}
		writeBuildAssetTestFile(t, root, "frontend/dist/app.css", "compiled")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	asset.SkipInstall = false
	if current, err := appassets.Current(root, asset); !current || err != nil {
		t.Fatalf("standalone build lost the dev receipt: current=%v err=%v", current, err)
	}
}

// TestPrepareAppAssetsDoesNotAdvanceFailedWork proves a failed command is retried on the next build.
func TestPrepareAppAssetsDoesNotAdvanceFailedWork(t *testing.T) {
	root := t.TempDir()
	asset := appassets.Asset{App: "app", Name: "frontend", Root: filepath.Join("frontend"), Command: "frontend-build"}
	writeBuildAssetTestFile(t, root, "frontend/src/app.ts", "app")
	wantErr := errors.New("frontend failed")
	if _, err := prepareAppAssetsWithRunner(root, []appassets.Asset{asset}, func(string, appassets.Asset, string, string) error {
		return wantErr
	}); !errors.Is(err, wantErr) {
		t.Fatalf("prepare failed asset error = %v, want %v", err, wantErr)
	}
	built := 0
	if _, err := prepareAppAssetsWithRunner(root, []appassets.Asset{asset}, func(root string, asset appassets.Asset, phase string, command string) error {
		if phase == "build" {
			built++
			writeBuildAssetTestFile(t, root, "frontend/dist/app.js", "built")
		}
		return nil
	}); err != nil {
		t.Fatalf("retry failed asset: %v", err)
	}
	if built != 1 {
		t.Fatalf("failed asset retry builds = %d, want 1", built)
	}
}

// TestPrepareAppAssetsStopsAfterDependencyFailure verifies missing tooling cannot fall through to a misleading build attempt or receipt.
func TestPrepareAppAssetsStopsAfterDependencyFailure(t *testing.T) {
	root := t.TempDir()
	asset := appassets.Asset{App: "app", Name: "frontend", Root: "frontend", Prepare: "npm install", Command: "npm run build"}
	writeBuildAssetTestFile(t, root, "frontend/src/app.ts", "app")
	wantErr := errors.New("dependency install failed")
	commands := make([]string, 0, 1)
	_, err := prepareAppAssetsWithRunner(root, []appassets.Asset{asset}, func(root string, asset appassets.Asset, phase string, command string) error {
		commands = append(commands, phase+":"+command)
		return wantErr
	})
	if !errors.Is(err, wantErr) || len(commands) != 1 || commands[0] != "prepare:npm install" {
		t.Fatalf("dependency failure = %v with commands %v, want prepare failure only", err, commands)
	}
	current, currentErr := appassets.Current(root, asset)
	if currentErr != nil {
		t.Fatalf("inspect failed dependency receipt: %v", currentErr)
	}
	if current {
		t.Fatal("failed dependency setup published a current receipt")
	}
}

// TestConfiguredAppAssetsIncludesEveryAppAndConfiguredCommand verifies one build sees the complete configured frontend set.
func TestConfiguredAppAssetsIncludesEveryAppAndConfiguredCommand(t *testing.T) {
	root := t.TempDir()
	config := `dev:
  apps:
    app:
      spas:
        frontend: ./cmd/app/frontend
    admin:
      spas:
        dashboard:
          path: ./cmd/admin/dashboard
          build: pnpm build
`
	writeBuildAssetTestFile(t, root, ".goforj.yml", config)
	assets, err := configuredAppAssets(root)
	if err != nil {
		t.Fatalf("load App assets: %v", err)
	}
	if len(assets) != 2 || assets[0].App != "admin" || assets[0].Name != "dashboard" || assets[0].Prepare != "" || assets[0].Command != "pnpm build" ||
		assets[1].App != "app" || assets[1].Name != "frontend" || assets[1].Prepare != conventionalSPAInstallCommand || assets[1].Command != conventionalSPABuildCommand {
		t.Fatalf("configured assets = %#v", assets)
	}
}

// writeBuildAssetTestFile creates one build fixture beneath its explicit root.
func writeBuildAssetTestFile(t *testing.T, root string, relative string, contents string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(relative))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("create %s parent: %v", relative, err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		t.Fatalf("write %s: %v", relative, err)
	}
}

// TestStarterPublication checks that Vite unblocks compilation but a failed type check cannot replace a working binary.
func TestStarterPublication(t *testing.T) {
	for _, kit := range []string{"vue", "react"} {
		t.Run(kit, func(t *testing.T) { testStarterPublication(t, kit) })
	}
}

// testStarterPublication exercises actual starter manifests so changes to npm scripts cannot silently serialize startup.
func testStarterPublication(t *testing.T, kit string) {
	t.Helper()
	dir := filepath.Join("..", "..", "templates", "starter-kits", kit, "frontend")
	tsconfig, err := os.ReadFile(filepath.Join(dir, "tsconfig.json"))
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, failure := range []string{"", "typecheck", "build"} {
		t.Run("failure="+failure, func(t *testing.T) {
			root := t.TempDir()
			asset := appassets.Asset{App: "app", Name: "frontend", Root: "frontend", Command: conventionalSPABuildCommand}
			writeBuildAssetTestFile(t, root, "frontend/package.json", string(manifest))
			writeBuildAssetTestFile(t, root, "frontend/tsconfig.json", string(tsconfig))
			writeBuildAssetTestFile(t, root, "frontend/dist/index.html", "bundled")
			writeBuildAssetTestFile(t, root, "go.mod", "module example.org/test\n\ngo 1.24\n")
			writeBuildAssetTestFile(t, root, "main.go", "package main\nfunc main(){}\n")
			writeBuildAssetTestFile(t, root, "bin/app", "previous")
			bad := errors.New("failure")
			started := make(chan struct{})
			release := make(chan struct{})
			runner := func(_ string, _ appassets.Asset, phase, command string) error {
				if phase == "typecheck" {
					close(started)
					select {
					case <-release:
					case <-time.After(5 * time.Second):
						return errors.New("type check blocked compilation")
					}
				} else {
					select {
					case <-started:
					case <-time.After(5 * time.Second):
						return errors.New("bundle did not overlap type check")
					}
					if failure == "build" {
						close(release)
					}
				}
				if phase == failure {
					return bad
				}
				return nil
			}
			var cmd Cmd
			_, err := cmd.buildStarterFrontend(root, asset, runner)
			if failure != "build" {
				close(release)
				if err != nil {
					t.Fatal(err)
				}
				if current, err := appassets.Current(root, asset); err != nil || current {
					t.Fatalf("premature receipt: %v %v", current, err)
				}
				_, err = cmd.runPlainGoBuild(root, []string{"-o", "./bin/app", "."})
			}
			if failure == "" && err != nil || failure != "" && !errors.Is(err, bad) {
				t.Fatalf("unexpected build result: %v", err)
			}
			binary, err := os.ReadFile(filepath.Join(root, "bin", "app"))
			if err != nil || (string(binary) == "previous") != (failure != "") {
				t.Fatalf("incorrect binary publication: %v", err)
			}
			if current, err := appassets.Current(root, asset); err != nil || current != (failure == "") {
				t.Fatalf("receipt after build: %v %v", current, err)
			}
		})
	}
}

// TestStarterBuildRespectsCustomScripts protects projects that attach side effects to otherwise standard commands.
func TestStarterBuildRespectsCustomScripts(t *testing.T) {
	root := t.TempDir()
	for _, extra := range []string{`"postbuild-only":"custom"`, `"pretypecheck":"custom"`, `"postbuild":"custom"`} {
		writeBuildAssetTestFile(t, root, "frontend/package.json", `{"scripts":{"build":"vue-tsc --noEmit && vite build","typecheck":"vue-tsc --noEmit","build-only":"vite build",`+extra+`}}`)
		if canSplitStarterBuild(filepath.Join(root, "frontend")) {
			t.Fatalf("split build with %s", extra)
		}
	}
}

// TestReactBuildOrder keeps referenced projects and emitting compilers ahead of Vite.
func TestReactBuildOrder(t *testing.T) {
	dir := t.TempDir()
	writeBuildAssetTestFile(t, dir, "package.json", `{"scripts":{"build":"tsc -b && vite build","typecheck":"tsc -b","build-only":"vite build"}}`)
	for _, config := range []string{"", `{}`, `{"compilerOptions":{"noEmit":true},"references":[{"path":"./ui"}]}`, `{"compilerOptions":{"noEmit":true},"extends":"./base.json"}`} {
		if config != "" {
			writeBuildAssetTestFile(t, dir, "tsconfig.json", config)
		}
		if canSplitStarterBuild(dir) {
			t.Fatalf("split potentially emitting TypeScript build with config %q", config)
		}
	}
}

// TestDevTemplAssetSelection keeps a live edit local to the App that embeds the changed CSS.
func TestDevTemplAssetSelection(t *testing.T) {
	root := t.TempDir()
	t.Setenv("FORJ_APP", "admin")
	p := Pipeline{prepareAssets: func(_ string, assets []appassets.Asset) (string, error) {
		if len(assets) != 1 || assets[0].App != "admin" || assets[0].Name != "frontend" || !assets[0].Templ || !assets[0].SkipInstall {
			t.Fatalf("unexpected dev assets: %#v", assets)
		}
		return "built", nil
	}}
	writeBuildAssetTestFile(t, root, ".goforj.yml", "dev: [")
	if _, err := p.prepareTemplAssets(root); err == nil {
		t.Fatal("malformed project configuration accepted")
	}
	config := `render:
  starter_kit: templ_htmx
apps:
  admin:
    starter_kit: templ_htmx
dev:
  apps:
    app:
      spas:
        frontend: ./cmd/app/frontend
    admin:
      spas:
        dashboard: ./cmd/admin/dashboard
`
	writeBuildAssetTestFile(t, root, ".goforj.yml", config)
	if status, err := p.prepareTemplAssets(root); err != nil || status != "" {
		t.Fatalf("unrelated assets: %q, %v", status, err)
	}
	writeBuildAssetTestFile(t, root, ".goforj.yml", config+"        frontend: ./cmd/admin/frontend\n")
	if status, err := p.prepareTemplAssets(root); err != nil || status != "built" {
		t.Fatalf("templ asset: %q, %v", status, err)
	}
}

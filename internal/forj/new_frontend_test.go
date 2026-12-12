package forj

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"goforj.dev/internal/appassets"
	"goforj.dev/project"
)

// newFrontendFixture pairs the shipped Vue manifests with a local npm stand-in.
func newFrontendFixture(t *testing.T, script string) (*project.Config, string) {
	t.Helper()
	config, dir := devStarterFixture(t)
	for _, name := range []string{"package.json", "package-lock.json"} {
		data, err := templatesFS.ReadFile("starter-kits/vue/frontend/" + name)
		if err != nil {
			t.Fatal(err)
		}
		writeDevSPAReceiptTestFile(t, ".", filepath.Join(dir, name), string(data))
	}
	npm := filepath.Join(filepath.SplitList(os.Getenv("PATH"))[0], "npm")
	if err := os.WriteFile(npm, []byte("#!/bin/sh\nset -e\necho \"$1\" >> \"$CALLS\"\n"+script+"\n"), 0755); err != nil {
		t.Fatal(err)
	}
	return config, dir
}

// TestNewFrontendHandoff ensures the first dev build can skip installation once, but still needs to bundle.
func TestNewFrontendHandoff(t *testing.T) {
	config, dir := newFrontendFixture(t, `mkdir -p node_modules/vite; touch node_modules/.package-lock.json node_modules/vite/index.js`)
	if !installNewFrontend(t.Context(), ".", project.StarterKitVue) {
		t.Fatal("install failed")
	}
	if _, ok := starterBuildJob(config, config.Dev.Pre); !ok {
		t.Fatal("first dev build ignored fresh dependencies")
	}
	if installNewFrontend(t.Context(), ".", project.StarterKitVue) {
		t.Fatal("reinstalled over existing dependencies")
	}
	if data, err := os.ReadFile("calls"); err != nil || string(data) != "ci\n" {
		t.Fatalf("npm calls %q: %v", data, err)
	}
	writeDevSPAReceiptTestFile(t, ".", filepath.Join(dir, "vite.config.ts"), "export default {}")
	t.Setenv("APP_NAME", "edited")
	asset := newFrontendAsset()
	if currentDevFrontend(asset) {
		t.Fatal("install alone marked dist as built")
	}
	if !appassets.TakeInstall(".", asset) || appassets.TakeInstall(".", asset) {
		t.Fatal("expected exactly one use")
	}
	if _, ok := starterBuildJob(config, config.Dev.Pre); ok {
		t.Fatal("used first-build path again")
	}
}

// TestNewFrontendChanges requires npm to recheck edited dependencies even if installation succeeded.
func TestNewFrontendChanges(t *testing.T) {
	for _, path := range []string{"package.json", "package-lock.json", "node_modules/vite/index.js", ".npmrc", "NODE_ENV"} {
		t.Run(path, func(t *testing.T) {
			_, dir := newFrontendFixture(t, `mkdir -p node_modules/vite; touch node_modules/.package-lock.json node_modules/vite/index.js`)
			if !installNewFrontend(t.Context(), ".", project.StarterKitVue) {
				t.Fatal("install failed")
			}
			if path == "NODE_ENV" {
				t.Setenv("NODE_ENV", "changed")
			} else {
				writeDevSPAReceiptTestFile(t, ".", filepath.Join(dir, path), "changed")
			}
			if appassets.TakeInstall(".", newFrontendAsset()) || newFrontendInstalled(".") {
				t.Fatal("retained a stale installation")
			}
		})
	}
}

// TestNewFrontendFallback keeps failed or modified installs out of the fast path.
func TestNewFrontendFallback(t *testing.T) {
	for name, script := range map[string]string{
		"failed":                    "mkdir node_modules; exit 1",
		"npm config during install": "mkdir node_modules; touch node_modules/.package-lock.json ../.npmrc",
		"incomplete":                "exit 0",
		"edited during install":     "mkdir node_modules; touch node_modules/.package-lock.json; echo changed > ../package-lock.json",
		"edited before install":     "exit 0",
	} {
		t.Run(name, func(t *testing.T) {
			_, dir := newFrontendFixture(t, script)
			if name == "edited before install" {
				writeDevSPAReceiptTestFile(t, ".", filepath.Join(dir, "package.json"), "{}")
			}
			if installNewFrontend(t.Context(), ".", project.StarterKitVue) || newFrontendInstalled(".") {
				t.Fatal("published invalid dependencies")
			}
			if _, err := os.Stat(filepath.Join(dir, "node_modules")); !os.IsNotExist(err) {
				t.Fatal("published a partial installation")
			}
			if paths, _ := filepath.Glob(filepath.Join(dir, ".forj-npm-*")); len(paths) > 0 {
				t.Fatal("left a staging directory")
			}
			if name == "edited before install" {
				if _, err := os.Stat("calls"); !os.IsNotExist(err) {
					t.Fatal("ran npm on owner files")
				}
			}
		})
	}
}

// TestNewFrontendCancellation prevents a cancelled render from leaving a usable installation receipt.
func TestNewFrontendCancellation(t *testing.T) {
	newFrontendFixture(t, "exit 0")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if installNewFrontend(ctx, ".", project.StarterKitVue) || newFrontendInstalled(".") {
		t.Fatal("cancelled install published a receipt")
	}
	if _, err := os.Stat("calls"); !os.IsNotExist(err) {
		t.Fatal("ran npm after cancellation")
	}
}

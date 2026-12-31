package deploy

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// writeOverrideInput creates dependency fixtures without touching the checkout.
func writeOverrideInput(t *testing.T, dir, name, body string) {
	t.Helper()
	full := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}

// TestSourceOverrideRecovery exercises CI checkouts without private configuration,
// including the first retry before a host has an active release.
func TestSourceOverrideRecovery(t *testing.T) {
	for _, action := range []string{"reuse", "pending first deploy", "replace", "withdraw", "incomplete replacement"} {
		t.Run(action, func(t *testing.T) {
			t.Chdir(t.TempDir())
			const override = "services:\n  app:\n    env_file: operator.env\n"
			dir := filepath.Join("deploy", "production")
			env := []byte("KEY=original\n")
			files := overrideFiles{"operator.env": {Data: []byte("MARKER=host")}}
			h := hostDeployment{destination: destination{name: "production"}}
			h.record.Environment = env
			h.record.Override, h.record.Files = []byte(override), files
			h.record.History.Active.Project = "shop-production"
			h.record.Pending = &pendingRelease{Environment: []byte("KEY=unconfirmed\n")}
			expected := settingsDigest(env, []byte(override), files)
			switch action {
			case "pending first deploy":
				h.record = hostRecord{Pending: &pendingRelease{Environment: env, Override: []byte(override), Files: files}}
			case "replace":
				writeOverrideInput(t, dir, "compose.override.yaml", override)
				writeOverrideInput(t, dir, "operator.env", "MARKER=new")
				expected = settingsDigest(env, []byte(override), overrideFiles{"operator.env": {Data: []byte("MARKER=new")}})
			case "withdraw":
				writeOverrideInput(t, dir, "compose.override.yaml", "")
				expected = settingsDigest(env, nil, nil)
			case "incomplete replacement":
				writeOverrideInput(t, dir, "compose.override.yaml", override)
				if err := h.sourceInputs(""); err == nil || !strings.Contains(err.Error(), "operator.env") {
					t.Fatalf("accepted a replacement missing a required file: %v", err)
				}
				return
			}
			if err := h.sourceInputs(""); err != nil {
				t.Fatal(err)
			}
			defer h.work.close()
			actual, err := h.work.inputs()
			if err != nil || actual != expected {
				t.Fatalf("unexpected release settings %s, want %s: %v", actual, expected, err)
			}
			restored, err := os.ReadFile(filepath.Join(h.work.dir, "operator.env"))
			if action == "withdraw" {
				if !os.IsNotExist(err) {
					t.Fatalf("withdrawn dependency survived: %v", err)
				}
			} else if err != nil || string(restored) != string(h.work.files["operator.env"].Data) {
				t.Fatalf("incomplete private workspace: %v", err)
			}
		})
	}
}

// TestOverrideFilesRoundTrip covers Compose forms and a fresh operator workspace.
func TestOverrideFilesRoundTrip(t *testing.T) {
	dir := t.TempDir()
	expected := overrideFiles{
		"worker.env":            {Data: []byte("WORKER=1\n")},
		".env.extra":            {Data: []byte("EXTRA=2\n")},
		"config/settings.yml":   {Data: []byte("enabled: true\n")},
		"secrets/password":      {Data: []byte("example")},
		"sidecar/Dockerfile":    {Data: []byte("FROM scratch\n")},
		"sidecar/Customfile":    {Data: []byte("FROM scratch\n")},
		"sidecar/files/config":  {Data: []byte("config")},
		"sidecar/.dockerignore": {Data: []byte("private\n")},
		"shared/message":        {Data: []byte("hello")},
		"sidecar/run.sh":        {Data: []byte("#!/bin/sh\necho ready\n"), Executable: true},
	}
	for name, body := range expected {
		writeOverrideInput(t, dir, name, string(body.Data))
		if body.Executable {
			if err := os.Chmod(filepath.Join(dir, name), 0755); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, name := range []string{".env", "unrelated", "sidecar/.env", "sidecar/.env.extra", "sidecar/private/key", "sidecar/.git/config"} {
		writeOverrideInput(t, dir, name, "never serialize")
	}
	override := []byte(`services:
  worker:
    env_file:
      - .env
      - worker.env
      - path: absent.env
        required: false
      - path: .env.extra
        required: true
    ports: !override ["127.0.0.1:9000:9000"]
    volumes: ["/srv/data:/data"]
    build:
      context: ./sidecar
      dockerfile: Customfile
      additional_contexts:
        shared: ./shared
        service: service:worker
  other:
    env_file: worker.env
    build: https://example.invalid/context.git
configs:
  settings:
    file: ./config/settings.yml
secrets:
  password:
    file: secrets/password
`)
	got, err := collectOverrideFiles(dir, override)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, expected) {
		t.Fatalf("files = %#v, want %#v", got, expected)
	}
	restored := t.TempDir()
	if err := got.restore(restored); err != nil {
		t.Fatal(err)
	}
	for name, want := range expected {
		body, err := os.ReadFile(filepath.Join(restored, name))
		if err != nil || string(body) != string(want.Data) {
			t.Fatalf("restored %s = %q, %v", name, body, err)
		}
		info, err := os.Stat(filepath.Join(restored, name))
		mode := os.FileMode(0600)
		if want.Executable {
			mode = 0700
		}
		if err != nil || info.Mode().Perm() != mode {
			t.Fatalf("permissions %s: %v, %v", name, info, err)
		}
	}
	if err := got.restore(restored); err != nil {
		t.Fatalf("repeated restore: %v", err)
	}
}

// TestOverrideFilesRejectDependencies prevents accidental client-side disclosure.
func TestOverrideFilesRejectDependencies(t *testing.T) {
	for _, name := range []string{"../outside", "nested/../outside", "/etc/passwd", "${INPUT}", "private/key", ".git/config", "compose.yaml", "compose.override.yaml", "forj.deploy.yml", "image-deadbeef/app", "C:/secret", `dir\secret`, ".env"} {
		t.Run(name, func(t *testing.T) {
			_, err := collectOverrideFiles(t.TempDir(), []byte("configs:\n  example:\n    file: '"+name+"'\n"))
			if err == nil {
				t.Fatal("unsafe input accepted")
			}
		})
	}
	for _, override := range []string{
		"services: {web: {build: .}}",
		"services: {web: {build: {dockerfile_inline: FROM scratch}}}",
		"services: {web: {env_file: missing.env}}",
		"services: {web: {env_file: {path: ../secret, required: false}}}",
		"services: {web: {env_file: {required: false}}}",
		"services: {web: {extends: other}}",
		"include: other.yaml",
		"services: [invalid",
		"services: {web: {env_file: {path: [invalid]}}}",
		"services: {web: {build: []}}",
		"services: {web: {env_file: [[{path: missing}]]}}",
		"services: {web: {env_file: &cycle [*cycle]}}",
	} {
		t.Run(override, func(t *testing.T) {
			if _, err := collectOverrideFiles(t.TempDir(), []byte(override)); err == nil {
				t.Fatal("invalid dependency accepted")
			}
		})
	}
}

// TestOverrideFilesRejectSymlinks checks both leaf and directory traversal.
func TestOverrideFilesRejectSymlinks(t *testing.T) {
	for _, name := range []string{"link", "linked/file", "context/link"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			outside := t.TempDir()
			writeOverrideInput(t, outside, "file", "private")
			writeOverrideInput(t, dir, "context/file", "regular")
			if err := os.Symlink(filepath.Join(outside, "file"), filepath.Join(dir, "link")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, filepath.Join(dir, "linked")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(dir, "context/file"), filepath.Join(dir, "context/link")); err != nil {
				t.Fatal(err)
			}
			if _, err := collectOverrideFiles(dir, []byte("services:\n  web:\n    env_file: "+name)); err == nil {
				t.Fatal("symlink accepted")
			}
			if _, err := collectOverrideFiles(dir, []byte("services: {web: {build: context}}")); err == nil {
				t.Fatal("symlink in build context accepted")
			}
		})
	}
}

// TestOverrideFilesValidate rejects host paths without consulting host YAML.
func TestOverrideFilesValidate(t *testing.T) {
	for _, files := range []overrideFiles{
		{"../escape": {Data: []byte("bad")}},
		{"./safe": {Data: []byte("ambiguous")}},
		{"safe//file": {}},
		{".env": {}},
		{"safe": {}, "safe/file": {}},
		{"Safe": {}, "safe/file": {}},
		{"Safe": {}, "safe": {}},
		{"COMPOSE.YAML": {}},
		{"compose.yaml.": {}},
		{"compose.yaml ": {}},
		{"large": {Data: make([]byte, overrideFilesLimit+1)}},
		{"first": {Data: make([]byte, overrideFilesLimit)}, "second": {Data: []byte("x")}},
	} {
		if err := files.validate(); err == nil {
			t.Fatalf("unsafe snapshot accepted: %d files", len(files))
		}
		dir := t.TempDir()
		if err := files.restore(dir); err == nil {
			t.Fatal("unsafe snapshot restored")
		}
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) != 0 {
			t.Fatalf("invalid restore touched workspace: %v, %v", entries, err)
		}
	}
	files := make(overrideFiles)
	for i := 0; i <= overrideFilesCount; i++ {
		files[strings.Repeat("x", i+1)] = overrideFile{}
	}
	if err := files.validate(); err == nil {
		t.Fatal("file count limit ignored")
	}
}

// TestOverrideFilesLimits enforces limits while collecting instead of only restoring.
func TestOverrideFilesLimits(t *testing.T) {
	dir := t.TempDir()
	writeOverrideInput(t, dir, "large", strings.Repeat("x", overrideFilesLimit+1))
	if _, err := collectOverrideFiles(dir, []byte("services: {web: {env_file: large}}")); err == nil {
		t.Fatal("oversized dependency accepted")
	}
	writeOverrideInput(t, dir, "first", strings.Repeat("x", overrideFilesLimit))
	writeOverrideInput(t, dir, "second", "x")
	if _, err := collectOverrideFiles(dir, []byte("services: {web: {env_file: [first, second]}}")); err == nil {
		t.Fatal("oversized aggregate accepted")
	}
}

// TestOverrideFilesRestoreRejectsDirectorySymlink prevents writes through an
// existing workspace link, including links to another directory within it.
func TestOverrideFilesRestoreRejectsDirectorySymlink(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "real"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real", filepath.Join(dir, "linked")); err != nil {
		t.Fatal(err)
	}
	files := overrideFiles{"linked/file": {Data: []byte("bad")}}
	if err := files.restore(dir); err == nil {
		t.Fatal("restored through directory symlink")
	}
	if _, err := os.Stat(filepath.Join(dir, "real/file")); !os.IsNotExist(err) {
		t.Fatalf("wrote through link: %v", err)
	}
}

// TestOverrideFilesEmptyAndAdditionalContexts covers empty overrides and named
// context list syntax without requiring the Docker CLI or a network connection.
func TestOverrideFilesEmptyAndAdditionalContexts(t *testing.T) {
	files, err := collectOverrideFiles("/does/not/exist", nil)
	if err != nil || len(files) != 0 {
		t.Fatalf("empty override: %v, %v", files, err)
	}
	dir := t.TempDir()
	writeOverrideInput(t, dir, "context/Dockerfile", "FROM scratch")
	writeOverrideInput(t, dir, "extra/file", "extra")
	override := []byte("services: {web: {build: {context: context, additional_contexts: ['extra=extra', 'remote=docker-image://alpine']}}}")
	files, err = collectOverrideFiles(dir, override)
	if err != nil || len(files) != 2 {
		t.Fatalf("named contexts: %v, %v", files, err)
	}
	files, err = collectOverrideFiles(dir, []byte("services: {web: {build: {context: https://example.invalid/repo.git, additional_contexts: {extra: extra}}}}"))
	if err != nil || len(files) != 1 {
		t.Fatalf("remote primary context: %v, %v", files, err)
	}
	for _, build := range []string{
		"{context: context, dockerfile: ../Dockerfile}",
		"{context: context, additional_contexts: [invalid]}",
		"{context: context, additional_contexts: scalar}",
		"{context: extra/file}",
	} {
		if _, err := collectOverrideFiles(dir, []byte("services: {web: {build: "+build+"}}")); err == nil {
			t.Fatalf("accepted build %s", build)
		}
	}
}

// TestOverrideFilesRestoreRejectsLeafSymlink preserves an existing link rather
// than overwriting its target or substituting a different input unexpectedly.
func TestOverrideFilesRestoreRejectsLeafSymlink(t *testing.T) {
	dir := t.TempDir()
	writeOverrideInput(t, dir, "original", "keep")
	if err := os.Symlink("original", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if err := (overrideFiles{"link": {Data: []byte("replace")}}).restore(dir); err == nil {
		t.Fatal("destination link accepted")
	}
	body, err := os.ReadFile(filepath.Join(dir, "original"))
	if err != nil || string(body) != "keep" {
		t.Fatalf("link target changed: %q, %v", body, err)
	}
}

// TestOverrideFilesEnvAnchors preserves ordinary shared env_file declarations
// while rejecting recursively expanding aliases in malformed overrides.
func TestOverrideFilesEnvAnchors(t *testing.T) {
	dir := t.TempDir()
	writeOverrideInput(t, dir, "extra.env", "EXTRA=1")
	files, err := collectOverrideFiles(dir, []byte("x-env: &env [extra.env]\nservices: {web: {env_file: *env}}"))
	if err != nil || len(files) != 1 {
		t.Fatalf("env anchor: %v, %v", files, err)
	}
}

// TestOverridePathRejectsTilde prevents Compose home expansion after restoration.
func TestOverridePathRejectsTilde(t *testing.T) {
	for _, name := range []string{"~", "~/secret", "~operator/secret", "./~/secret", "./~operator/secret"} {
		t.Run(name, func(t *testing.T) {
			if _, err := overridePath(name); err == nil {
				t.Fatal("home-relative path accepted")
			}
			if err := (overrideFiles{name: {}}).validate(); err == nil {
				t.Fatal("home-relative snapshot accepted")
			}
			if _, err := collectOverrideFiles(t.TempDir(), []byte("services: {web: {env_file: {path: '"+name+"', required: false}}}")); err == nil {
				t.Fatal("optional home-relative dependency accepted")
			}
		})
	}
}

// TestOverrideFilesBudgetDeduplicates charges each canonical input only once.
func TestOverrideFilesBudgetDeduplicates(t *testing.T) {
	dir := t.TempDir()
	writeOverrideInput(t, dir, "context/input", strings.Repeat("x", overrideFilesLimit))
	override := []byte("services: {web: {env_file: [context/input, ./context/input], build: context}}")
	files, err := collectOverrideFiles(dir, override)
	if err != nil || len(files) != 1 || len(files["context/input"].Data) != overrideFilesLimit {
		t.Fatalf("exact budget with duplicate references: %d files, %v", len(files), err)
	}
	writeOverrideInput(t, dir, "context/zero", "")
	files, err = collectOverrideFiles(dir, override)
	if err != nil || len(files) != 2 {
		t.Fatalf("empty file at byte limit: %d files, %v", len(files), err)
	}
	writeOverrideInput(t, dir, "context/extra", "x")
	if _, err := collectOverrideFiles(dir, override); err == nil || !strings.Contains(err.Error(), "exceed") {
		t.Fatalf("build and explicit references exceeded shared budget: %v", err)
	}
}

// TestOverrideFilesCountDuringCollection bounds large contexts before returning a snapshot.
func TestOverrideFilesCountDuringCollection(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < overrideFilesCount; i++ {
		writeOverrideInput(t, dir, fmt.Sprintf("context/file-%04d", i), "")
	}
	override := []byte("services: {web: {build: context, env_file: context/file-0000}}")
	files, err := collectOverrideFiles(dir, override)
	if err != nil || len(files) != overrideFilesCount {
		t.Fatalf("exact file limit: %d files, %v", len(files), err)
	}
	writeOverrideInput(t, dir, "context/overflow", "")
	if _, err := collectOverrideFiles(dir, override); err == nil || !strings.Contains(err.Error(), "too many") {
		t.Fatalf("file count limit ignored during collection: %v", err)
	}
}

// TestOverrideFilesExistingBudget includes dependencies collected by earlier passes.
func TestOverrideFilesExistingBudget(t *testing.T) {
	dir := t.TempDir()
	writeOverrideInput(t, dir, "extra", "x")
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	files := overrideFiles{"existing": {Data: make([]byte, overrideFilesLimit)}}
	if _, err := files.references(root, []byte("configs: {extra: {file: extra}}"), false); err == nil || !strings.Contains(err.Error(), "exceed") {
		t.Fatalf("existing bytes omitted from shared budget: %v", err)
	}
	if _, exists := files["extra"]; exists {
		t.Fatal("oversized dependency retained")
	}
}

// TestOverrideFilesCollectionRejectsCaseCollisions retains full snapshot validation.
func TestOverrideFilesCollectionRejectsCaseCollisions(t *testing.T) {
	dir := t.TempDir()
	writeOverrideInput(t, dir, "input", "same")
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	files := overrideFiles{"INPUT": {Data: []byte("same")}}
	if _, err := files.references(root, []byte("configs: {input: {file: input}}"), false); err == nil || !strings.Contains(err.Error(), "conflicting") {
		t.Fatalf("case collision accepted during collection: %v", err)
	}
}

// TestOverrideWellKnownAssetsRoundTrip preserves public hidden assets while excluding credentials inside them.
func TestOverrideWellKnownAssetsRoundTrip(t *testing.T) {
	dir := t.TempDir()
	expected := overrideFiles{
		"site/Dockerfile":                      {Data: []byte("FROM scratch\nCOPY . /public\n")},
		"site/.well-known/assetlinks.json":     {Data: []byte("[]\n")},
		"site/public/.well-known/security.txt": {Data: []byte("Contact: mailto:security@example.invalid\n")},
	}
	for name, body := range expected {
		writeOverrideInput(t, dir, name, string(body.Data))
	}
	for _, name := range []string{"site/.env", "site/.git/config", "site/.well-known/.env", "site/.well-known/.git/config", "site/.well-known/private/key"} {
		writeOverrideInput(t, dir, name, "private fixture")
	}
	raw := []byte("services:\n  app:\n    build: ./site\n")
	files, err := collectOverrideFiles(dir, raw)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(files, expected) {
		t.Fatalf("snapshot = %#v, want %#v", files, expected)
	}
	restored := t.TempDir()
	if err := files.restore(restored); err != nil {
		t.Fatal(err)
	}
	again, err := collectOverrideFiles(restored, raw)
	if err != nil || !reflect.DeepEqual(again, expected) {
		t.Fatalf("restored snapshot = %#v: %v", again, err)
	}
}

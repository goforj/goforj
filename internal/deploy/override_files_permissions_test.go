package deploy

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// assertOverrideMode checks access bits because Docker COPY preserves them for non-root images.
func assertOverrideMode(t *testing.T, dir, name string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != want {
		t.Fatalf("permissions for %s = %04o, want %04o", name, got, want)
	}
}

// TestOverrideBuildPermissionsRecovery exercises first deployment and recovery without adding snapshot metadata.
func TestOverrideBuildPermissionsRecovery(t *testing.T) {
	t.Chdir(t.TempDir())
	dir := filepath.Join("deploy", "production")
	raw := []byte(`services:
  worker:
    build:
      context: inputs/context
      additional_contexts: ["shared=inputs/shared"]
    env_file: inputs/context/operator.env
  other:
    env_file: inputs/shared/operator.env
`)
	for name, body := range map[string]string{
		".env":                          "APP_KEY=private\n",
		"compose.override.yaml":         string(raw),
		"inputs/context/Dockerfile":     "FROM scratch\nCOPY . /app\nUSER 65532:65532\nENTRYPOINT [\"/app/bin/run\"]\n",
		"inputs/context/bin/run":        "executable fixture",
		"inputs/context/assets/message": "public asset",
		"inputs/context/operator.env":   "CONTEXT_SECRET=private\n",
		"inputs/shared/assets/message":  "shared asset",
		"inputs/shared/operator.env":    "SHARED_SECRET=private\n",
	} {
		writeOverrideInput(t, dir, name, body)
	}
	if err := os.Chmod(filepath.Join(dir, "inputs/context/bin/run"), 0755); err != nil {
		t.Fatal(err)
	}
	h := hostDeployment{destination: destination{name: "production"}}
	if err := h.sourceInputs(""); err != nil {
		t.Fatal(err)
	}
	h.record.Environment = []byte("APP_KEY=private\n")
	h.record.Override, h.record.Files = raw, h.work.files
	h.record.History.Active.Inputs = settingsDigest(h.record.Environment, raw, h.record.Files)
	digest := h.record.History.Active.Inputs
	check := func(t *testing.T, dir string) {
		t.Helper()
		for name, mode := range map[string]os.FileMode{
			".": 0700, ".env": 0600, "compose.override.yaml": 0600, "inputs": 0700,
			"inputs/context": 0755, "inputs/context/bin": 0755, "inputs/context/bin/run": 0755,
			"inputs/context/assets": 0755, "inputs/context/assets/message": 0644,
			"inputs/context/Dockerfile": 0644, "inputs/context/operator.env": 0600,
			"inputs/shared": 0755, "inputs/shared/assets": 0755, "inputs/shared/assets/message": 0644,
			"inputs/shared/operator.env": 0600,
		} {
			assertOverrideMode(t, dir, name, mode)
		}
	}
	check(t, h.work.dir)
	if err := h.work.close(); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll("deploy"); err != nil {
		t.Fatal(err)
	}
	for _, phase := range []string{"same-host replay", "clean recovery", "private export recovery"} {
		t.Run(phase, func(t *testing.T) {
			if phase == "clean recovery" {
				data, err := json.Marshal(h.record)
				if err != nil {
					t.Fatal(err)
				}
				if strings.Contains(string(data), "buildDirectories") || strings.Contains(string(data), "buildFiles") {
					t.Fatal("permission roles leaked into persisted state")
				}
				h.record = hostRecord{}
				if err := json.Unmarshal(data, &h.record); err != nil {
					t.Fatal(err)
				}
			}
			if phase == "private export recovery" {
				exported := filepath.Join(t.TempDir(), "saved")
				if err := h.record.saveSettings(exported); err != nil {
					t.Fatal(err)
				}
				for name, mode := range map[string]os.FileMode{
					".": 0700, ".env": 0600, "compose.override.yaml": 0600,
					"inputs/context": 0700, "inputs/context/bin": 0700, "inputs/context/bin/run": 0700,
					"inputs/context/assets/message": 0600, "inputs/context/operator.env": 0600,
				} {
					assertOverrideMode(t, exported, name, mode)
				}
				files, err := collectOverrideFiles(exported, raw)
				if err != nil {
					t.Fatal(err)
				}
				h.record.Files = files
			}
			if err := h.sourceInputs(""); err != nil {
				t.Fatal(err)
			}
			defer h.work.close()
			check(t, h.work.dir)
			if got, err := h.work.inputs(); err != nil || got != digest {
				t.Fatalf("permission restoration changed settings identity: %s, %v", got, err)
			}
		})
	}
}

// TestOverrideBuildPrivateReferences prevents explicit credentials from becoming public build assets.
func TestOverrideBuildPrivateReferences(t *testing.T) {
	files := overrideFiles{
		"context/Dockerfile": {Data: []byte("FROM scratch")},
		"context/config":     {Data: []byte("private config")},
		"context/secret":     {Data: []byte("private secret"), Executable: true},
		"context/public":     {Data: []byte("public")},
		"contextual/other":   {Data: []byte("unrelated")},
	}
	raw := []byte(`services: {worker: {build: context}}
configs: {config: {file: context/config}}
secrets: {secret: {file: context/secret}}
`)
	dir := t.TempDir()
	if err := files.restore(dir); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := files.restoreInputs(dir, raw); err != nil {
			t.Fatal(err)
		}
		for name, mode := range map[string]os.FileMode{
			"context/config": 0600, "context/secret": 0700, "context/public": 0644,
			"context": 0755, "contextual": 0700, "contextual/other": 0600,
		} {
			assertOverrideMode(t, dir, name, mode)
		}
	}
}

// TestOverrideBuildRestoreRejectsInvalidDescriptor validates saved roles before touching the workspace.
func TestOverrideBuildRestoreRejectsInvalidDescriptor(t *testing.T) {
	for _, raw := range []string{
		"services: [invalid", "services: {worker: {build: absent}}",
		"services: {worker: {env_file: missing.env}}",
		"services: {worker: {build: ../escape}}",
	} {
		t.Run(raw, func(t *testing.T) {
			dir := t.TempDir()
			files := overrideFiles{"context/file": {Data: []byte("public")}}
			if err := files.restoreInputs(dir, []byte(raw)); err == nil {
				t.Fatal("invalid descriptor accepted")
			}
			entries, err := os.ReadDir(dir)
			if err != nil || len(entries) != 0 {
				t.Fatalf("invalid descriptor touched workspace: %v, %v", entries, err)
			}
		})
	}
}

// TestOverrideInlineDockerfileDedicatedContext preserves the supported inline recipe with isolated local inputs.
func TestOverrideInlineDockerfileDedicatedContext(t *testing.T) {
	dir := t.TempDir()
	writeOverrideInput(t, dir, "context/assets/message", "hello")
	raw := []byte(`services:
  worker:
    build:
      context: context
      dockerfile_inline: |
        FROM scratch
        COPY assets /assets
`)
	files, err := collectOverrideFiles(dir, raw)
	if err != nil || len(files) != 1 {
		t.Fatalf("dedicated inline Dockerfile rejected: %v, %v", files, err)
	}
	restored := t.TempDir()
	if err := files.restoreInputs(restored, raw); err != nil {
		t.Fatal(err)
	}
	assertOverrideMode(t, restored, "context/assets", 0755)
	assertOverrideMode(t, restored, "context/assets/message", 0644)
}

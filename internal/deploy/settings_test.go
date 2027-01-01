package deploy

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestDeploymentSettingsRoundTrip proves a new checkout can change one setting
// and preserve credentials and override inputs known only to the host.
func TestDeploymentSettingsRoundTrip(t *testing.T) {
	for _, withOverride := range []bool{false, true} {
		name := "generated"
		if withOverride {
			name = "override"
		}
		t.Run(name, func(t *testing.T) {
			h := fakeHost(t, "")
			record := &h.record
			record.Environment = []byte("APP_KEY=fixture-key\nDB_PASSWORD=fixture-password\nLOG_LEVEL=info\n")
			if withOverride {
				record.Override = []byte("services:\n  app:\n    env_file: config/extra.env\n")
				record.Files = overrideFiles{"config/extra.env": {Data: []byte("CUSTOM=private-override\n")}}
				record.History.Active.Binding = strings.Replace(record.History.Active.Binding, "[compose.yaml]", "[compose.yaml, compose.override.yaml]", 1)
			}
			record.History.Active.Inputs = settingsDigest(record.Environment, record.Override, record.Files)
			writeFakeHost(t, h)
			dir := filepath.Join(t.TempDir(), "private settings")
			cmd := SettingsCmd{Out: dir}
			out, notice, err := captureUseOutput(t, func() error { return cmd.Run(t.Context()) })
			if err != nil || out != "" || !strings.Contains(notice, h.project) || !strings.Contains(notice, "fixture") {
				t.Fatalf("settings export %q, %q, %v", out, notice, err)
			}
			exported, err := filepath.EvalSymlinks(filepath.Join(dir, ".env"))
			if err != nil || !strings.Contains(notice, "forj deploy --target production --env-file '"+exported+"' --dry-run") {
				t.Fatalf("missing a quoted offline preview: %v, %s", err, notice)
			}
			if strings.Contains(notice, "fixture-key") || strings.Contains(notice, "fixture-password") || strings.Contains(notice, "private-override") {
				t.Fatal("the settings receipt printed a private value")
			}
			if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0700 {
				t.Fatalf("expected private directory, got %v, %v", info, err)
			}
			inputs := map[string][]byte{".env": record.Environment}
			if withOverride {
				inputs["compose.override.yaml"] = record.Override
				inputs["config/extra.env"] = record.Files["config/extra.env"].Data
			}
			for path, want := range inputs {
				file := filepath.Join(dir, path)
				data, err := os.ReadFile(file)
				if err != nil || !bytes.Equal(data, want) {
					t.Fatalf("incorrect saved file %s, %v", path, err)
				}
				if info, err := os.Stat(file); err != nil || info.Mode().Perm() != 0600 {
					t.Fatalf("expected private file %s, %v", path, err)
				}
			}
			if calls, err := os.ReadFile("docker.log"); err != nil || strings.Contains(string(calls), "volume create") || strings.Contains(string(calls), "dd iflag=fullblock") {
				t.Fatalf("export should read only the record, %v", err)
			}
			edited := bytes.Replace(record.Environment, []byte("info"), []byte("debug"), 1)
			envFile := filepath.Join(dir, ".env")
			if err := os.WriteFile(envFile, edited, 0600); err != nil {
				t.Fatal(err)
			}
			if err := cmd.Run(t.Context()); err == nil || !strings.Contains(err.Error(), "already exists") {
				t.Fatalf("overwriting an existing copy returned %v", err)
			}
			if err := h.sourceInputs(envFile); err != nil {
				t.Fatal(err)
			}
			defer h.work.close()
			if got, err := h.work.inputs(); err != nil || got != settingsDigest(edited, record.Override, record.Files) {
				t.Fatalf("lost saved settings during redeployment, %v", err)
			}
		})
	}
}

// TestSettingsDestination refuses implicit output and private copies in a checkout.
func TestSettingsDestination(t *testing.T) {
	fakeHost(t, "")
	dir := t.TempDir()
	writeOverrideInput(t, dir, ".git", "gitdir: ../worktree")
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	for _, out := range []string{"", "-", "settings", dir, link, filepath.Join(dir, ".git", "child"), filepath.Join(dir, "settings"), filepath.Join(link, "settings"), filepath.Join(dir, "missing", "settings")} {
		if err := (&SettingsCmd{Out: out}).Run(t.Context()); err == nil || !strings.Contains(err.Error(), "--out") {
			t.Fatalf("unexpected result for %q: %v", out, err)
		}
	}
	if _, err := os.Stat("docker.log"); !os.IsNotExist(err) {
		t.Fatal("invalid output path contacted Docker")
	}
}

// TestSettingsDestinationTaken preserves a directory created while the host was being read.
func TestSettingsDestinationTaken(t *testing.T) {
	h := fakeHost(t, "")
	dir, err := settingsDestination(filepath.Join(t.TempDir(), "saved"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := h.record.saveSettings(dir); err == nil || !strings.Contains(err.Error(), "--out") {
		t.Fatalf("concurrent create returned %v", err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) > 0 {
		t.Fatalf("changed the other directory: %v, %v", entries, err)
	}
}

// TestUnsafeSettingsSnapshot keeps unfinished and foreign inputs out of recovery copies.
func TestUnsafeSettingsSnapshot(t *testing.T) {
	for _, scenario := range []string{"pending", "different daemon", "changed settings", "symlink", "invalid file"} {
		t.Run(scenario, func(t *testing.T) {
			h := fakeHost(t, "")
			dir := filepath.Join(t.TempDir(), "saved")
			switch scenario {
			case "pending":
				h.record.Pending = &pendingRelease{Release: h.record.History.Active, Environment: h.record.Environment}
			case "different daemon":
				t.Setenv("FORJ_FAKE_DAEMON", "other")
			case "changed settings":
				h.record.Environment = []byte("KEY=private\n")
			case "symlink":
				dest := t.TempDir()
				if err := os.Symlink(dest, dir); err != nil {
					t.Fatal(err)
				}
				defer func() {
					if entries, err := os.ReadDir(dest); err != nil || len(entries) != 0 {
						t.Fatal("used an existing symlink")
					}
				}()
			case "invalid file":
				h.record.Files = overrideFiles{"../outside": {}}
				h.record.History.Active.Inputs = settingsDigest(h.record.Environment, nil, h.record.Files)
			}
			writeFakeHost(t, h)
			run := func() error {
				if scenario == "invalid file" {
					return h.record.saveSettings(dir)
				}
				return (&SettingsCmd{Target: h.name, Out: dir}).Run(t.Context())
			}
			out, notice, err := captureUseOutput(t, run)
			if err == nil || out != "" || notice != "" || strings.Contains(err.Error(), "KEY=private") {
				t.Fatalf("unsafe export returned %q, %q, %v", out, notice, err)
			}
			if info, err := os.Lstat(dir); scenario == "symlink" {
				if err != nil || info.Mode()&os.ModeSymlink == 0 {
					t.Fatal("replaced or removed the existing symlink")
				}
			} else if !os.IsNotExist(err) {
				t.Fatal("partial settings directory survived failure")
			}
		})
	}
}

// TestFirstDeploymentSettingsRecovery keeps generated credentials available
// even when the original checkout disappears before the first migration succeeds.
func TestFirstDeploymentSettingsRecovery(t *testing.T) {
	h := fakeHost(t, "")
	const private = "APP_KEY=generated-key\nFORJ_APP_APP_DB_PASSWORD=generated-password\n"
	p := &pendingRelease{
		Release:     h.record.History.Active,
		Environment: []byte(private),
		Override:    []byte("services:\n  app:\n    env_file: config/extra.env\n"),
		Files:       overrideFiles{"config/extra.env": {Data: []byte("EXTRA=private\n")}},
	}
	p.Release.Binding = strings.Replace(p.Release.Binding, "[compose.yaml]", "[compose.yaml, compose.override.yaml]", 1)
	p.Release.Inputs = settingsDigest(p.Environment, p.Override, p.Files)
	h.record.Pending = p
	h.record.Environment = nil
	h.record.History = deploymentHistory{}
	writeFakeHost(t, h)
	dir := filepath.Join(t.TempDir(), "saved")
	save := func() error { return (&SettingsCmd{Target: h.name, Out: dir}).Run(t.Context()) }
	out, notice, err := captureUseOutput(t, save)
	if err != nil || out != "" || !strings.Contains(notice, "pending first deployment") || strings.Contains(notice, "generated-") {
		t.Fatalf("invalid pending export receipt: %q, %v", notice, err)
	}
	if !strings.Contains(notice, "deploy:status --target production") || !strings.Contains(notice, "forj deploy --target production --env-file ") || !strings.HasSuffix(notice, " --dry-run\n") {
		t.Fatalf("missing recovery checks before applying settings: %s", notice)
	}
	if !strings.Contains(h.firstReleaseHint(), "deploy:settings --target production --out DIR") {
		t.Fatalf("missing pending recovery hint: %s", h.firstReleaseHint())
	}
	for name, want := range map[string]string{".env": private, "compose.override.yaml": string(p.Override), "config/extra.env": "EXTRA=private\n"} {
		path := filepath.Join(dir, name)
		got, err := os.ReadFile(path)
		info, statErr := os.Stat(path)
		if err != nil || statErr != nil || info.Mode().Perm() != 0600 || string(got) != want {
			t.Fatalf("incorrect private input %s: %v, %v", name, err, statErr)
		}
	}
	edited := private + "REQUIRED_SETTING=corrected\n"
	envFile := filepath.Join(dir, ".env")
	if err := os.WriteFile(envFile, []byte(edited), 0600); err != nil {
		t.Fatal(err)
	}
	if err := h.sourceInputs(envFile); err != nil {
		t.Fatal(err)
	}
	defer h.work.close()
	got, err := os.ReadFile(filepath.Join(h.work.dir, ".env"))
	if err != nil || string(got) != edited || string(h.work.files["config/extra.env"].Data) != "EXTRA=private\n" {
		t.Fatal("retry lost generated credentials or pending Compose inputs")
	}
	dir = filepath.Join(t.TempDir(), "rejected")
	p.Environment = []byte("APP_KEY=unexpected\n")
	writeFakeHost(t, h)
	if err := save(); err == nil || !strings.Contains(err.Error(), "differ") {
		t.Fatalf("accepted changed pending credentials: %v", err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("failed verification wrote private settings")
	}
}

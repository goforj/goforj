package deploy

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"goforj.dev/internal/compose"
	"goforj.dev/internal/testkit"
)

// TestManagedRuntimeMounts distinguishes paths Compose consumes while building
// from files the Docker host must still be able to read after a restart.
func TestManagedRuntimeMounts(t *testing.T) {
	for _, tc := range []struct{ name, body, want string }{
		{"empty", "", ""},
		{"malformed", "services: [", "valid Compose document"},
		{"named and anonymous", "services: {app: {volumes: [data:/data, /cache]}}", ""},
		{"host path", "services: {app: {volumes: !override ['/srv/shop/settings:/config:ro']}}", ""},
		{"long host path", "services: {app: {volumes: [{type: bind, source: /srv/app, target: /data}]}}", ""},
		{"long volumes", "services: {app: {volumes: [{type: volume, source: data, target: /data}, {type: tmpfs, target: /logs}]}}", ""},
		{"short bind", "services: {app: {volumes: ['./private:/config:ro']}}", "services.app.volumes"},
		{"parent", "services: {app: {volumes: ['../private:/config']}}", "absolute path"},
		{"home", "services: {app: {volumes: ['~/private:/config']}}", "absolute path"},
		{"drive path", "services: {app: {volumes: ['C:\\private:/config']}}", "absolute path"},
		{"drive forward slash", "services: {app: {volumes: ['C:/private:/config']}}", "absolute path"},
		{"short named volume", "services: {app: {volumes: ['v:/data:ro']}}", ""},
		{"variable", "services: {app: {volumes: ['${INPUT}:/config']}}", "absolute path"},
		{"dynamic type", "services: {app: {volumes: [{type: '${KIND}', source: data, target: /data}]}}", "absolute path"},
		{"alias", "x-volume: &bind {type: bind, source: ./file, target: /config}\nservices: {api: {volumes: [*bind]}}", "services.api.volumes"},
		{"malformed volume", "services: {app: {volumes: [true]}}", "services.app.volumes"},
		{"config", "configs: {cfg: {file: settings.yml}}\nservices: {app: {configs: [cfg]}}", "services.app.configs"},
		{"long secret", "secrets: {key: {file: sample}}\nservices: {worker: {secrets: [{source: key, target: api}]}}", "services.worker.secrets"},
		{"dynamic resource", "secrets: {key: {file: sample}}\nservices: {app: {secrets: ['${KEY}']}}", "services.app.secrets"},
		{"inline config", "configs: {cfg: {content: hello}}\nservices: {app: {configs: [cfg]}}", ""},
		{"build secret", "secrets: {token: {file: sample}}\nservices: {app: {build: {context: ./build, secrets: [token]}, env_file: settings.env}}", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := checkManagedMounts([]byte(tc.body))
			if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("mount check = %v, wanted %q", err, tc.want)
			}
		})
	}
}

// TestManagedMountPreview rejects the same nonportable input before a guided
// installation or a CI build, without restricting operator-run portable bundles.
func TestManagedMountPreview(t *testing.T) {
	writePreviewFixture(t, "cli, web_api")
	dir := filepath.Join("deploy", "production")
	writeOverrideInput(t, dir, "compose.override.yaml", "services: {app: {volumes: ['./local:/data']}}")
	c := Cmd{Target: "production", Host: "ops@shop.test", Provision: true, DryRun: true}
	if err := c.Run(t.Context()); err == nil || !strings.Contains(err.Error(), "services.app.volumes") {
		t.Fatalf("preview did not explain the runtime mount: %v", err)
	}
	h := hostDeployment{destination: destination{name: "production"}}
	if err := h.sourceInputs(""); err == nil || !strings.Contains(err.Error(), "absolute path") || h.work != nil {
		t.Fatalf("CI prepared a release with a temporary bind: %v", err)
	}
	if _, err := planDeployment(); err != nil {
		t.Fatalf("portable render: %v", err)
	}
}

// TestSavedMountRecovery preserves the ability to inspect an earlier preview's
// saved override, stop the App and deploy a corrected configuration.
func TestSavedMountRecovery(t *testing.T) {
	h := liveHostFixture(t)
	h.record.Override = []byte("services: {app: {volumes: ['./local:/data']}}")
	h.record.History.Active.Binding = strings.Replace(h.record.History.Active.Binding, "[compose.yaml]", "[compose.yaml, compose.override.yaml]", 1)
	h.record.History.Active.Inputs = settingsDigest(h.record.Environment, h.record.Override, nil)
	writeFakeHost(t, h)
	if err := h.sourceInputs(""); err == nil || !strings.Contains(err.Error(), "absolute path") {
		t.Fatalf("fresh checkout reused invalid mount: %v", err)
	}
	raw := testkit.CaptureStdout(t, func() {
		if err := (&StatusCmd{Target: h.name, JSON: true}).Run(t.Context()); err != nil {
			t.Fatal(err)
		}
	})
	var status deploymentStatus
	if err := json.Unmarshal([]byte(raw), &status); err != nil || status.RollbackAvailable || !strings.Contains(status.RollbackReason, "absolute path") {
		t.Fatalf("missing recovery advice: %s, %v", raw, err)
	}
	if err := (&RollbackCmd{Target: h.name, NoInteraction: true}).Run(t.Context()); err == nil || !strings.Contains(err.Error(), "absolute path") {
		t.Fatalf("unexpected rollback: %v", err)
	}
	export := filepath.Join(t.TempDir(), "settings")
	if err := (&SettingsCmd{Target: h.name, Out: export}).Run(t.Context()); err != nil {
		t.Fatalf("cannot export saved override for repair: %v", err)
	}
	saved, err := os.ReadFile(filepath.Join(export, "compose.override.yaml"))
	if err != nil || string(saved) != string(h.record.Override) {
		t.Fatalf("override missing from settings export: %v", err)
	}
	ctx := compose.WithDockerContext(t.Context(), "fixture")
	for _, verb := range []string{"start", "restart", "up"} {
		if _, err := h.runtime(ctx, h.managedCommand([]string{verb}, true, true), io.Discard); err == nil || !strings.Contains(err.Error(), "absolute path") {
			t.Fatalf("did not reject %s: %v", verb, err)
		}
	}
	if _, err := os.Stat("changes"); !os.IsNotExist(err) {
		t.Fatalf("started services with a client mount: %v", err)
	}
	for _, verb := range []string{"stop", "down"} {
		if _, err := h.runtime(ctx, h.managedCommand([]string{verb}, true, true), io.Discard); err != nil {
			t.Fatalf("cannot %s with an old mount: %v", verb, err)
		}
	}
	writeOverrideInput(t, filepath.Join("deploy", h.name), "compose.override.yaml", "services: {app: {volumes: ['/srv/data:/data']}}")
	if err := h.sourceInputs(""); err != nil {
		t.Fatal(err)
	}
	defer h.work.close()
}

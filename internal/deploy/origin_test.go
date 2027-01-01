package deploy

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"goforj.dev/internal/compose"
	"gopkg.in/yaml.v3"
)

// originInput creates operator-owned inputs without generating deployment state.
func originInput(t *testing.T, name, value string) {
	t.Helper()
	path := filepath.Join(deploymentDir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(value), 0600); err != nil {
		t.Fatal(err)
	}
}

// originPlan exercises the real planner instead of constructing an environment map.
func originPlan(t *testing.T, domain string) *deploymentPlan {
	t.Helper()
	p, err := planDeployment()
	if err != nil {
		t.Fatal(err)
	}
	if err := p.configureRouting(Cmd{Domain: domain}); err != nil {
		t.Fatal(err)
	}
	return p
}

// TestManagedOriginLifecycle keeps generated defaults out of private settings,
// while saved and pending releases retain their own origin during recovery.
func TestManagedOriginLifecycle(t *testing.T) {
	writePreviewFixture(t, "cli, web_api")
	if err := os.WriteFile(".goforj.yml", []byte("project_name: Shop\nmodule_name: example.com/shop\nrender:\n  components: [cli, web_api]\napps:\n  invoices:\n    components: [cli, web_api]\n"), 0600); err != nil {
		t.Fatal(err)
	}
	p := originPlan(t, "shop.example.com")
	if err := os.MkdirAll(deploymentDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := p.render(); err != nil {
		t.Fatal(err)
	}
	settings, err := os.ReadFile(filepath.Join(deploymentDir, ".env"))
	if err != nil || hasAppURL(settings) {
		t.Fatalf("generated origin entered private settings: %v", err)
	}
	first, err := os.ReadFile(filepath.Join(deploymentDir, "compose.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if got := p.Services["app"]["environment"].(map[string]string)["APP_URL"]; got != "https://shop.example.com" {
		t.Fatalf("first origin = %q", got)
	}
	if _, found := p.Services["invoices"]["environment"].(map[string]string)["APP_URL"]; found {
		t.Fatal("managed origin entered a named App")
	}
	changed := originPlan(t, "new.example.com")
	if got := changed.Services["app"]["environment"].(map[string]string)["APP_URL"]; got != "https://new.example.com" {
		t.Fatalf("changed origin = %q", got)
	}
	manifest, err := yaml.Marshal(changed.deploymentStack)
	if err != nil {
		t.Fatal(err)
	}
	record := hostRecord{Environment: settings, History: deploymentHistory{Active: deploymentRelease{Domain: p.Domain, Manifest: string(first)}}}
	record.Pending = &pendingRelease{Release: deploymentRelease{Domain: changed.Domain, Manifest: string(manifest)}, Environment: settings}
	record.promote()
	for _, tc := range []struct {
		release deploymentRelease
		want    string
	}{{record.History.Active, "https://new.example.com"}, {record.History.Previous, "https://shop.example.com"}} {
		stack, err := tc.release.ingressStack()
		if err != nil {
			t.Fatal(err)
		}
		if got := stack.Services["app"]["environment"].(map[string]string)["APP_URL"]; got != tc.want {
			t.Fatalf("saved release origin = %q, want %q", got, tc.want)
		}
	}
	withdrawn := originPlan(t, "")
	if _, found := withdrawn.Services["app"]["environment"].(map[string]string)["APP_URL"]; found {
		t.Fatal("deployment after withdrawal retained generated origin")
	}
	current, err := os.ReadFile(filepath.Join(deploymentDir, ".env"))
	if err != nil || string(current) != string(settings) {
		t.Fatalf("origin planning changed private settings: %v", err)
	}
}

// TestManagedOriginPendingInputs uses host snapshots on first-deploy retry,
// including explicit origins in restored operator files from another checkout.
func TestManagedOriginPendingInputs(t *testing.T) {
	for _, tc := range []struct {
		name     string
		explicit bool
	}{{"generated", false}, {"explicit service origin", true}} {
		t.Run(tc.name, func(t *testing.T) {
			writePreviewFixture(t, "cli, web_api")
			pending := &pendingRelease{Environment: []byte("APP_KEY=private\n")}
			if tc.explicit {
				pending.Override = []byte("services: {app: {env_file: operator.env}}")
				pending.Files = overrideFiles{"operator.env": {Data: []byte("APP_URL=https://frontend.example.com\n")}}
			}
			h := hostDeployment{destination: destination{name: "production"}, record: hostRecord{Pending: pending}}
			if err := h.sourceInputs(""); err != nil {
				t.Fatal(err)
			}
			defer h.work.close()
			p, err := planTargetInputs(".", "production", h.work, "")
			if err != nil {
				t.Fatal(err)
			}
			if err := p.configureRouting(Cmd{Domain: "shop.example.com"}); err != nil {
				t.Fatal(err)
			}
			got, generated := p.Services["app"]["environment"].(map[string]string)["APP_URL"]
			if generated == tc.explicit || !tc.explicit && got != "https://shop.example.com" {
				t.Fatalf("pending settings origin = %q, generated = %t", got, generated)
			}
			if string(pending.Environment) != "APP_KEY=private\n" {
				t.Fatal("default origin changed the pending private settings")
			}
		})
	}
}

// TestManagedOriginSettingsReadError rejects a private input replaced by a directory.
func TestManagedOriginSettingsReadError(t *testing.T) {
	writePreviewFixture(t, "cli, web_api")
	p, err := planDeployment()
	if err != nil {
		t.Fatal(err)
	}
	p.environmentFile = t.TempDir()
	if err := p.configureRouting(Cmd{Domain: "shop.example.com"}); err == nil || !strings.Contains(err.Error(), "regular file") {
		t.Fatalf("origin accepted unreadable settings: %v", err)
	}
}

// TestManagedOriginCompose verifies Compose's actual environment precedence,
// including service files that cannot supply interpolation in the base manifest.
func TestManagedOriginCompose(t *testing.T) {
	docker, err := exec.LookPath("docker")
	if err != nil {
		t.Skip("Docker CLI is required for Compose configuration validation")
	}
	if err := exec.Command(docker, "compose", "version").Run(); err != nil {
		t.Skip("Docker Compose is required for configuration validation")
	}
	for _, tc := range []struct {
		name, settings, override, operator, want string
	}{
		{"default", "", "", "", "https://shop.example.com"},
		{"private frontend", "APP_URL=https://frontend.example.com\n", "", "", "https://frontend.example.com"},
		{"empty private origin", "APP_URL=\n", "", "", ""},
		{"environment map", "", "services: {app: {environment: {APP_URL: 'https://frontend.example.com'}}}", "", "https://frontend.example.com"},
		{"environment list", "", "services: {app: {environment: ['APP_URL=https://frontend.example.com']}}", "", "https://frontend.example.com"},
		{"service file", "", "services: {app: {env_file: operator.env}}", "APP_URL=https://frontend.example.com\n", "https://frontend.example.com"},
		{"service file precedence", "APP_URL=https://private.example.com\n", "services: {app: {env_file: operator.env}}", "APP_URL=https://frontend.example.com\n", "https://frontend.example.com"},
		{"long service file", "", "services: {app: {env_file: [{path: operator.env, format: raw}]}}", "APP_URL=https://frontend.example.com\n", "https://frontend.example.com"},
		{"empty service origin", "", "services: {app: {env_file: operator.env}}", "APP_URL=\n", ""},
		{"unset service origin", "", "services: {app: {env_file: operator.env}}", "APP_URL\n", ""},
		{"other service settings", "", "services: {app: {env_file: operator.env}}", "SETTING=value\n", "https://shop.example.com"},
		{"named App settings", "", "services: {invoices: {env_file: operator.env}}", "APP_URL=https://worker.example.com\n", "https://shop.example.com"},
		{"optional missing file", "", "services: {app: {env_file: [{path: missing.env, required: false}]}}", "", "https://shop.example.com"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writePreviewFixture(t, "cli, web_api")
			t.Setenv("APP_URL", "https://operator-shell.example.com")
			originInput(t, ".env", tc.settings)
			if tc.override != "" {
				originInput(t, "compose.override.yaml", tc.override)
			}
			if tc.operator != "" {
				originInput(t, "operator.env", tc.operator)
			}
			p := originPlan(t, "shop.example.com")
			for _, service := range p.Services {
				service["image"] = "origin-config-fixture"
			}
			raw, err := yaml.Marshal(p.deploymentStack)
			if err != nil {
				t.Fatal(err)
			}
			manifest := append([]byte(deploymentHeader), raw...)
			originInput(t, "compose.yaml", string(manifest))
			inputs, err := compose.ReleaseInputs(manifest, filepath.Join(deploymentDir, ".env"), false)
			if err != nil {
				t.Fatal(err)
			}
			args := []string{"compose", "--env-file", ".env", "-f", "compose.yaml"}
			if tc.override != "" {
				args = append(args, "-f", "compose.override.yaml")
			}
			cmd := exec.Command(docker, append(args, "config", "--format", "json")...)
			cmd.Dir, cmd.Env = deploymentDir, inputs.Env
			output, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("compose config: %v\n%s", err, output)
			}
			var config struct {
				Services map[string]struct{ Environment map[string]string }
			}
			if err := json.Unmarshal(output, &config); err != nil {
				t.Fatal(err)
			}
			if got := config.Services["app"].Environment["APP_URL"]; got != tc.want {
				t.Fatalf("resolved origin = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestManagedOriginSettingsFile respects an explicitly selected private input.
func TestManagedOriginSettingsFile(t *testing.T) {
	writePreviewFixture(t, "cli, web_api")
	originInput(t, "custom.env", "APP_URL=https://frontend.example.com\n")
	p, err := planTargetInputs(".", "production", nil, filepath.Join(deploymentDir, "custom.env"))
	if err != nil {
		t.Fatal(err)
	}
	if err := p.configureRouting(Cmd{Domain: "shop.example.com"}); err != nil {
		t.Fatal(err)
	}
	if _, found := p.Services["app"]["environment"].(map[string]string)["APP_URL"]; found {
		t.Fatal("explicit settings were replaced by a generated origin")
	}
}

// TestManagedOriginInputErrors refuses invalid origin inputs before rendering.
func TestManagedOriginInputErrors(t *testing.T) {
	for _, tc := range []struct{ name, override, want string }{
		{"invalid YAML", "services: [", "read App origin override"},
		{"missing input", "services: {app: {env_file: missing.env}}", "read App origin settings"},
		{"unsafe input", "services: {app: {env_file: ../private.env}}", "read App origin settings"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writePreviewFixture(t, "cli, web_api")
			originInput(t, "compose.override.yaml", tc.override)
			p, err := planDeployment()
			if err != nil {
				t.Fatal(err)
			}
			err = p.configureRouting(Cmd{Domain: "shop.example.com"})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("origin validation = %v, want %q", err, tc.want)
			}
		})
	}
}

package deploy

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"goforj.dev/internal/compose"
	"goforj.dev/internal/descriptor"
	"goforj.dev/project"
	"gopkg.in/yaml.v3"
)

// TestDatabaseConnectionOverrides covers production settings that take precedence over host fields at runtime.
func TestDatabaseConnectionOverrides(t *testing.T) {
	settings := map[string]string{
		"DB_DEFAULT": "analytics", "DB_DSN": "private-default", "DB_ADMIN_DSN": "private-connection",
		"DB_ARCHIVE_HOST": "private-host", "DB_ANALYTICS_PASSWORD": "private-password",
		"ADMIN_DB_DSN": "/data/private-app", "ADMIN_DB_ANALYTICS_DSN": "/data/private-analytics",
		"ADMIN_DB_SQLITE_DATABASE": "/data/alternate.db", "ADMIN_DB_DATABASE": "ignored",
		"DB_DRAFT_DSN": "", "DB_URL": "unrelated", "OTHER_DB_DSN": "private-other", "DB_BAD-KEY_DSN": "invalid",
	}
	stack := newDeploymentStack("shop")
	stack.dbDrivers = []string{"sqlite"}
	c := project.Components{DatabaseSQLite: true, WebAPI: true}
	stack.addApp(descriptor.App{Name: "admin"}, c, nil)
	if err := stack.database("admin", c, nil, settings); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	var lines []string
	for key, value := range settings {
		lines = append(lines, key+"="+value)
	}
	path := filepath.Join(dir, ".env")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0600); err != nil {
		t.Fatal(err)
	}
	body, err := yaml.Marshal(stack)
	if err != nil {
		t.Fatal(err)
	}
	inputs, err := compose.ResolveInputs(append([]byte(deploymentHeader), body...), path, false)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(inputs.Manifest, "private-") {
		t.Fatal("manifest contains a connection value")
	}
	var doc releaseManifest
	if err := yaml.Unmarshal([]byte(inputs.Manifest), &doc); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"admin", "migrate_admin"} {
		env := doc.Services[name].Environment
		for _, key := range []string{"DB_ADMIN_DSN", "DB_ARCHIVE_HOST", "DB_ANALYTICS_PASSWORD", "ADMIN_DB_DSN", "ADMIN_DB_ANALYTICS_DSN", "ADMIN_DB_SQLITE_DATABASE"} {
			if env[key] != compose.FileValue(key) {
				t.Errorf("%s missing production reference for %s", name, key)
			}
		}
		if env["DB_DSN"] != compose.FileValue("ADMIN_DB_DSN") || env["DB_DEFAULT"] != "default" {
			t.Errorf("%s did not isolate the named App default", name)
		}
		for _, key := range []string{"DB_URL", "OTHER_DB_DSN", "DB_BAD-KEY_DSN"} {
			if _, ok := env[key]; ok {
				t.Errorf("%s claimed unrelated setting %s", name, key)
			}
		}
		if blank, ok := env["DB_DRAFT_DSN"]; !ok || blank != "" || env["ADMIN_DB_DATABASE"] != "/data/_data/sqlite/app.db" {
			t.Errorf("%s lost an empty setting or managed SQLite path", name)
		}
	}
}

// TestDatabaseInputsAfterRender checks actual Compose interpolation without pulling images or starting containers.
func TestDatabaseInputsAfterRender(t *testing.T) {
	if err := exec.Command("docker", "compose", "version").Run(); err != nil {
		t.Skip("Docker Compose unavailable")
	}
	t.Chdir(t.TempDir())
	t.Setenv("DB_SERVER", "workstation.example")
	t.Setenv("DB_DSN", "shell")
	t.Setenv("CUSTOM_SETTING", "shell-custom")
	if err := os.MkdirAll(deploymentDir, 0700); err != nil {
		t.Fatal(err)
	}
	stack := migratedHTTPStack()
	data, err := yaml.Marshal(stack)
	if err != nil {
		t.Fatal(err)
	}
	manifest := deploymentHeader + string(data)
	file := filepath.Join(deploymentDir, "compose.yaml")
	if err := os.WriteFile(file, []byte(manifest), 0600); err != nil {
		t.Fatal(err)
	}
	envPath := filepath.Join(deploymentDir, ".env")
	d := composeDeployment{generated: true, Binding: compose.Binding{
		Project: stack.Name, Files: []string{file}, EnvFile: envPath, Migrations: stack.Migrations,
	}}
	config := func(cmd *exec.Cmd, want string, present bool) {
		t.Helper()
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("compose config failed: %v", err)
		}
		var doc struct {
			Services map[string]struct{ Environment map[string]string }
		}
		if err := json.Unmarshal(out, &doc); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"app", "migrate_app"} {
			env := doc.Services[name].Environment
			got, ok := env["DB_DSN"]
			if ok != present || got != want || env["DB_DATABASE"] != "/data/_data/sqlite/app.db" {
				t.Fatalf("incorrect production connection in %s", name)
			}
		}
	}
	for _, tc := range []struct {
		text, want string
		present    bool
	}{
		{"DB_SERVER=production.example\nDB_DSN=postgres://${DB_SERVER}/shop\n", "postgres://production.example/shop", true},
		{"DB_DSN=\n", "", true},
		{"", "", false},
	} {
		if err := os.WriteFile(envPath, []byte(tc.text), 0600); err != nil {
			t.Fatal(err)
		}
		for _, saved := range []string{"", manifest} {
			d.savedManifest = saved
			cmd, err := d.command(t.Context(), []string{"config", "--format", "json"})
			if err != nil {
				t.Fatal(err)
			}
			config(cmd, tc.want, tc.present)
		}
		stack.handoffInputs, err = compose.ResolveInputs([]byte(manifest), envPath, false)
		if err != nil {
			t.Fatal(err)
		}
		images, _ := stack.handoffImages(deploymentRelease{Apps: []string{"app"}})
		for _, staged := range [][]serviceImage{images, nil} {
			config(stack.handoffCommand(t.Context(), nil, staged, "config", "--format", "json"), tc.want, tc.present)
		}
	}
	// The operator's explicit override must remain the final layer, including when the base is on stdin.
	if err := os.WriteFile(envPath, []byte("DB_DSN=production\nCUSTOM_SETTING=release-custom\n"), 0600); err != nil {
		t.Fatal(err)
	}
	override := filepath.Join(deploymentDir, "compose.override.yaml")
	const custom = "services:\n  app:\n    environment: &db {DB_DSN: '${CUSTOM_SETTING}'}\n  migrate_app:\n    environment: *db\n"
	if err := os.WriteFile(override, []byte(custom), 0600); err != nil {
		t.Fatal(err)
	}
	d.Files = append(d.Files, override)
	cmd, err := d.command(t.Context(), []string{"config", "--format", "json"})
	if err != nil {
		t.Fatal(err)
	}
	config(cmd, "release-custom", true)
	d.savedManifest = ""
	cmd, err = d.command(t.Context(), []string{"config", "--format", "json"})
	if err != nil {
		t.Fatal(err)
	}
	config(cmd, "shell-custom", true)
	got, err := os.ReadFile(file)
	if err != nil || string(got) != manifest {
		t.Fatal("runtime settings changed the rendered file")
	}
}

// TestDatabaseInputsErrors keeps generated connection failures local and leaves operator manifests alone.
func TestDatabaseInputsErrors(t *testing.T) {
	file := filepath.Join(t.TempDir(), ".env")
	const raw = "services: [DB_DRIVER"
	if _, err := compose.ResolveInputs([]byte(raw), file, false); err != nil {
		t.Fatal(err)
	}
	if _, err := compose.ResolveInputs([]byte(deploymentHeader+raw), file, false); !os.IsNotExist(err) {
		t.Fatalf("missing file: %v", err)
	}
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := compose.ResolveInputs([]byte(deploymentHeader+raw), file, false); err == nil || !strings.Contains(err.Error(), "read generated database services") {
		t.Fatalf("invalid generated services: %v", err)
	}
	inputs, err := compose.ResolveInputs([]byte(deploymentHeader+"services: {app: {environment: {DB_DRIVER: sqlite}}}"), file, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := inputs.CheckEnvironment(); err == nil || !strings.Contains(err.Error(), "recheck production settings") {
		t.Fatalf("deleted environment file: %v", err)
	}
}

package compose

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestRuntimeServices keeps override services and rejects an empty Compose selection.
func TestRuntimeServices(t *testing.T) {
	services := []string{"db", "prepare", "api", "worker", "seed"}
	names, err := RuntimeServices(services, []string{"prepare", "seed"})
	if err != nil || !slices.Equal(names, []string{"db", "api", "worker"}) {
		t.Fatalf("runtime services %v, %v", names, err)
	}
	if _, err := RuntimeServices(services, services); err == nil {
		t.Fatal("an empty selection would run every migration")
	}
}

// TestMigrationPlanSelection ensures invalid services cannot trigger a build or an unrestricted up.
func TestMigrationPlanSelection(t *testing.T) {
	for _, tc := range []struct{ name, enabled, want string }{
		{"migrate", "app", "unavailable"},
		{"--help", "app --help", "unavailable"},
		{"migrate", "migrate", "no runtime services"},
	} {
		args, err := (MigrationPlan{}).Prepare([]string{tc.name}, strings.Fields(tc.enabled))
		if args != nil || err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("migration %s in %s returned %q, %v", tc.name, tc.enabled, args, err)
		}
	}
}

// TestFileEnvironment limits file precedence to the exact placeholders the generator owns.
func TestFileEnvironment(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("ADMIN_DB_HOST", "shell")
	t.Setenv("ADMIN_DB_HOST_ALIAS", "keep")
	t.Setenv("FORJ_APP_APP_DB_PASSWORD", "test-value")
	t.Setenv("COMPOSE_PROJECT_NAME", "dev")
	t.Setenv("DOCKER_CONTEXT", "dev")
	if _, err := FileEnvironment("missing", ".env", false); !os.IsNotExist(err) {
		t.Fatalf("expected missing manifest: %v", err)
	}
	if err := os.WriteFile(".env", []byte("ADMIN_DB_HOST=production-db\nFORJ_APP_APP_DB_PASSWORD=file-value\n"), 0600); err != nil {
		t.Fatal(err)
	}
	const values = "DB_HOST: ${ADMIN_DB_HOST:?missing ADMIN_DB_HOST}\nDB_PASSWORD: ${FORJ_APP_APP_DB_PASSWORD:?missing FORJ_APP_APP_DB_PASSWORD}\n"
	for _, tc := range []struct {
		name, manifest string
		shell          bool
	}{
		{"generated", GeneratedHeader + values, false},
		{"custom", values, true},
		{"no references", GeneratedHeader + "services: {}", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile("compose.yaml", []byte(tc.manifest), 0600); err != nil {
				t.Fatal(err)
			}
			env, err := FileEnvironment("compose.yaml", ".env", true)
			if err != nil {
				t.Fatal(err)
			}
			if slices.Contains(env, "ADMIN_DB_HOST=production-db") == tc.shell {
				t.Fatal("unexpected file precedence")
			}
			for key, want := range map[string]bool{"ADMIN_DB_HOST=shell": tc.shell, "FORJ_APP_APP_DB_PASSWORD=test-value": tc.shell, "COMPOSE_PROJECT_NAME=dev": false, "DOCKER_CONTEXT=dev": false, "ADMIN_DB_HOST_ALIAS=keep": true} {
				if slices.Contains(env, key) != want {
					t.Errorf("unexpected handling of %s", key)
				}
			}
		})
	}
}

// TestDocker keeps concurrent port and TLS checks from sharing writable argument storage.
func TestDocker(t *testing.T) {
	t.Setenv("COMPOSE_FILE", "development.yml")
	t.Setenv("DOCKER_CONTEXT", "development")
	target := []string{"--host", "ssh://ops@prod", "reserved", "reserved"}
	ctx := WithDockerContext(t.Context(), "pinned")
	cmd := Docker(ctx, target[:2], "exec", "ingress")
	if !slices.Equal(cmd.Args, []string{"docker", "--host", "ssh://ops@prod", "exec", "ingress"}) || target[2] != "reserved" {
		t.Fatalf("unexpected command %v or overwritten target %v", cmd.Args, target)
	}
	if slices.Contains(cmd.Env, "DOCKER_CONTEXT=development") || slices.Contains(cmd.Env, "COMPOSE_FILE=development.yml") {
		t.Fatal("development target leaked into deployment")
	}
	local := Docker(ctx, nil, "info")
	if !slices.Equal(local.Args, []string{"docker", "--context", "pinned", "info"}) || DockerContext(t.Context()) != "" {
		t.Fatalf("unexpected scope for the pinned Docker context: %q", local.Args)
	}
}

// TestParseBinding requires one well-defined target for both dispatch and source deployment.
func TestParseBinding(t *testing.T) {
	const document = `project: shop-production
host: ops@host
files: [compose.yaml]
env_file: .env
apps:
  app:
    service: shop
    binary: /app
`
	b, err := ParseBinding([]byte(GeneratedHeader + document))
	if err != nil || b.Host != "ops@host" || b.Apps["app"].Service != "shop" || b.EnvFile != ".env" {
		t.Fatalf("unexpected binding: %+v %v", b, err)
	}
	for _, broken := range []string{"", "project: [", document + "hosst: host", document + "---\nhost: another", document + "    bin: /app\n"} {
		if _, err := ParseBinding([]byte(broken)); err == nil {
			t.Errorf("accepted malformed binding %q", broken)
		}
	}
}

// TestEnvironment preserves local context selection while keeping explicit SSH targets independent.
func TestEnvironment(t *testing.T) {
	t.Setenv("DOCKER_HOST", "local")
	t.Setenv("DOCKER_CONTEXT", "desktop")
	t.Setenv("COMPOSE_FILE", "other.yaml")
	t.Setenv("COMPOSE_PROJECT_NAME", "elsewhere")
	t.Setenv("OTHER_SETTING", "keep")
	for _, remote := range []bool{false, true} {
		env := Environment(remote)
		for key, want := range map[string]bool{"DOCKER_HOST=local": !remote, "DOCKER_CONTEXT=desktop": !remote, "COMPOSE_FILE=other.yaml": false, "COMPOSE_PROJECT_NAME=elsewhere": false, "OTHER_SETTING=keep": true} {
			if slices.Contains(env, key) != want {
				t.Errorf("remote=%t: unexpected setting %s", remote, key)
			}
		}
	}
}

// TestContainers checks both Compose output formats and rejects partially decoded results.
func TestContainers(t *testing.T) {
	const row = `{"ID":"app","Publishers":[{"URL":"127.0.0.1","TargetPort":3000,"PublishedPort":31000,"Protocol":"tcp"}]}`
	for _, raw := range []string{"[" + row + "," + row + "]", row + "\n" + row} {
		got, err := Containers([]byte(raw))
		if err != nil || len(got) != 2 || got[1].Publishers[0].PublishedPort != 31000 {
			t.Fatalf("%+v: %v", got, err)
		}
	}
	for _, raw := range []string{row + "\n{", "[" + row, "[null]junk"} {
		if _, err := Containers([]byte(raw)); err == nil {
			t.Fatalf("accepted %q", raw)
		}
	}
}

// TestManifestEnvironment resolves protected settings with the same file-only semantics as validation.
func TestManifestEnvironment(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("ADMIN_DB_HOST", "shell-db")
	t.Setenv("DB_SERVER", "workstation-db")
	t.Setenv("DOCKER_HOST", "original-host")
	t.Setenv("DOCKER_CONTEXT", "original-context")
	t.Setenv("CUSTOM_SETTING", "shell-custom")
	t.Setenv("ABSENT_DEPLOY_TEST_VARIABLE", "shell-dependency")
	manifest := []byte(GeneratedHeader + "DB_HOST: " + FileValue("ADMIN_DB_HOST"))
	for _, tc := range []struct {
		name, document, want string
		present              bool
	}{
		{"indirect", "DB_SERVER=production-db\nADMIN_DB_HOST=${DB_SERVER}\n", "production-db", true},
		{"nested", "DB_SERVER=production-db\nDB_ALIAS=${DB_SERVER}\nADMIN_DB_HOST=${DB_ALIAS}\n", "production-db", true},
		{"quoted", "ADMIN_DB_HOST='production $DB_SERVER # literal'\n", "production $DB_SERVER # literal", true},
		{"unset dependency", "ADMIN_DB_HOST=db-${ABSENT_DEPLOY_TEST_VARIABLE}\n", "db-", true},
		{"blank", "ADMIN_DB_HOST=\n", "", true},
		{"missing", "DB_SERVER=production-db\n", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(".env", []byte(tc.document+"DOCKER_HOST=file-host\nDOCKER_CONTEXT=file-context\nCUSTOM_SETTING=file-custom\n"), 0600); err != nil {
				t.Fatal(err)
			}
			for _, remote := range []bool{false, true} {
				env, err := ManifestEnvironment(manifest, ".env", remote)
				if err != nil {
					t.Fatal(err)
				}
				values := make(map[string]string)
				for _, entry := range env {
					key, value, _ := strings.Cut(entry, "=")
					values[key] = value
				}
				value, present := values["ADMIN_DB_HOST"]
				if present != tc.present || value != tc.want {
					t.Fatal("protected setting differs from file-only value")
				}
				if values["CUSTOM_SETTING"] != "shell-custom" || values["DB_SERVER"] != "workstation-db" {
					t.Fatal("unrelated interpolation inputs changed")
				}
				for _, key := range []string{"DOCKER_HOST", "DOCKER_CONTEXT"} {
					value, present := values[key]
					if present == remote || !remote && value != os.Getenv(key) {
						t.Fatal("Docker destination changed")
					}
				}
			}
		})
	}
	if _, err := ManifestEnvironment(manifest, "missing", false); !os.IsNotExist(err) {
		t.Fatalf("expected missing environment file: %v", err)
	}
}

// TestProtectedEnvironmentComposeConfig verifies Docker consumes pinned values for files and saved manifests.
func TestProtectedEnvironmentComposeConfig(t *testing.T) {
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("Docker CLI unavailable")
	}
	if err := exec.Command("docker", "compose", "version").Run(); err != nil {
		t.Skip("Docker Compose unavailable")
	}
	dir := t.TempDir()
	t.Setenv("ADMIN_DB_HOST", "shell-db")
	t.Setenv("DB_SERVER", "workstation-db")
	t.Setenv("CUSTOM_SETTING", "shell-custom")
	envPath := filepath.Join(dir, ".env")
	if err := os.WriteFile(envPath, []byte("DB_SERVER=production-db\nDB_ALIAS=${DB_SERVER}\nADMIN_DB_HOST=${DB_ALIAS}\nADMIN_DB_PASSWORD='literal $DB_SERVER # value'\nADMIN_DB_DSN=postgres://${DB_SERVER}/app\n"), 0600); err != nil {
		t.Fatal(err)
	}
	manifest := []byte(GeneratedHeader + `services:
  migration:
    image: alpine:latest
    env_file: [.env]
    environment:
      DB_HOST: ` + FileValue("ADMIN_DB_HOST") + `
      ADMIN_DB_HOST: ` + FileValue("ADMIN_DB_HOST") + `
      DB_PASSWORD: ` + FileValue("ADMIN_DB_PASSWORD") + `
      ADMIN_DB_PASSWORD: ` + FileValue("ADMIN_DB_PASSWORD") + `
      ADMIN_DB_DSN: ` + FileValue("ADMIN_DB_DSN") + `
      CUSTOM_SETTING: ${CUSTOM_SETTING}
`)
	path := filepath.Join(dir, "compose.yaml")
	if err := os.WriteFile(path, manifest, 0600); err != nil {
		t.Fatal(err)
	}
	for _, saved := range []bool{false, true} {
		file := path
		env, err := FileEnvironment(path, envPath, true)
		if saved {
			file = "-"
			env, err = ManifestEnvironment(manifest, envPath, true)
		}
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("docker", "compose", "--project-name", "file-precedence-test", "--env-file", envPath, "--file", file, "config", "--format", "json")
		cmd.Dir, cmd.Env = dir, env
		if saved {
			cmd.Stdin = strings.NewReader(string(manifest))
		}
		output, err := cmd.Output()
		if err != nil {
			t.Fatalf("compose config failed: %v", err)
		}
		var config struct {
			Services map[string]struct{ Environment map[string]string }
		}
		if err := json.Unmarshal(output, &config); err != nil {
			t.Fatal(err)
		}
		values := config.Services["migration"].Environment
		// Compose escapes literal dollars when serializing a reusable configuration.
		if values["DB_HOST"] != "production-db" || values["DB_PASSWORD"] != "literal $$DB_SERVER # value" || values["CUSTOM_SETTING"] != "shell-custom" {
			t.Fatal("Compose resolved unexpected protected or custom values")
		}
		if values["ADMIN_DB_HOST"] != values["DB_HOST"] || values["ADMIN_DB_PASSWORD"] != values["DB_PASSWORD"] || values["ADMIN_DB_DSN"] != "postgres://production-db/app" {
			t.Fatal("the App environment overlay would replace the protected connection")
		}
	}
}

// TestProtectedEnvironmentRejectsEmpty ensures shell assignments cannot fill blank or missing file values.
func TestProtectedEnvironmentRejectsEmpty(t *testing.T) {
	if err := exec.Command("docker", "compose", "version").Run(); err != nil {
		t.Skip("Docker Compose unavailable")
	}
	dir := t.TempDir()
	t.Setenv("ADMIN_DB_HOST", "shell-db")
	envPath := filepath.Join(dir, ".env")
	manifest := []byte(GeneratedHeader + "services:\n  migration:\n    image: alpine:latest\n    environment:\n      DB_HOST: " + FileValue("ADMIN_DB_HOST") + "\n")
	for _, document := range []string{"ADMIN_DB_HOST=\n", ""} {
		if err := os.WriteFile(envPath, []byte(document), 0600); err != nil {
			t.Fatal(err)
		}
		env, err := ManifestEnvironment(manifest, envPath, true)
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("docker", "compose", "--project-name", "file-precedence-test", "--env-file", envPath, "--file", "-", "config")
		cmd.Dir, cmd.Env = dir, env
		cmd.Stdin = strings.NewReader(string(manifest))
		if err := cmd.Run(); err == nil {
			t.Fatal("Compose accepted an empty protected file setting")
		}
	}
}

// TestReleaseInputs keeps deployment overrides tied to the host's saved settings
// while preserving the operator's chosen Docker transport.
func TestReleaseInputs(t *testing.T) {
	t.Setenv("API_TOKEN", "developer-only")
	t.Setenv("GITHUB_TOKEN", "runner-only")
	t.Setenv("ADMIN_DB_HOST", "workstation")
	t.Setenv("DOCKER_CONTEXT", "wrong-context")
	t.Setenv("SSH_AUTH_SOCK", "/tmp/agent-test")
	t.Setenv("DOCKER_CONFIG", t.TempDir())
	t.Setenv("DOCKER_AUTH_CONFIG", "runner-auth")
	dir := t.TempDir()
	path := filepath.Join(dir, ".env")
	if err := os.WriteFile(path, []byte("ADMIN_DB_HOST=host-db\nAPI_TOKEN=host-only\n"), 0600); err != nil {
		t.Fatal(err)
	}
	manifest := []byte(GeneratedHeader + "services:\n  app:\n    image: alpine\n    environment:\n      DB_HOST: " + FileValue("ADMIN_DB_HOST") + "\n")
	inputs, err := ReleaseInputs(manifest, path, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"API_TOKEN=", "GITHUB_TOKEN=", "DOCKER_CONTEXT=", "DOCKER_AUTH_CONFIG=", "ADMIN_DB_HOST=workstation"} {
		for _, variable := range inputs.Env {
			if strings.HasPrefix(variable, forbidden) {
				t.Fatalf("release inherited %s", forbidden)
			}
		}
	}
	for _, want := range []string{"SSH_AUTH_SOCK=/tmp/agent-test", "DOCKER_CONFIG=" + os.Getenv("DOCKER_CONFIG"), "ADMIN_DB_HOST=host-db"} {
		if !slices.Contains(inputs.Env, want) {
			t.Errorf("missing %s", want)
		}
	}
	for _, variable := range []string{"PATH", "DOCKER_HOST", "COMPOSE_FILE", "API_TOKEN"} {
		if _, err := ReleaseInputs([]byte(GeneratedHeader+FileValue(variable)), path, false); err == nil {
			t.Errorf("accepted a client environment placeholder for %s", variable)
		}
	}
	if err := exec.CommandContext(t.Context(), "docker", "compose", "version").Run(); err != nil {
		t.Skip("Docker Compose unavailable")
	}
	override := []byte(`services:
  app:
    environment:
      - API_TOKEN
      - FROM_SAVED=${API_TOKEN}
      - GITHUB_TOKEN
`)
	if err := os.WriteFile(filepath.Join(dir, "compose.override.yaml"), override, 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "docker", "compose", "--project-name", "release-inputs", "--env-file", path, "-f", "-", "-f", "compose.override.yaml", "config", "--format", "json")
	cmd.Dir, cmd.Env, cmd.Stdin = dir, inputs.Env, strings.NewReader(string(manifest))
	output, err := cmd.Output()
	if err != nil {
		t.Fatalf("resolve saved release: %v", err)
	}
	var config struct {
		Services map[string]struct{ Environment map[string]string }
	}
	if err := json.Unmarshal(output, &config); err != nil {
		t.Fatal(err)
	}
	env := config.Services["app"].Environment
	if env["FROM_SAVED"] != "host-only" || env["API_TOKEN"] != "host-only" || env["GITHUB_TOKEN"] != "" || env["DB_HOST"] != "host-db" {
		t.Fatal("Compose imported local variables instead of the host's release settings")
	}
}

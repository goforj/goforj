package compose

import (
	"os"
	"slices"
	"testing"
)

// TestFileEnvironment limits file precedence to the exact placeholders the generator owns.
func TestFileEnvironment(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("ADMIN_DB_HOST", "shell")
	t.Setenv("ADMIN_DB_HOST_ALIAS", "keep")
	t.Setenv("FORJ_APP_APP_DB_PASSWORD", "test-value")
	t.Setenv("COMPOSE_PROJECT_NAME", "dev")
	t.Setenv("DOCKER_CONTEXT", "dev")
	if _, err := FileEnvironment("missing", false); !os.IsNotExist(err) {
		t.Fatalf("expected missing manifest: %v", err)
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
			env, err := FileEnvironment("compose.yaml", true)
			if err != nil {
				t.Fatal(err)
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
	cmd := Docker(t.Context(), target[:2], "exec", "ingress")
	if !slices.Equal(cmd.Args, []string{"docker", "--host", "ssh://ops@prod", "exec", "ingress"}) || target[2] != "reserved" {
		t.Fatalf("unexpected command %v or overwritten target %v", cmd.Args, target)
	}
	if slices.Contains(cmd.Env, "DOCKER_CONTEXT=development") || slices.Contains(cmd.Env, "COMPOSE_FILE=development.yml") {
		t.Fatal("development target leaked into deployment")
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

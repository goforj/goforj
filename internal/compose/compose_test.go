package compose

import (
	"slices"
	"testing"
)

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

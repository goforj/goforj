package forj

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"goforj.dev/internal/build"
	"goforj.dev/internal/commandtest"
	"goforj.dev/project"
)

// TestLocalRuntimeCommands checks the real parser and confines execution to a fake Compose frontend.
func TestLocalRuntimeCommands(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Compose fixture")
	}
	t.Chdir(t.TempDir())
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	record := filepath.Join(t.TempDir(), "args")
	t.Setenv("LOCAL_COMPOSE_TEST_RECORD", record)
	if err := os.WriteFile(filepath.Join(bin, "docker-compose"), []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$LOCAL_COMPOSE_TEST_RECORD\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	config := "project_name: Example\nmodule_name: example.com/app\ndev:\n  pre:\n    - name: Run Docker Compose\n      cmd: docker-compose up -d\n    - name: Unrelated setup\n      cmd: exit 42\n"
	if err := os.WriteFile(".goforj.yml", []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		args []string
		want []string
	}{
		{[]string{"ps", "--all", "--format=json", "database"}, []string{"ps", "--all", "--format=json", "database"}},
		{[]string{"ps", "--quiet"}, []string{"ps", "--quiet"}},
		{[]string{"ps", "-a", "-q", "database", "cache"}, []string{"ps", "--all", "--quiet", "database", "cache"}},
		{[]string{"logs", "-f", "--tail=20", "--since=1h", "database"}, []string{"logs", "--tail=20", "--follow", "--since=1h", "database"}},
		{[]string{"logs"}, []string{"logs", "--tail=100"}},
		{[]string{"logs", "--tail", "all"}, []string{"logs", "--tail=all"}},
		{[]string{"logs", "--tail", "0"}, []string{"logs", "--tail=0"}},
		{[]string{"start", "database"}, []string{"start", "database"}},
		{[]string{"stop"}, []string{"stop"}},
		{[]string{"restart"}, []string{"restart"}},
	} {
		root := RootCmd{}
		if err := commandtest.Execute(t.Context(), test.args, root.CommandList()...); err != nil {
			t.Fatalf("%q: %v", test.args, err)
		}
		got, err := os.ReadFile(record)
		if err != nil {
			t.Fatal(err)
		}
		want := strings.Join(append([]string{"--profile", "*"}, test.want...), "\n") + "\n"
		if string(got) != want {
			t.Errorf("%q: got %q, want %q", test.args, got, want)
		}
	}
}

// TestLocalRuntimeFailureStatus distinguishes child exits from validation and launch failures.
func TestLocalRuntimeFailureStatus(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Compose fixture")
	}
	t.Chdir(t.TempDir())
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	config := "project_name: Example\nmodule_name: example.com/app\ndev:\n  pre:\n    - name: Run Docker Compose\n      cmd: docker-compose up -d\n"
	if err := os.WriteFile(".goforj.yml", []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name     string
		script   string
		services []string
		code     int
	}{
		{name: "exit 17", script: "exit 17", code: 17},
		{name: "exit 130", script: "exit 130", code: 130},
		{name: "signal", script: "kill -TERM $$", code: 143},
		{name: "launch", script: "#!/missing/interpreter\n"},
		{name: "validation", script: "exit 17", services: []string{"invalid service"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			script := test.script
			if !strings.HasPrefix(script, "#!") {
				script = "#!/bin/sh\n" + script + "\n"
			}
			if err := os.WriteFile(filepath.Join(bin, "docker-compose"), []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			err := runLocalCompose(t.Context(), "stop", nil, test.services)
			if err == nil {
				t.Fatal("expected failure")
			}
			code, child := build.ChildExitCode(err)
			if code != test.code || child != (test.code != 0) {
				t.Fatalf("child status = %d, %v; want %d, %v: %v", code, child, test.code, test.code != 0, err)
			}
			var exit *exec.ExitError
			if errors.As(err, &exit) != child {
				t.Fatalf("underlying process error does not match child status: %v", err)
			}
		})
	}
}

// TestLocalRuntimeInactiveProfiles keeps previously created services accessible after an environment edit.
func TestLocalRuntimeInactiveProfiles(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Compose fixture")
	}
	for _, frontend := range []string{"docker-compose", "docker"} {
		for _, configured := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/configured=%v", frontend, configured), func(t *testing.T) {
				t.Chdir(t.TempDir())
				bin := t.TempDir()
				t.Setenv("PATH", bin)
				for _, key := range []string{"COMPOSE_PROFILES", "COMPOSE_FILE", "COMPOSE_ENV_FILES", "COMPOSE_DISABLE_ENV_FILE"} {
					t.Setenv(key, "")
				}
				record := filepath.Join(t.TempDir(), "args")
				t.Setenv("LOCAL_COMPOSE_TEST_RECORD", record)
				if err := os.WriteFile(filepath.Join(bin, frontend), []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$LOCAL_COMPOSE_TEST_RECORD\"\n"), 0700); err != nil {
					t.Fatal(err)
				}
				config := "project_name: Example\nmodule_name: example.com/app\nrender:\n  components:\n    docker: true\n"
				if configured {
					config += "dev:\n  pre:\n    - name: Run Docker Compose\n      cmd: docker-compose up -d\n"
				}
				for path, body := range map[string]string{
					".goforj.yml":        config,
					".env":               "COMPOSE_PROFILES=\n",
					"docker-compose.yml": "services:\n  database:\n    image: fixture\n    profiles: [database]\n",
				} {
					if err := os.WriteFile(path, []byte(body), 0600); err != nil {
						t.Fatal(err)
					}
				}
				loaded, err := project.LoadProjectConfig()
				if err != nil {
					t.Fatal(err)
				}
				if tasks := effectiveDevPreTasks(loaded); len(tasks) != 0 {
					t.Fatalf("fixture retained startup tasks with cleared profiles: %+v", tasks)
				}
				for _, operation := range []string{"ps", "logs", "start", "stop", "restart"} {
					root := RootCmd{}
					if err := commandtest.Execute(t.Context(), []string{operation, "database"}, root.CommandList()...); err != nil {
						t.Fatalf("%s after profiles cleared: %v", operation, err)
					}
					got, err := os.ReadFile(record)
					if err != nil {
						t.Fatal(err)
					}
					args := []string{"--profile", "*", operation}
					if frontend == "docker" {
						args = append([]string{"compose"}, args...)
					}
					if operation == "logs" {
						args = append(args, "--tail=100")
					}
					want := strings.Join(append(args, "database"), "\n") + "\n"
					if string(got) != want {
						t.Errorf("%s: got %q, want %q", operation, got, want)
					}
				}
			})
		}
	}
}

// TestLocalRuntimeValidation rejects project overrides and custom shell tasks before execution.
func TestLocalRuntimeValidation(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("PATH", t.TempDir())
	root := RootCmd{}
	for _, args := range [][]string{{"ps", "--project-name=other"}, {"stop", "--file=other.yml"}} {
		if _, err := commandtest.Parse(t.Context(), args, root.CommandList()...); err == nil {
			t.Errorf("accepted %q", args)
		}
	}
	for _, tail := range []string{"-1", "invalid", "1.5", " 2", "+2"} {
		if err := (&LogsCmd{Tail: tail}).Run(t.Context()); err == nil {
			t.Errorf("accepted invalid tail %q", tail)
		}
	}
	if err := (&PSCmd{Format: "invalid"}).Run(t.Context()); err == nil {
		t.Fatal("accepted invalid output format")
	}
	for _, service := range []string{"--project-name=other", "invalid service"} {
		if err := runLocalCompose(t.Context(), "stop", nil, []string{service}); err == nil {
			t.Errorf("accepted service %q", service)
		}
	}
	if err := runLocalCompose(t.Context(), "ps", nil, nil); err == nil {
		t.Fatal("accepted missing Project")
	}
	for _, test := range []struct {
		command string
		fail    bool
	}{
		{"", false},
		{"touch unexpected", true},
		{"docker compose --project-name other up -d", true},
	} {
		config := "project_name: Example\nmodule_name: example.com/app\n"
		if test.command != "" {
			config += "dev:\n  pre:\n    - name: Run Docker Compose\n      cmd: " + test.command + "\n"
		}
		if err := os.WriteFile(".goforj.yml", []byte(config), 0600); err != nil {
			t.Fatal(err)
		}
		if err := runLocalCompose(t.Context(), "ps", nil, nil); (err != nil) != test.fail {
			t.Errorf("command %q: %v", test.command, err)
		}
	}
	if _, err := os.Stat("unexpected"); !os.IsNotExist(err) {
		t.Fatal("custom startup task ran")
	}
}

package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"goforj.dev/internal/cmd"
)

// TestGeneratedShellSourceHelp exercises the CLI entrypoint against the shipped generated shell sources.
func TestGeneratedShellSourceHelp(t *testing.T) {
	if args := os.Getenv("FORJ_TEST_SHELL_HELP_ARGS"); args != "" {
		os.Args = append([]string{"forj"}, strings.Split(args, "\n")...)
		Run()
		os.Exit(0)
	}
	sources := make(map[string]string)
	for _, name := range []string{"db", "cache"} {
		data, err := os.ReadFile("../templates/internal/cmd/" + name + "_shell_cmd.go.tmpl")
		if err != nil {
			t.Fatal(err)
		}
		sources[name] = strings.ReplaceAll(string(data), "{{.GoModuleName}}", "example.org/shop")
	}
	t.Chdir(t.TempDir())
	t.Setenv("CI", "")
	t.Setenv("FORJ_CONFIG_DIR", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	t.Setenv("FORJ_COMMAND_PREFIX", "private-prefix-must-not-be-read")
	writeSourceApp(t, "app")
	writeSourceApp(t, "admin")
	writeDiscoveryFile(t, "go.mod", "module example.org/shop\n\ngo 1.27.0\n")
	writeDiscoveryFile(t, ".goforj.yml", "project_name: Shop\n")
	for _, path := range []string{"app/root.go", "app/admin/root.go"} {
		writeDiscoveryFile(t, path, `package app
import (
 "goforj.dev/command"
 "example.org/shop/internal/cmd"
)
type RootCmd struct { DB cmd.DBShellCmd; Cache cmd.CacheShellCmd }
func (r *RootCmd) CommandList() []command.Definition { return []command.Definition{&r.DB, &r.Cache} }
`)
	}
	for name, source := range sources {
		writeDiscoveryFile(t, "internal/cmd/"+name+"_shell_cmd.go", source)
		for _, selector := range []string{"", "admin"} {
			args := []string{name, "--help"}
			prefix := "forj"
			if selector != "" {
				args = append([]string{selector}, args...)
				prefix += " " + selector
			}
			child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestGeneratedShellSourceHelp$")
			child.Env = append(os.Environ(), "FORJ_TEST_SHELL_HELP_ARGS="+strings.Join(args, "\n"))
			out, err := child.CombinedOutput()
			if err != nil {
				t.Fatalf("%v: %v\n%s", args, err, out)
			}
			for _, want := range []string{"Examples:", prefix + " " + name + " --method compose", prefix + " " + name + " --exec", "--no-select"} {
				if !strings.Contains(string(out), want) {
					t.Errorf("%v missing %q:\n%s", args, want, out)
				}
			}
			if strings.Contains(string(out), "private-prefix") {
				t.Fatalf("source help read ambient prefix: %s", out)
			}
		}
	}
	for _, path := range []string{".env", "bin", "logs"} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("help created %s: %v", path, err)
		}
	}
}

// TestLocalUpInitializesEnvironment keeps clean-clone startup useful and explicitly empty profiles intact.
func TestLocalUpInitializesEnvironment(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Compose fixture")
	}
	for _, existing := range []bool{false, true} {
		t.Run(map[bool]string{false: "clean clone", true: "empty profiles"}[existing], func(t *testing.T) {
			t.Chdir(t.TempDir())
			bin := t.TempDir()
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			t.Setenv("COMPOSE_FILE", "")
			t.Setenv("COMPOSE_ENV_FILES", "")
			t.Setenv("COMPOSE_DISABLE_ENV_FILE", "")
			previous, present := os.LookupEnv("COMPOSE_PROFILES")
			_ = os.Unsetenv("COMPOSE_PROFILES")
			t.Cleanup(func() { restoreEnv("COMPOSE_PROFILES", previous, present) })
			writeDiscoveryFile(t, ".goforj.yml", "project_name: Shop\nmodule_name: example.org/shop\nrender:\n  components:\n    docker: true\n")
			writeDiscoveryFile(t, "go.mod", "module example.org/shop\n")
			writeDiscoveryFile(t, ".env.example", "APP_ENV=local\nCOMPOSE_PROFILES=mailpit,postgres\nAPP_KEY=\n")
			writeDiscoveryFile(t, "docker-compose.yml", "services:\n  postgres:\n    image: fixture\n    profiles: [postgres]\n  mailpit:\n    image: fixture\n    profiles: [mailpit]\n")
			writeDiscoveryFile(t, filepath.Join(bin, "docker-compose"), "#!/bin/sh\nprintf '%s\\n' \"$@\" > compose-called\n")
			if err := os.Chmod(filepath.Join(bin, "docker-compose"), 0700); err != nil {
				t.Fatal(err)
			}
			if existing {
				writeDiscoveryFile(t, ".env", "COMPOSE_PROFILES=\n")
			}
			root := &cmd.RootCmd{}
			if err := initializeParsedEnvironment([]string{"up", "--help"}, root, true); err != nil {
				t.Fatal(err)
			}
			if !existing {
				if _, err := os.Stat(".env"); !os.IsNotExist(err) {
					t.Fatal("up help created .env")
				}
			}
			if err := initializeParsedEnvironment([]string{"up"}, root, true); err != nil {
				t.Fatal(err)
			}
			if err := root.RootCmd.UpCmd.Run(); err != nil {
				t.Fatal(err)
			}
			_, err := os.Stat("compose-called")
			if existing && !os.IsNotExist(err) || !existing && err != nil {
				t.Fatalf("Compose invocation with existing=%v: %v", existing, err)
			}
			if existing {
				data, err := os.ReadFile(".env")
				if err != nil || string(data) != "COMPOSE_PROFILES=\n" {
					t.Fatalf("changed intentionally empty profiles: %q, %v", data, err)
				}
			}
		})
	}
}

package descriptor

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"goforj.dev/project"
)

// TestAppsPreservesRuntimeIntent checks configured App boundaries and explicit empty runtime arrays.
func TestAppsPreservesRuntimeIntent(t *testing.T) {
	t.Parallel()
	config := &project.Config{
		Render: project.RenderConfig{Components: project.Components{WebAPI: true}},
		Apps: map[string]project.AppConfig{
			"worker": {Components: project.Components{CLI: true}},
			"admin":  {Components: project.Components{WebUI: true}},
		},
	}
	apps := Apps(config, []project.App{project.DefaultApp(), project.AppForName("worker"), project.AppForName("admin")})
	if len(apps) != 3 || apps[0].Runtimes[0].DefaultPort != 3000 || apps[2].Runtimes[0].DefaultPort != 3002 {
		t.Fatalf("Apps() = %#v, want HTTP ports based on App ordering", apps)
	}
	if apps[1].Runtimes == nil || len(apps[1].Runtimes) != 0 {
		t.Fatalf("worker runtimes = %#v, want explicit empty array", apps[1].Runtimes)
	}
	if apps[2].Entrypoint != "cmd/admin/main.go" || apps[2].Runtimes[0].ReadinessPath != "/-/ready" {
		t.Fatalf("admin = %#v", apps[2])
	}
	for _, name := range []string{"", project.DefaultAppName, "conventional"} {
		if got := AppComponents(config, name); !reflect.DeepEqual(got, config.Render.Components.WithResolvedDependencies()) {
			t.Fatalf("AppComponents(%q) = %#v", name, got)
		}
	}
	encoded, err := json.Marshal(Apps(config, nil))
	if err != nil || string(encoded) != "[]" {
		t.Fatalf("empty Apps JSON = %s, %v", encoded, err)
	}
}

// TestServiceRequirementsKeepsProjectEnvironmentIsolated verifies precedence and secret-free deterministic projections.
func TestServiceRequirementsKeepsProjectEnvironmentIsolated(t *testing.T) {
	root := t.TempDir()
	config := &project.Config{Render: project.RenderConfig{Components: project.Components{Docker: true, Cache: true}}}
	if err := os.WriteFile(filepath.Join(root, ".env.example"), []byte("CACHE_DRIVER=memory\nCACHE_SUPPORTED_DRIVERS=memory,redis"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".env"), []byte("CACHE_DRIVER=redis\nCACHE_ADDR=redis://owner:top-secret@cache.example:6379\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CACHE_DRIVER", "ambient-value")
	first, err := ServiceRequirements(root, config)
	if err != nil {
		t.Fatal(err)
	}
	second, err := ServiceRequirements(root, config)
	if err != nil || !reflect.DeepEqual(first, second) {
		t.Fatalf("repeated ServiceRequirements() = %#v, %v; want %#v", second, err, first)
	}
	if os.Getenv("CACHE_DRIVER") != "ambient-value" {
		t.Fatal("ServiceRequirements changed the process environment")
	}
	if len(first) != 2 {
		t.Fatalf("requirements = %#v, want available and external Redis", first)
	}
	var external ServiceRequirement
	for _, requirement := range first {
		if requirement.Owner == "external" {
			external = requirement
		}
	}
	if external.ID != "requirement.redis.cache" || external.Driver != "redis" || !reflect.DeepEqual(external.Consumers, []string{"app"}) {
		t.Fatalf("external requirement = %#v", external)
	}
	if len(external.Endpoints) != 1 || external.Endpoints[0].NativePort != 6379 || external.Endpoints[0].Visibility != "private" {
		t.Fatalf("external endpoints = %#v", external.Endpoints)
	}
	encoded, err := json.Marshal(first)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "top-secret") || strings.Contains(string(encoded), "cache.example") {
		t.Fatalf("descriptor exposed endpoint material: %s", encoded)
	}
}

// TestServiceRequirementsRejectsInvalidInput checks that unreadable layers and invalid drivers propagate errors.
func TestServiceRequirementsRejectsInvalidInput(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name string
		env  string
		dir  bool
		want string
	}{
		{name: "driver", env: "CACHE_DRIVER=not-a-driver\n", want: "resolve effective resource consumers"},
		{name: "environment", dir: true, want: "read .env"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			path := filepath.Join(root, ".env")
			if test.dir {
				if err := os.Mkdir(path, 0o700); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(path, []byte(test.env), 0o600); err != nil {
				t.Fatal(err)
			}
			config := &project.Config{Render: project.RenderConfig{Components: project.Components{Cache: true}}}
			if _, err := ServiceRequirements(root, config); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("ServiceRequirements() error = %v, want %q", err, test.want)
			}
		})
	}
}

// TestDatabaseRequirementsUseGenerationInventory preserves named connection
// support in a clean CI checkout without inventing absent compiled drivers.
func TestDatabaseRequirementsUseGenerationInventory(t *testing.T) {
	for _, tc := range []struct {
		name, source string
		valid        bool
	}{
		{"named supported", "DB_DRIVER=sqlite\nDB_SUPPORTED_DRIVERS=sqlite,postgres\nDB_REPORTS_DRIVER=postgres\nDB_REPORTS_DSN=private-secret\n", true},
		{"App supported", "DB_DRIVER=sqlite\nDB_SUPPORTED_DRIVERS=sqlite,postgres\nADMIN_DB_REPORTS_DRIVER=postgres\nADMIN_DB_REPORTS_DSN=private-secret\n", true},
		{"absent", "DB_DRIVER=sqlite\nDB_SUPPORTED_DRIVERS=sqlite\nDB_REPORTS_DRIVER=postgres\n", false},
		{"component default absent", "DB_DRIVER=sqlite\nDB_SUPPORTED_DRIVERS=sqlite\nDB_REPORTS_DRIVER=postgres\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			component := "sqlite"
			if tc.name == "component default absent" {
				component = "postgres"
			}
			config := "project_name: Shop\nmodule_name: example.com/shop\nrender:\n  components: [cli, database_" + component + "]\napps:\n  admin:\n    components: [cli, database_sqlite]\n"
			for name, source := range map[string]string{".goforj.yml": config, ".env.example": tc.source} {
				if err := os.WriteFile(filepath.Join(root, name), []byte(source), 0600); err != nil {
					t.Fatal(err)
				}
			}
			cfg, err := project.LoadProjectConfigAt(root)
			if err != nil {
				t.Fatal(err)
			}
			inventory, err := ResolveServices(root, cfg)
			if !tc.valid {
				if err == nil {
					t.Fatal("invented an uncompiled database driver")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(inventory.DatabaseDrivers, []string{"postgres", "sqlite"}) {
				t.Fatalf("deployment received different drivers from generation: %v", inventory.DatabaseDrivers)
			}
			found := false
			for _, requirement := range inventory.Requirements {
				if requirement.Driver == "postgres" {
					found = true
				}
			}
			if !found {
				t.Fatal("named connection disappeared from descriptor")
			}
			output, err := json.Marshal(inventory)
			if err != nil || strings.Contains(string(output), "private-secret") {
				t.Fatal("descriptor exposed connection material")
			}
		})
	}
}

// TestProjectSettingsExpansion keeps the planned services aligned with the
// App when a variable is defined in the example file but absent in the owner file.
func TestProjectSettingsExpansion(t *testing.T) {
	for _, tc := range []struct {
		name, owner string
		drivers     []string
	}{
		{"fallback does not supply interpolation", "", []string{"sqlite"}},
		{"owner interpolates its own values", "CHOICE=postgres\n", []string{"postgres", "sqlite"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			for name, source := range map[string]string{
				".goforj.yml":  "project_name: Shop\nmodule_name: example.com/shop\nrender:\n  components: [cli, web_api, docker, database_sqlite]\n",
				".env.example": "CHOICE=mysql\nDB_DRIVER=sqlite\n",
				".env":         tc.owner + "DB_DRIVER=${CHOICE}\n",
			} {
				if err := os.WriteFile(filepath.Join(root, name), []byte(source), 0600); err != nil {
					t.Fatal(err)
				}
			}
			config, err := project.LoadProjectConfigAt(root)
			if err != nil {
				t.Fatal(err)
			}
			inventory, err := ResolveServices(root, config)
			if err != nil || !reflect.DeepEqual(inventory.DatabaseDrivers, tc.drivers) {
				t.Fatalf("compiled driver mismatch: %+v, %v", inventory, err)
			}
		})
	}
}

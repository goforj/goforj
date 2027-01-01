package forj

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"goforj.dev/internal/coredeps"
	"goforj.dev/internal/testkit"
	"goforj.dev/project"
	"gopkg.in/yaml.v3"
)

// TestProjectRendererExplicitRootScopesDiscoveryAndPublication proves rendering another project never changes or writes through the process cwd.
func TestProjectRendererExplicitRootScopesDiscoveryAndPublication(t *testing.T) {
	projectRoot := t.TempDir()
	sentinelRoot := t.TempDir()
	t.Chdir(sentinelRoot)

	for _, path := range []string{
		filepath.Join(projectRoot, "cmd", "worker"),
		filepath.Join(projectRoot, moduleReplacesStateFile),
		filepath.Join(sentinelRoot, "cmd", "intruder"),
		filepath.Join(sentinelRoot, "internal", "events"),
	} {
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatalf("create fixture directory %s: %v", path, err)
		}
	}
	for _, path := range []string{
		filepath.Join(projectRoot, "cmd", "worker", "main.go"),
		filepath.Join(sentinelRoot, "cmd", "intruder", "main.go"),
	} {
		testkit.WriteAppLauncher(t, path)
	}

	renderer := unitProjectRenderer(t)
	err := renderer.Render(ComponentRenderInput{
		components: project.Components{Cache: true},
		root:       projectRoot,
	})
	if err == nil || !strings.Contains(err.Error(), "apply module replaces") {
		t.Fatalf("Render error = %v, want deliberate module replacement state failure", err)
	}
	if strings.Contains(err.Error(), projectRoot) || !strings.Contains(err.Error(), moduleReplacesStateFile) {
		t.Fatalf("Render error exposed physical root instead of logical path: %v", err)
	}

	if _, err := os.Stat(filepath.Join(projectRoot, "internal", "resources", "caches", "README.md")); err != nil {
		t.Fatalf("rooted Cache publication missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(sentinelRoot, "internal", "resources", "caches", "README.md")); !os.IsNotExist(err) {
		t.Fatalf("sentinel cwd received renderer output: %v", err)
	}
	metadata := renderer.workspace.runtimeAppMetadataForRender(renderer.config)
	if got := runtimeAppNames(metadata); !reflect.DeepEqual(got, []string{"app", "worker"}) {
		t.Fatalf("runtime App discovery = %v, want project-root Apps only", got)
	}
	workingDirectory, err := os.Getwd()
	if err != nil {
		t.Fatalf("get final working directory: %v", err)
	}
	if workingDirectory != sentinelRoot {
		t.Fatalf("working directory = %q, want unchanged sentinel %q", workingDirectory, sentinelRoot)
	}
}

// runtimeAppNames extracts stable App names so workspace discovery assertions stay compact.
func runtimeAppNames(apps []runtimeAppMetadata) []string {
	names := make([]string, 0, len(apps))
	for _, app := range apps {
		names = append(names, app.Name)
	}
	return names
}

// TestGeneratedGitignoreCoversProjectLocalArtifacts verifies generated projects exclude common local-only files without hiding tracked build outputs.
func TestGeneratedGitignoreCoversProjectLocalArtifacts(t *testing.T) {
	data, err := templatesFS.ReadFile(".gitignore.tmpl")
	if err != nil {
		t.Fatalf("read gitignore template: %v", err)
	}

	patterns := make(map[string]bool)
	for _, pattern := range strings.Split(string(data), "\n") {
		patterns[pattern] = true
	}
	for _, expected := range []string{
		"storage/",
		"/deploy/*/.env",
		"/deploy/*/.env.*",
		"!/deploy/*/.env.example",
		"/deploy/*/.gitignore",
		"/deploy/*/compose.yaml",
		"/deploy/*/forj.deploy.yml",
		"*.log",
		"node_modules/",
		".env.backup",
		".DS_Store",
		"Thumbs.db",
		"/.codex/",
		"/.cursor/",
		"/.idea/",
		"/.nova/",
		"/.vscode/",
		"/.zed/",
	} {
		if !patterns[expected] {
			t.Errorf("generated gitignore missing %q", expected)
		}
	}
	for _, tracked := range []string{"dist/", "vendor/"} {
		if patterns[tracked] {
			t.Errorf("generated gitignore unexpectedly hides trackable path %q", tracked)
		}
	}
}

// TestGeneratedGitignoreProtectsEveryDeploymentTarget checks Git's rules for private inputs and shared configuration.
func TestGeneratedGitignoreProtectsEveryDeploymentTarget(t *testing.T) {
	data, err := templatesFS.ReadFile(".gitignore.tmpl")
	if err != nil {
		t.Fatal(err)
	}
	for _, source := range []struct {
		name string
		data []byte
	}{
		{"new", data},
		{"existing", []byte("# Owner rules\nlocal-notes/\n!.env.example\n")},
	} {
		t.Run(source.name, func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join(root, ".gitignore")
			if err := os.WriteFile(path, source.data, 0o644); err != nil {
				t.Fatal(err)
			}
			if err := ensureGitignoreEnvironmentRules(path); err != nil {
				t.Fatal(err)
			}
			first, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.HasPrefix(first, source.data) {
				t.Fatal("rerender replaced owner ignore rules")
			}
			if err := ensureGitignoreEnvironmentRules(path); err != nil {
				t.Fatal(err)
			}
			second, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(first, second) {
				t.Fatal("second rerender changed ignore rules")
			}
			cmd := exec.Command("git", "init", "--quiet", root)
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("initialize fixture repository %v\n%s", err, output)
			}
			for _, tc := range []struct {
				path    string
				ignored bool
			}{
				{"deploy/production/.env", true},
				{"deploy/staging/.env", true},
				{"deploy/team-preview/.env", true},
				{"deploy/staging/.env.private", true},
				{"deploy/staging/.env.example", false},
				{"deploy.yaml", false},
				{"deploy/production/compose.override.yaml", false},
				{"deploy/staging/compose.override.yaml", false},
				{".env.example", false},
			} {
				t.Run(tc.path, func(t *testing.T) {
					cmd := exec.Command("git", "-C", root, "check-ignore", "--no-index", "--quiet", tc.path)
					err := cmd.Run()
					if err != nil {
						var exitErr *exec.ExitError
						if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
							t.Fatalf("check ignore %v", err)
						}
					}
					if got := err == nil; got != tc.ignored {
						t.Errorf("ignored %q = %v, want %v", tc.path, got, tc.ignored)
					}
				})
			}
		})
	}
}

// TestGeneratedProjectReadmeExplainsSharedDeployments checks the runtime selection guide emitted for an HTTP Project.
func TestGeneratedProjectReadmeExplainsSharedDeployments(t *testing.T) {
	root := t.TempDir()
	workspace, err := resolveProjectRenderWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	renderer := &ProjectRenderer{
		workspace: workspace,
		config: &project.Config{
			ProjectName: "Parcel Pilot",
			Render:      project.RenderConfig{Components: project.Components{WebAPI: true}},
		},
		stats: &renderStats{},
	}
	if err := renderer.writeTemplatesOnce([]string{"README.md.tmpl"}); err != nil {
		t.Fatal(err)
	}
	readme, err := os.ReadFile(filepath.Join(root, "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{
		"forj use production\nforj ps\nforj logs -f",
		"forj use local",
		"for this user and checkout across terminals",
		"Runtime commands use the selected target",
		"If `deploy.yaml` has one target, `forj deploy` still defaults to it",
		"Source commands such as `forj build`",
		"Production secrets and release history stay on the Docker host",
		"deploy.yaml",
		"deploy/<target>/compose.override.yaml",
		"forj deploy:ci --target production",
		"The generated workflow uses that target with `--no-interaction`",
		"After a push workflow named `CI` exists for `main`",
		"Replace `production` with your target name in `deploy.yaml`",
		"forj deploy:ci --target production --on push",
	} {
		if !strings.Contains(string(readme), expected) {
			t.Errorf("generated deployment guide missing %q", expected)
		}
	}
	for _, obsolete := range []string{"deployment console", "Type `exit`", "Restore it before deploying", "deploy/production.yml"} {
		if strings.Contains(string(readme), obsolete) {
			t.Errorf("generated deployment guide includes %q", obsolete)
		}
	}
}

// TestGeneratedProjectReadmeBrandsNewProjectsWithoutReplacingOwnerDocumentation verifies the initial guide is useful while remaining project-owned.
func TestGeneratedProjectReadmeBrandsNewProjectsWithoutReplacingOwnerDocumentation(t *testing.T) {
	root := t.TempDir()
	workspace, err := resolveProjectRenderWorkspace(root)
	if err != nil {
		t.Fatalf("resolve render workspace: %v", err)
	}
	renderer := &ProjectRenderer{
		workspace: workspace,
		config: &project.Config{
			ProjectName: "Parcel Pilot",
		},
		stats: &renderStats{},
	}

	if err := renderer.writeTemplatesOnce([]string{"README.md.tmpl"}); err != nil {
		t.Fatalf("render project README: %v", err)
	}
	readmePath := filepath.Join(root, "README.md")
	readme, err := os.ReadFile(readmePath)
	if err != nil {
		t.Fatalf("read project README: %v", err)
	}
	for _, expected := range []string{
		"twitter-banner.png",
		"# Parcel Pilot",
		"go run ./cmd/app --help",
		"forj build",
		"go test ./...",
		"https://goforj.dev",
	} {
		if !strings.Contains(string(readme), expected) {
			t.Errorf("generated project README missing %q", expected)
		}
	}

	const ownerContent = "# Parcel Pilot\n\nTeam-owned deployment notes.\n"
	if err := os.WriteFile(readmePath, []byte(ownerContent), 0o644); err != nil {
		t.Fatalf("write owner README: %v", err)
	}
	if err := renderer.writeTemplatesOnce([]string{"README.md.tmpl"}); err != nil {
		t.Fatalf("rerender project README: %v", err)
	}
	preserved, err := os.ReadFile(readmePath)
	if err != nil {
		t.Fatalf("read preserved project README: %v", err)
	}
	if string(preserved) != ownerContent {
		t.Fatalf("owner README changed:\n%s", preserved)
	}
}

// TestDeveloperServiceGuideUsesDedicatedGeneratedPath preserves an existing generic container README.
func TestDeveloperServiceGuideUsesDedicatedGeneratedPath(t *testing.T) {
	root := t.TempDir()
	workspace, err := resolveProjectRenderWorkspace(root)
	if err != nil {
		t.Fatalf("resolve render workspace: %v", err)
	}
	ownerPath := filepath.Join(root, "containers", "README.md")
	if err := os.MkdirAll(filepath.Dir(ownerPath), 0o755); err != nil {
		t.Fatalf("create containers directory: %v", err)
	}
	const ownerContent = "# Owner container notes\n"
	if err := os.WriteFile(ownerPath, []byte(ownerContent), 0o644); err != nil {
		t.Fatalf("write owner README: %v", err)
	}

	renderer := &ProjectRenderer{workspace: workspace, stats: &renderStats{}}
	if err := renderer.renderTemplateFile(
		"containers/goforj-development-services.md",
		"containers/goforj-development-services.md.tmpl",
		nil,
	); err != nil {
		t.Fatalf("render developer-service guide: %v", err)
	}
	owner, err := os.ReadFile(ownerPath)
	if err != nil {
		t.Fatalf("read owner README: %v", err)
	}
	if string(owner) != ownerContent {
		t.Fatalf("owner README changed: %q", owner)
	}
	generated, err := os.ReadFile(filepath.Join(root, "containers", "goforj-development-services.md"))
	if err != nil {
		t.Fatalf("read generated developer-service guide: %v", err)
	}
	generatedText := strings.ReplaceAll(string(generated), "\r\n", "\n")
	if !strings.HasPrefix(generatedText, "<!-- Code generated by GoForj. DO NOT EDIT. -->\n") {
		t.Fatalf("generated guide omitted ownership marker:\n%s", generated)
	}
}

func TestCoreModulesNeedingSyncSkipsPinnedAndReplacedModules(t *testing.T) {
	root := t.TempDir()
	goModPath := filepath.Join(root, "go.mod")
	body := `module example.test/app

go 1.25

require (
	goforj.dev/web v0.5.2
	goforj.dev/queue v0.1.0
	goforj.dev/cache v0.1.0
)

replace goforj.dev/cache => ../cache
`
	if err := os.WriteFile(goModPath, []byte(body), 0o644); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}

	pending, skipped, err := coreModulesNeedingSync(goModPath, []string{
		"goforj.dev/web@v0.5.2",
		"goforj.dev/queue@v0.2.1",
		"goforj.dev/cache@" + coredeps.MustVersionFor("goforj.dev/cache"),
		"goforj.dev/storage@" + coredeps.MustVersionFor("goforj.dev/storage"),
	})
	if err != nil {
		t.Fatalf("coreModulesNeedingSync returned error: %v", err)
	}

	want := []string{
		"goforj.dev/queue@v0.2.1",
		"goforj.dev/storage@" + coredeps.MustVersionFor("goforj.dev/storage"),
	}
	if !reflect.DeepEqual(pending, want) {
		t.Fatalf("pending modules = %#v, want %#v", pending, want)
	}
	if skipped != 2 {
		t.Fatalf("skipped modules = %d, want 2", skipped)
	}
}

// TestSyncCoreLibrariesUsesGoModEditWithoutResolvingGraph verifies rendering can pin sibling modules before the generated dependency graph is complete.
func TestSyncCoreLibrariesUsesGoModEditWithoutResolvingGraph(t *testing.T) {
	root := t.TempDir()

	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.test/app\n\ngo 1.25\n"), 0o644); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}

	renderer := unitProjectRenderer(t)
	renderer.config = &project.Config{Render: project.RenderConfig{Components: project.Components{Cache: true}}}
	if err := renderer.syncCoreLibrariesInDir(root); err != nil {
		t.Fatalf("syncCoreLibraries returned error: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatalf("read go.mod: %v", err)
	}
	text := string(data)
	for _, want := range []string{
		"goforj.dev/web " + coredeps.MustVersionFor("goforj.dev/web"),
		"goforj.dev/cache " + coredeps.MustVersionFor("goforj.dev/cache"),
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("expected go.mod to contain %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "goforj.dev/events ") {
		t.Fatalf("Events-disabled renderer added Events modules:\n%s", text)
	}
	if strings.Contains(text, "goforj.dev/queue ") {
		t.Fatalf("Jobs-disabled renderer added Queue modules:\n%s", text)
	}
	if len(renderer.lines) != 1 || !strings.Contains(renderer.lines[0], "sync core libs") {
		t.Fatalf("expected sync core libs render line, got %#v", renderer.lines)
	}
}

func TestSyncCoreLibrariesAddsTemplDependencyForTemplStarter(t *testing.T) {
	root := t.TempDir()

	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.test/app\n\ngo 1.25\n"), 0o644); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}

	renderer := unitProjectRenderer(t)
	renderer.config = &project.Config{}
	renderer.config.Render.StarterKit = project.StarterKitTemplHTMX
	if err := renderer.syncCoreLibrariesInDir(root); err != nil {
		t.Fatalf("syncCoreLibraries returned error: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatalf("read go.mod: %v", err)
	}
	want := "github.com/a-h/templ " + coredeps.MustVersionFor("github.com/a-h/templ")
	if !strings.Contains(string(data), want) {
		t.Fatalf("expected go.mod to contain %q:\n%s", want, string(data))
	}
}

func TestGrafanaSeedComposeStopsQuickly(t *testing.T) {
	components := project.DefaultSelectedComponents()
	plan := defaultResourcePlanForTest(t, components)
	_, template := renderResourceTemplates(t, components, plan, project.LocalServiceIntent{})
	for _, token := range []string{
		"grafana-data-init:",
		"chown -R",
		"chmod -R a+rwX /var/lib/grafana",
		"service_completed_successfully",
		"./_data/grafana:/var/lib/grafana",
		"image: victoriametrics/vmagent:v1.120.0",
		"image: grafana/grafana:12.0.2",
		"image: curlimages/curl:8.10.1",
		"./containers/observability/vmagent:/etc/vmagent:ro",
		"./containers/observability/grafana/provisioning:/etc/grafana/provisioning:ro",
		"./containers/observability/grafana/dashboards:/etc/grafana/dashboards:ro",
		"./containers/observability/grafana/seed-dashboards.sh:/seed-dashboards.sh:ro",
		"source: ./containers/observability/vmagent/prometheus.yml",
		"target: /etc/vmagent/prometheus.yml",
		"source: ./containers/observability/vmagent/metrics-targets.json",
		"target: /etc/vmagent/metrics-targets.json",
		"source: ./containers/observability/grafana/provisioning",
		"source: ./containers/observability/grafana/dashboards",
		"source: ./containers/observability/grafana/seed-dashboards.sh",
		"create_host_path: false",
		`command: ["sh", "/seed-dashboards.sh"]`,
	} {
		if strings.Contains(template, token) {
			t.Fatalf("expected docker compose template not to contain %q\n%s", token, template)
		}
	}
	for _, token := range []string{
		"grafana:\n    driver: local",
		"grafana:/var/lib/grafana",
		"build:\n      context: ./containers/observability/vmagent",
		"build:\n      context: ./containers/observability/grafana",
		"dockerfile: Dockerfile.seed",
		`entrypoint: ["sh"]`,
		`command: ["/seed-dashboards.sh"]`,
	} {
		if !strings.Contains(template, token) {
			t.Fatalf("expected docker compose template to contain %q\n%s", token, template)
		}
	}
	seedIndex := strings.Index(template, "  grafana-seed:")
	if seedIndex < 0 {
		t.Fatal("expected docker compose template to include grafana-seed")
	}
	seedBlock := template[seedIndex:]
	if endIndex := strings.Index(seedBlock, "\n{{- end }}"); endIndex >= 0 {
		seedBlock = seedBlock[:endIndex]
	}
	if !strings.Contains(seedBlock, "stop_grace_period: 1s") {
		t.Fatalf("expected grafana-seed to stop quickly during dev shutdown:\n%s", seedBlock)
	}
}

func TestObservabilityDockerfilesBakeRuntimeAssets(t *testing.T) {
	cases := []struct {
		path string
		want []string
	}{
		{
			path: filepath.Join("..", "..", "templates", "containers", "observability", "vmagent", "Dockerfile.tmpl"),
			want: []string{
				"FROM victoriametrics/vmagent:v1.120.0",
				"COPY prometheus.yml /etc/vmagent/prometheus.yml",
				"COPY metrics-targets.json /etc/vmagent/metrics-targets.json",
			},
		},
		{
			path: filepath.Join("..", "..", "templates", "containers", "observability", "grafana", "Dockerfile.tmpl"),
			want: []string{
				"FROM grafana/grafana:12.0.2",
				"COPY provisioning /etc/grafana/provisioning",
				"COPY dashboards /etc/grafana/dashboards",
			},
		},
		{
			path: filepath.Join("..", "..", "templates", "containers", "observability", "grafana", "Dockerfile.seed.tmpl"),
			want: []string{
				"FROM curlimages/curl:8.10.1",
				"COPY seed-dashboards.sh /seed-dashboards.sh",
			},
		},
	}
	for _, tc := range cases {
		data, err := os.ReadFile(tc.path)
		if err != nil {
			t.Fatalf("read %s: %v", tc.path, err)
		}
		template := string(data)
		for _, token := range tc.want {
			if !strings.Contains(template, token) {
				t.Fatalf("%s missing %q\n%s", tc.path, token, template)
			}
		}
	}

	data, err := os.ReadFile(filepath.Join("..", "..", "templates", "containers", "observability", "vmagent", "metrics-targets.json.tmpl"))
	if err != nil {
		t.Fatalf("read metrics targets template: %v", err)
	}
	template := string(data)
	for _, token := range []string{
		"host.docker.internal:3000",
		`"app": "app"`,
		`"environment": "local"`,
		`"process": "app"`,
		`"service": {{ .ProjectName | printf "%q" }}`,
	} {
		if !strings.Contains(template, token) {
			t.Fatalf("metrics targets template missing %q\n%s", token, template)
		}
	}
}

// TestGrafanaSeedScriptWaitsForProvisionedDashboards prevents the seeder from mutating Grafana's read-only provisioned resources.
func TestGrafanaSeedScriptWaitsForProvisionedDashboards(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "templates", "containers", "observability", "grafana", "seed-dashboards.sh.tmpl"))
	if err != nil {
		t.Fatalf("read grafana seed script template: %v", err)
	}
	template := string(data)
	for _, token := range []string{
		`curl -sS -u "${auth}" -o /dev/null -w "%{http_code}" "${grafana_url}/api/user"`,
		`[ "${status}" = "200" ]`,
		`/api/dashboards/uid/${uid}" >/dev/null 2>/dev/null`,
		"dashboard_is_starred",
		"/api/user/stars/dashboard/uid/",
		"/api/org/preferences",
	} {
		if !strings.Contains(template, token) {
			t.Fatalf("expected grafana seed script template to contain %q\n%s", token, template)
		}
	}
	for _, token := range []string{
		"/api/health",
		"/api/datasources/uid/goforj-victoriametrics",
		"/api/dashboards/db",
		`"overwrite":true`,
		"for file in /dashboards/*.json",
		"|| true",
	} {
		if strings.Contains(template, token) {
			t.Fatalf("expected grafana seed script template not to contain %q\n%s", token, template)
		}
	}
	for _, token := range []string{
		"curl -fsS -u \"${auth}\" \"${grafana_url}/api/dashboards/uid/${uid}\" >/dev/null; do",
		"curl -fsS -u \"${auth}\" \"${grafana_url}/api/dashboards/uid/${uid}\" >/dev/null do",
	} {
		if strings.Contains(template, token) {
			t.Fatalf("expected grafana seed script template not to contain noisy wait loop %q\n%s", token, template)
		}
	}
}

func TestNormalizeGrafanaDevTasks(t *testing.T) {
	tasks := []project.DevTask{
		{Name: "Run Docker Compose", Cmd: "docker-compose up -d --build --scale grafana-seed=0"},
		{Name: "Seed Grafana Dashboards", Cmd: "docker-compose up -d --force-recreate grafana-seed"},
	}

	components := project.Components{Grafana: true}
	if !normalizeDockerComposeUpTask(&tasks, components) {
		t.Fatal("expected docker compose up task to be normalized")
	}
	if !removeGrafanaSeedTask(&tasks) {
		t.Fatal("expected grafana seed task to be removed")
	}

	want := []project.DevTask{
		{Name: "Run Docker Compose", Cmd: "docker-compose up -d"},
	}
	if !reflect.DeepEqual(tasks, want) {
		t.Fatalf("tasks = %#v, want %#v", tasks, want)
	}
}

func TestRemoveGrafanaSeedTask(t *testing.T) {
	tasks := []project.DevTask{
		{Name: "Run Docker Compose", Cmd: "docker-compose up -d"},
		{Name: "Seed Grafana Dashboards", Cmd: "docker-compose run --rm --no-deps grafana-seed"},
	}

	if !removeGrafanaSeedTask(&tasks) {
		t.Fatal("expected grafana seed task to be removed")
	}

	want := []project.DevTask{{Name: "Run Docker Compose", Cmd: "docker-compose up -d"}}
	if !reflect.DeepEqual(tasks, want) {
		t.Fatalf("tasks = %#v, want %#v", tasks, want)
	}
}

// TestNormalizeDockerComposeDownTask upgrades generated teardown without rewriting owner customizations.
func TestNormalizeDockerComposeDownTask(t *testing.T) {
	tasks := []project.DevTask{
		{Name: "Docker Compose Down", Cmd: "docker-compose down"},
		{Name: "Docker Compose Down", Cmd: "docker compose down --timeout 5"},
	}

	if !normalizeDockerComposeDownTask(&tasks) {
		t.Fatal("expected legacy generated Compose teardown to be normalized")
	}
	want := []project.DevTask{
		{Name: "Docker Compose Down", Cmd: dockerComposeDownDevCommand()},
		{Name: "Docker Compose Down", Cmd: "docker compose down --timeout 5"},
	}
	if !reflect.DeepEqual(tasks, want) {
		t.Fatalf("tasks = %#v, want %#v", tasks, want)
	}
	if normalizeDockerComposeDownTask(&tasks) {
		t.Fatal("current and customized Compose teardown tasks should be stable")
	}
}

func TestDatabaseComposeDataUsesNamedVolumes(t *testing.T) {
	components := project.DefaultSelectedComponents()
	plan := defaultResourcePlanForTest(t, components)
	_, template := renderResourceTemplates(t, components, plan, project.LocalServiceIntent{})
	for _, token := range []string{
		"mariadb:\n    driver: local",
		"victoriametrics:\n    driver: local",
		"grafana:\n    driver: local",
		"mariadb:/var/lib/mysql",
		"victoriametrics:/victoria-metrics-data",
		"grafana:/var/lib/grafana",
	} {
		if !strings.Contains(template, token) {
			t.Fatalf("expected docker compose template to contain %q\n%s", token, template)
		}
	}
	for _, token := range []string{
		"./_data/mariadb:/var/lib/mysql",
		"./_data/postgres:/var/lib/postgresql/data",
		"./_data/victoriametrics:/victoria-metrics-data",
		"./_data/grafana:/var/lib/grafana",
	} {
		if strings.Contains(template, token) {
			t.Fatalf("expected docker compose template not to contain %q\n%s", token, template)
		}
	}
	postgresComponents := project.Components{DatabasePostgres: true, Docker: true}
	postgresPlan := defaultResourcePlanForTest(t, postgresComponents)
	_, postgresTemplate := renderResourceTemplates(t, postgresComponents, postgresPlan, project.LocalServiceIntent{})
	for _, token := range []string{"postgres:\n    driver: local", "postgres:/var/lib/postgresql/data"} {
		if !strings.Contains(postgresTemplate, token) {
			t.Fatalf("expected Postgres Compose template to contain %q\n%s", token, postgresTemplate)
		}
	}
}

func TestNextStepsIncludeVueAuthLoginHint(t *testing.T) {
	renderer := &ProjectRenderer{workspace: currentProjectRenderWorkspace(t), config: &project.Config{
		Render: project.RenderConfig{
			StarterKit: project.StarterKitVue,
			Components: project.Components{
				WebUI:          true,
				Auth:           true,
				DatabaseSQLite: true,
			},
		},
	}}

	steps := strings.Join(renderer.nextSteps(), "\n")
	for _, want := range []string{
		"Sign into the Vue app locally",
		"admin",
		"Create a user", "bin/app auth:create-user",
	} {
		if !strings.Contains(steps, want) {
			t.Fatalf("expected next steps to contain %q:\n%s", want, steps)
		}
	}

	if strings.Contains(steps, "--password") || strings.Contains(steps, "auth:create-user --help") {
		t.Fatalf("expected user creation flags to stay in command help:\n%s", steps)
	}
	renderer.config.Render.Components.Auth = false
	steps = strings.Join(renderer.nextSteps(), "\n")
	if strings.Contains(steps, "auth:create-user") {
		t.Fatalf("expected auth login hint to be omitted without auth:\n%s", steps)
	}
}

// TestNextStepsUseQuietFrontendInstallCommand keeps the manual path aligned with generated dev setup.
func TestNextStepsUseQuietFrontendInstallCommand(t *testing.T) {
	renderer := &ProjectRenderer{workspace: currentProjectRenderWorkspace(t), config: &project.Config{
		Render: project.RenderConfig{
			StarterKit: project.StarterKitVue,
			Components: project.Components{WebUI: true},
		},
	}}

	renderer.workspace.root = t.TempDir()
	if strings.Contains(strings.Join(renderer.nextSteps(), " "), "npm install") {
		t.Fatal("missing manifest should not suggest npm")
	}
	dir := filepath.Join(renderer.workspace.root, newFrontendAsset().Root)
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte("{}"), 0644); err != nil {
		t.Fatal(err)
	}
	steps := strings.Join(renderer.nextSteps(), "\n")
	want := "cd cmd/app/frontend && " + generatedFrontendNPMInstallCommand
	if !strings.Contains(steps, want) {
		t.Fatalf("expected next steps to contain %q:\n%s", want, steps)
	}
}

// TestRenderWebUIKeepsFrontendInsideTheDefaultApp prevents template-relative paths from creating a second project-root frontend.
func TestRenderWebUIKeepsFrontendInsideTheDefaultApp(t *testing.T) {
	root := t.TempDir()
	config := &project.Config{
		ProjectName:  "FrontendLayout",
		GoModuleName: "example.com/frontend-layout",
		Render: project.RenderConfig{
			Components: project.Components{
				CLI:   true,
				WebUI: true,
			},
		},
	}
	data, err := yaml.Marshal(config)
	if err != nil {
		t.Fatalf("marshal config: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, ".goforj.yml"), data, 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	renderer := unitProjectRenderer(t)
	if err := renderer.Render(ComponentRenderInput{renderAll: true, root: root}); err != nil {
		t.Fatalf("render Web UI project: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "frontend")); !os.IsNotExist(err) {
		t.Fatalf("project-root frontend exists after render: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "cmd", "app", "frontend", "dist", "index.html")); err != nil {
		t.Fatalf("default App frontend placeholder missing: %v", err)
	}
	assertProjectRendererFileContains(t, filepath.Join(root, ".env"), "APP_DIAG_TOKEN=")
}

// TestRenderUpgradeAddsMaintenanceCommandsWithoutReplacingAppCommands verifies existing default and named Apps gain the framework command surface.
func TestRenderUpgradeAddsMaintenanceCommandsWithoutReplacingAppCommands(t *testing.T) {
	root := t.TempDir()
	config := &project.Config{
		ProjectName:  "MaintenanceUpgrade",
		GoModuleName: "example.com/maintenance-upgrade",
		Render: project.RenderConfig{
			Components: project.Components{WebAPI: true},
		},
		Apps: map[string]project.AppConfig{
			"billing": {Components: project.Components{Jobs: true}},
		},
	}
	data, err := yaml.Marshal(config)
	if err != nil {
		t.Fatalf("marshal config: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, ".goforj.yml"), data, 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	renderer := unitProjectRenderer(t)
	if err := renderer.Render(ComponentRenderInput{renderAll: true, root: root}); err != nil {
		t.Fatalf("initial render: %v", err)
	}
	if err := renderer.renderApp(project.DefaultNamedApp("billing")); err != nil {
		t.Fatalf("render named App fixture: %v", err)
	}
	environmentPath := filepath.Join(root, ".env")
	environment, err := os.ReadFile(environmentPath)
	if err != nil {
		t.Fatalf("read initial environment: %v", err)
	}
	legacyLines := make([]string, 0)
	for _, line := range strings.Split(string(environment), "\n") {
		if strings.HasPrefix(line, "APP_MAINTENANCE_") {
			continue
		}
		legacyLines = append(legacyLines, line)
	}
	if err := os.WriteFile(environmentPath, []byte(strings.Join(legacyLines, "\n")), 0o600); err != nil {
		t.Fatalf("write legacy environment fixture: %v", err)
	}
	commandPaths := []string{filepath.Join(root, "app", "commands.go")}
	for _, path := range commandPaths {
		source, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		if err := os.WriteFile(path, append(source, []byte("\n// user customization\n")...), 0o644); err != nil {
			t.Fatalf("customize %s: %v", path, err)
		}
	}
	if err := renderer.Render(ComponentRenderInput{renderAll: true, root: root}); err != nil {
		t.Fatalf("upgrade render: %v", err)
	}
	for _, path := range commandPaths {
		assertProjectRendererFileContains(t, path, "// user customization")
	}
	for _, path := range []string{filepath.Join(root, "app", "root_cmd.go")} {
		assertProjectRendererFileContains(t, path,
			`/internal/maintenance"`,
			"MaintenanceEnableCmd  maintenance.EnableCmd",
			"MaintenanceDisableCmd maintenance.DisableCmd",
		)
	}
	for _, path := range []string{
		filepath.Join(root, ".env"),
		filepath.Join(root, ".env.example"),
		filepath.Join(root, ".env.testing"),
	} {
		assertProjectRendererFileContains(t, path,
			"APP_MAINTENANCE_ENABLED=",
			"APP_MAINTENANCE_DRIVER=",
			"APP_MAINTENANCE_STORE=",
		)
	}
}

// TestExplicitRuntimeComponentRenderIncludesMaintenancePrerequisite verifies each incremental HTTP path receives the shared package.
func TestExplicitRuntimeComponentRenderIncludesMaintenancePrerequisite(t *testing.T) {
	tests := []struct {
		name       string
		components project.Components
	}{
		{name: "web api", components: project.Components{WebAPI: true}},
		{name: "web ui", components: project.Components{WebUI: true}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			config := &project.Config{
				ProjectName:  "MaintenanceIncremental",
				GoModuleName: "example.com/maintenance-incremental",
				Render: project.RenderConfig{
					Components: project.Components{CLI: true},
				},
			}
			data, err := yaml.Marshal(config)
			if err != nil {
				t.Fatalf("marshal config: %v", err)
			}
			if err := os.WriteFile(filepath.Join(root, ".goforj.yml"), data, 0o644); err != nil {
				t.Fatalf("write config: %v", err)
			}
			renderer := unitProjectRenderer(t)
			if err := renderer.Render(ComponentRenderInput{renderAll: true, root: root}); err != nil {
				t.Fatalf("render base project: %v", err)
			}
			if err := renderer.Render(ComponentRenderInput{components: test.components, root: root}); err != nil {
				t.Fatalf("render explicit component: %v", err)
			}
			for _, relativePath := range []string{
				filepath.Join("internal", "maintenance", "state.go"),
				filepath.Join("internal", "maintenance", "cmd.go"),
			} {
				if _, err := os.Stat(filepath.Join(root, relativePath)); err != nil {
					t.Fatalf("maintenance prerequisite %s missing: %v", relativePath, err)
				}
			}
		})
	}
}

func TestNextStepsUseSimpleLocalServicesCommand(t *testing.T) {
	renderer := &ProjectRenderer{workspace: currentProjectRenderWorkspace(t), config: &project.Config{
		Render: project.RenderConfig{
			Components: project.Components{
				Observability: true,
				Grafana:       true,
			},
		},
	}}

	steps := strings.Join(renderer.nextSteps(), "\n")
	if !strings.Contains(steps, "Start local services") || !strings.Contains(steps, "forj up") {
		t.Fatalf("expected next steps to use simple local services command:\n%s", steps)
	}
	if strings.Contains(steps, "Start observability services") {
		t.Fatalf("expected next steps not to describe docker compose as observability-only:\n%s", steps)
	}
	for _, token := range []string{
		"--scale grafana-seed=0",
		"docker-compose run --rm --no-deps grafana-seed",
		"victoriametrics vmagent grafana grafana-seed",
	} {
		if strings.Contains(steps, token) {
			t.Fatalf("expected next steps not to contain %q:\n%s", token, steps)
		}
	}
}

// TestRunWireGenerateRunsAppDirsInParallel requires both Wire processes to reach a barrier before either can finish.
func TestRunWireGenerateRunsAppDirsInParallel(t *testing.T) {
	root := t.TempDir()
	for _, path := range []string{
		filepath.Join("app", "wire"),
		filepath.Join("app", "billing", "wire"),
		filepath.Join("cmd", "billing"),
	} {
		if err := os.MkdirAll(filepath.Join(root, path), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", path, err)
		}
	}
	testkit.WriteAppLauncher(t, filepath.Join(root, "cmd", "billing", "main.go"))
	t.Chdir(t.TempDir())

	toolsDir := t.TempDir()
	wirePath := filepath.Join(toolsDir, "wire")
	barrierDir := t.TempDir()
	t.Setenv("FORJ_TEST_WIRE_BARRIER", barrierDir)
	wireScript := `#!/bin/sh
set -eu
case "$PWD" in
  */app/wire) marker=default ;;
  */app/billing/wire) marker=billing ;;
  *) printf 'unexpected Wire directory: %s\n' "$PWD" >&2; exit 1 ;;
esac
: > "$FORJ_TEST_WIRE_BARRIER/$marker.started"
attempt=0
while [ ! -f "$FORJ_TEST_WIRE_BARRIER/default.started" ] || [ ! -f "$FORJ_TEST_WIRE_BARRIER/billing.started" ]; do
  attempt=$((attempt + 1))
  if [ "$attempt" -ge 1000 ]; then
    printf 'Wire process %s never reached the peer startup barrier\n' "$marker" >&2
    exit 1
  fi
  sleep 0.01
done
`
	if err := os.WriteFile(wirePath, []byte(wireScript), 0o755); err != nil {
		t.Fatalf("write fake wire: %v", err)
	}
	t.Setenv("PATH", toolsDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	renderer := unitProjectRenderer(t)
	if err := renderer.beginRenderInvocation(root); err != nil {
		t.Fatalf("begin render invocation: %v", err)
	}
	if err := renderer.runWireGenerate(); err != nil {
		t.Fatalf("runWireGenerate returned error: %v", err)
	}
	for _, marker := range []string{"default.started", "billing.started"} {
		if _, err := os.Stat(filepath.Join(barrierDir, marker)); err != nil {
			t.Fatalf("Wire startup marker %s: %v", marker, err)
		}
	}
}

// TestRuntimeAppMetadataUsesCompiledAppOrder verifies filesystem discovery retains deterministic runtime defaults.
func TestRuntimeAppMetadataUsesCompiledAppOrder(t *testing.T) {
	root := t.TempDir()
	originalWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	if err := os.Chdir(root); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	defer func() { _ = os.Chdir(originalWD) }()

	testkit.WriteAppLauncher(t, filepath.Join("cmd", "billing", "main.go"))
	testkit.WriteAppLauncher(t, filepath.Join("cmd", "customer-portal", "main.go"))

	components := project.Components{CLI: true, WebAPI: true}
	config := &project.Config{Render: project.RenderConfig{Components: components}}
	got := currentProjectRenderWorkspace(t).runtimeAppMetadataForRender(config)
	want := []runtimeAppMetadata{
		{Name: "app", Index: 0, EnvPrefix: "", HTTPPort: 3000, RuntimeBase: 10000, Components: components},
		{Name: "billing", Index: 1, EnvPrefix: "BILLING", HTTPPort: 3001, RuntimeBase: 10010, Components: components},
		{Name: "customer-portal", Index: 2, EnvPrefix: "CUSTOMER_PORTAL", HTTPPort: 3002, RuntimeBase: 10020, Components: components},
	}
	if len(got) != len(want) {
		t.Fatalf("metadata length = %d, want %d: %#v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("metadata[%d] = %#v, want %#v", i, got[i], want[i])
		}
	}
}

// TestRuntimeAppMetadataUsesStableConfiguredAppComponents verifies configured Apps are present before discovery without leaking sibling choices.
func TestRuntimeAppMetadataUsesStableConfiguredAppComponents(t *testing.T) {
	root := t.TempDir()
	originalWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	if err := os.Chdir(root); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	defer func() { _ = os.Chdir(originalWD) }()

	testkit.WriteAppLauncher(t, filepath.Join("cmd", "billing", "main.go"))
	config := &project.Config{
		Render: project.RenderConfig{Components: project.Components{CLI: true}},
		Apps: map[string]project.AppConfig{
			"accounts":  {Components: project.Components{CLI: true, Auth: true}},
			"reporting": {Components: project.Components{CLI: true, DatabasePostgres: true}},
		},
	}

	got := currentProjectRenderWorkspace(t).runtimeAppMetadataForRender(config)
	wantNames := []string{"app", "accounts", "billing", "reporting"}
	if len(got) != len(wantNames) {
		t.Fatalf("metadata length = %d, want %d: %#v", len(got), len(wantNames), got)
	}
	for index, name := range wantNames {
		if got[index].Name != name || got[index].Index != index {
			t.Fatalf("metadata[%d] = %#v, want App %q at index %d", index, got[index], name, index)
		}
	}
	if !got[1].Components.DatabaseMySQL || got[1].Components.DatabasePostgres {
		t.Fatalf("accounts components leaked from reporting App: %#v", got[1].Components)
	}
	if got[2].Components != config.Render.Components {
		t.Fatalf("discovered billing components = %#v, want default App components %#v", got[2].Components, config.Render.Components)
	}
	if !got[3].Components.DatabasePostgres || got[3].Components.DatabaseMySQL {
		t.Fatalf("reporting components = %#v, want Postgres only", got[3].Components)
	}
}

// TestRenderPreservesStreamPackages keeps helpers and embedded assets with the migrations that use them.
func TestRenderPreservesStreamPackages(t *testing.T) {
	root := t.TempDir()
	originalWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	if err := os.Chdir(root); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	defer func() { _ = os.Chdir(originalWD) }()

	cfg := &project.Config{
		ProjectName:  "MigrationFanout",
		GoModuleName: "example.com/migrationfanout",
		Render: project.RenderConfig{
			Components: project.Components{
				CLI:            true,
				DatabaseSQLite: true,
			},
		},
	}
	data, err := yaml.Marshal(cfg)
	if err != nil {
		t.Fatalf("marshal config: %v", err)
	}
	if err := os.WriteFile(".goforj.yml", data, 0o644); err != nil {
		t.Fatalf("write .goforj.yml: %v", err)
	}

	writeProjectRendererTestFile(t, filepath.Join("migrations", "app", "default", "2026_01_01_000001_create_users.go"), "package migrations\nfunc init() { Migrations.Add(Change{}) }\ntype Change struct{}\nfunc (Change) Up() {}\n")
	writeProjectRendererTestFile(t, filepath.Join("migrations", "app", "analytics", "2026_01_02_000001_create_reports.go"), "package migrations\nfunc init() { Migrations.Add(Change{}) }\ntype Change struct{}\nfunc (Change) Up() {}\n")
	writeProjectRendererTestFile(t, filepath.Join("app", "billing", "root_cmd.go"), "package billingapp\n")

	writeProjectRendererTestFile(t, "migrations/app/default/helpers.go", "package migrations\nconst tableName = \"users\"\n")
	writeProjectRendererTestFile(t, "migrations/app/default/data/seed.sql", "SELECT 1")
	renderer := unitProjectRenderer(t)
	if err := renderer.Render(ComponentRenderInput{renderAll: true}); err != nil {
		t.Fatalf("render: %v", err)
	}

	assertProjectRendererTestFile(t, filepath.Join("migrations", "app", "default", "2026_01_01_000001_create_users.go"))
	assertProjectRendererTestFile(t, filepath.Join("migrations", "app", "analytics", "2026_01_02_000001_create_reports.go"))
	assertProjectRendererFileContains(t, "migrations/app/default/helpers.go", "tableName")
	assertProjectRendererFileContains(t, "migrations/app/default/data/seed.sql", "SELECT 1")
	assertProjectRendererFileContains(t, "migrations/migration_catalog_gen.go", "/migrations/app/default", "/migrations/app/analytics")
}

func TestRenderAppWritesNamedAppPackagesAndImports(t *testing.T) {
	root := t.TempDir()
	originalWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	if err := os.Chdir(root); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	defer func() { _ = os.Chdir(originalWD) }()

	renderer := &ProjectRenderer{
		workspace: currentProjectRenderWorkspace(t),
		config: &project.Config{
			GoModuleName: "example.com/test",
			Render: project.RenderConfig{
				Components: project.Components{WebAPI: true},
			},
		},
		stats: &renderStats{},
	}

	app := project.DefaultNamedApp("customer-portal")
	if err := renderer.renderApp(app); err != nil {
		t.Fatalf("renderApp returned error: %v", err)
	}

	assertProjectRendererFileContains(t, filepath.Join("cmd", "customer-portal", "main.go"),
		`"example.com/test/app/customer-portal/wire"`,
		`wire.LaunchApplication()`,
	)
	assertProjectRendererFileNotContains(t, filepath.Join("cmd", "customer-portal", "main.go"),
		`"example.com/test/app/customer-portal"`,
		`&customerportalapp.RootCmd{}`,
	)
	assertProjectRendererFileContains(t, filepath.Join("app", "customer-portal", "wire", "app.go"),
		`"example.com/test/app/customer-portal"`,
		`&customerportalapp.RootCmd{}`,
	)
	assertProjectRendererFileContains(t, filepath.Join("app", "customer-portal", "root_cmd.go"), "package customerportalapp")
	assertProjectRendererFileContains(t, filepath.Join("app", "customer-portal", "routes.go"), "package customerportalapp")
	assertProjectRendererFileContains(t, filepath.Join("app", "customer-portal", "wire", "inject_http.go"),
		`"example.com/test/app/customer-portal"`,
		"customerportalapp.ProvideRoutes",
	)

	commandsPath := filepath.Join("app", "customer-portal", "commands.go")
	customCommands := "package customerportalapp\n\n// custom\n"
	if err := os.WriteFile(commandsPath, []byte(customCommands), 0o644); err != nil {
		t.Fatalf("write custom commands: %v", err)
	}
	if err := renderer.renderApp(app); err != nil {
		t.Fatalf("rerender app returned error: %v", err)
	}
	content, err := os.ReadFile(commandsPath)
	if err != nil {
		t.Fatalf("read commands after rerender: %v", err)
	}
	if string(content) != customCommands {
		t.Fatalf("expected app-owned commands to be preserved, got:\n%s", content)
	}
}

func TestRenderAppTemplAuthUsesStarterUIInsteadOfAuthAPIController(t *testing.T) {
	root := t.TempDir()
	originalWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	if err := os.Chdir(root); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	defer func() { _ = os.Chdir(originalWD) }()

	renderer := &ProjectRenderer{
		workspace: currentProjectRenderWorkspace(t),
		config: &project.Config{
			GoModuleName: "example.com/test",
			Render: project.RenderConfig{
				Components: project.Components{
					WebAPI:         true,
					WebUI:          true,
					Auth:           true,
					DatabaseSQLite: true,
				},
				StarterKit: project.StarterKitTemplHTMX,
			},
		},
		stats: &renderStats{},
	}
	initializeDefaultResourceStateForTest(t, renderer)
	if err := renderer.renderApp(project.DefaultApp()); err != nil {
		t.Fatalf("renderApp returned error: %v", err)
	}

	routesPath := filepath.Join("app", "routes.go")
	assertProjectRendererFileContains(t, routesPath,
		"starterUIController.Routes()",
		"authService.RequireAuth",
	)
	assertProjectRendererFileNotContains(t, routesPath,
		"authController *authapp.Controller",
		"authController.LocalRoutes()",
	)

	injectPath := filepath.Join("app", "wire", "inject_http_controllers_app.go")
	assertProjectRendererFileContains(t, injectPath, "starterui.NewController")
	assertProjectRendererFileNotContains(t, injectPath,
		`"github.com/goforj/auth/authapp"`,
		"authapp.NewController",
	)
}

func TestRemoveLegacyInitialBuildTask(t *testing.T) {
	tasks := []project.DevTask{
		{Name: "Initial build", Cmd: "forj build -o ./bin/app"},
		{Name: "Run Docker Compose", Cmd: "docker-compose up -d"},
		{Name: "Initial build", Cmd: "make build"},
	}

	if !removeLegacyInitialBuildTask(&tasks) {
		t.Fatal("expected legacy initial build task to be removed")
	}
	want := []project.DevTask{
		{Name: "Run Docker Compose", Cmd: "docker-compose up -d"},
		{Name: "Initial build", Cmd: "make build"},
	}
	if !reflect.DeepEqual(tasks, want) {
		t.Fatalf("tasks = %#v, want %#v", tasks, want)
	}
}

// TestMigrateGeneratedDevWatchersBuildsNativeAppGraph verifies the conservative
// migration of a complete historical framework watcher set.
func TestMigrateGeneratedDevWatchersBuildsNativeAppGraph(t *testing.T) {
	workspace := projectRendererMigrationWorkspace(t, "ship", "worker")
	sentinelRoot := t.TempDir()
	writeProjectRendererTestFile(t, filepath.Join(sentinelRoot, "cmd", "intruder", "main.go"), "package main\n")
	t.Chdir(sentinelRoot)
	t.Setenv("FORJ_APP", "ship")
	config := &project.Config{
		Render: project.RenderConfig{
			Components: project.Components{WebAPI: true, WebUI: true},
			StarterKit: project.StarterKitVue,
		},
		Apps: map[string]project.AppConfig{
			"ship":   {Components: project.Components{CLI: true}},
			"worker": {Components: project.Components{CLI: true}},
		},
		Dev: project.DevConfig{
			Run: map[string]string{
				project.DefaultAppName: "run",
				"ship":                 "sync --once",
				"ghost":                "run",
			},
			Watches: []project.DevWatch{
				{
					Name:  "Build App",
					Watch: "-file .go -file .env -file .env.* -xdir forj -xdir _data -xfile app/wire/wire_gen\\.go$ -postpone",
					Exec:  "forj build -o ./bin/app",
				},
				{
					Name:  "Run App",
					Watch: "-file ./bin/app -file .env -file .env.*",
					Exec:  "./bin/app run",
				},
				{
					Name:  "NPM",
					Watch: "-cd ./cmd/app/frontend -xdir _data -xdir node_modules -xdir dist",
					Exec:  "npm run dev",
				},
				{
					Name:    "Docs",
					Include: []string{".md"},
					Exec:    "make docs",
				},
			},
		},
	}

	if !workspace.migrateGeneratedDevWatchers(config) {
		t.Fatal("expected generated watcher set to migrate")
	}
	if len(config.Dev.Watches) != 1 || config.Dev.Watches[0].Name != "Docs" {
		t.Fatalf("expected only custom watcher to remain, got %#v", config.Dev.Watches)
	}
	if config.Dev.Run != nil {
		t.Fatalf("expected legacy dev.run to be removed, got %#v", config.Dev.Run)
	}
	defaultApp, ok := config.Dev.Apps[project.DefaultAppName]
	wantBuild := conventionalDevAppBuildCommand(config, project.DefaultApp())
	wantRun := conventionalDevAppRuntimeCommand(project.DefaultApp())
	wantSPA := conventionalDevSPAConfig("./cmd/app/frontend")
	if !ok || defaultApp.Build == nil || !reflect.DeepEqual(*defaultApp.Build, wantBuild) ||
		defaultApp.Run == nil || !reflect.DeepEqual(*defaultApp.Run, wantRun) {
		t.Fatalf("expected native default app runtime, got %#v", defaultApp)
	}
	if spa := defaultApp.SPAs[generatedFrontendSPAName]; !reflect.DeepEqual(spa, wantSPA) {
		t.Fatalf("expected default frontend ownership, got %#v", defaultApp.SPAs)
	}
	ship, ok := config.Dev.Apps["ship"]
	if !ok || ship.Run == nil || ship.Run.Exec != "sync --once" || !ship.Run.Shorthand {
		t.Fatalf("expected named app run command to migrate, got %#v", ship)
	}
	worker, ok := config.Dev.Apps["worker"]
	if !ok || worker.Build == nil || worker.Run == nil || !worker.Run.Disabled {
		t.Fatalf("expected discovered app outside dev.run to remain build-only, got %#v", worker)
	}
	if _, ok := config.Dev.Apps["ghost"]; ok {
		t.Fatalf("legacy dev.run key outside conventional discovery became a managed app: %#v", config.Dev.Apps["ghost"])
	}
	if _, ok := config.Dev.Apps["intruder"]; ok {
		t.Fatalf("process cwd leaked into workspace App discovery: %#v", config.Dev.Apps["intruder"])
	}
	encoded, err := yaml.Marshal(config)
	if err != nil {
		t.Fatalf("marshal migrated config: %v", err)
	}
	if strings.Contains(string(encoded), "run: run") || !strings.Contains(string(encoded), "exec: ./bin/app") ||
		!strings.Contains(string(encoded), "run: sync --once") || !strings.Contains(string(encoded), "run: false") {
		t.Fatalf("expected migration to expose runtimes and retain build-only participation:\n%s", encoded)
	}
}

// TestMigrateGeneratedDevWatchersKeepsEmptyLegacyRunBuildOnly preserves Build App discovery when no runtime is selected.
func TestMigrateGeneratedDevWatchersKeepsEmptyLegacyRunBuildOnly(t *testing.T) {
	workspace := projectRendererMigrationWorkspace(t, "worker")
	config := &project.Config{
		Apps: map[string]project.AppConfig{
			"worker": {Components: project.Components{CLI: true}},
		},
		Dev: project.DevConfig{
			Run: map[string]string{},
			Watches: []project.DevWatch{
				{
					Name:  "Build App",
					Watch: "-file .go -file .env -file .env.* -xdir forj -xdir _data -xfile app/wire/wire_gen\\.go$ -postpone",
					Exec:  "forj build -o ./bin/app",
				},
				{
					Name:  "Run App",
					Watch: "-file ./bin/app -file .env -file .env.*",
					Exec:  "./bin/app run",
				},
				{Name: "Docs", Include: []string{".md"}, Exec: "make docs"},
			},
		},
	}

	if !workspace.migrateGeneratedDevWatchers(config) {
		t.Fatal("expected explicit empty legacy allowlist to migrate")
	}
	if !config.Dev.UsesStructuredApps() || len(config.Dev.Apps) != 2 {
		t.Fatalf("empty legacy run map lost discovered build participants: %#v", config.Dev.Apps)
	}
	for _, name := range []string{project.DefaultAppName, "worker"} {
		app := config.Dev.Apps[name]
		if app.Build == nil || app.Run == nil || !app.Run.Disabled {
			t.Fatalf("expected %s to migrate as build-only, got %#v", name, app)
		}
	}
	if config.Dev.Run != nil {
		t.Fatalf("legacy dev.run remained after migration: %#v", config.Dev.Run)
	}
	if len(config.Dev.Watches) != 1 || config.Dev.Watches[0].Name != "Docs" {
		t.Fatalf("generated legacy watchers remained: %#v", config.Dev.Watches)
	}
	encoded, err := yaml.Marshal(config)
	if err != nil {
		t.Fatalf("marshal migrated config: %v", err)
	}
	if strings.Count(string(encoded), "run: false") != 2 {
		t.Fatalf("build-only Apps were not serialized explicitly:\n%s", encoded)
	}
}

// TestMigrateGeneratedDevWatchersPreservesAbsentLegacyRunDiscovery retains the pre-allowlist runtime graph without honoring FORJ_APP.
func TestMigrateGeneratedDevWatchersPreservesAbsentLegacyRunDiscovery(t *testing.T) {
	workspace := projectRendererMigrationWorkspace(t, "server", "ship")
	t.Setenv("FORJ_APP", "ship")
	config := &project.Config{
		Render: project.RenderConfig{Components: project.Components{WebAPI: true}},
		Apps: map[string]project.AppConfig{
			"server": {Components: project.Components{WebAPI: true}},
			"ship":   {Components: project.Components{CLI: true}},
		},
		Dev: project.DevConfig{Watches: []project.DevWatch{
			{
				Name:  "Build App",
				Watch: "-file .go -file .env -file .env.* -xdir forj -xdir _data -xfile app/wire/wire_gen\\.go$ -postpone",
				Exec:  "forj build -o ./bin/app",
			},
			{
				Name:  "Run App",
				Watch: "-file ./bin/app -file .env -file .env.*",
				Exec:  "./bin/app run",
			},
		}},
	}

	if !workspace.migrateGeneratedDevWatchers(config) {
		t.Fatal("expected absent legacy dev.run model to migrate")
	}
	if len(config.Dev.Apps) != 3 {
		t.Fatalf("absent dev.run did not preserve every discovered App: %#v", config.Dev.Apps)
	}
	for _, name := range []string{project.DefaultAppName, "server", "ship"} {
		app := config.Dev.Apps[name]
		if app.Build == nil || app.Run == nil || app.Run.Disabled {
			t.Fatalf("expected %s to keep build and runtime participation, got %#v", name, app)
		}
	}
	if ship := config.Dev.Apps["ship"]; ship.Run.Exec != "run" || !ship.Run.Shorthand {
		t.Fatalf("CLI-only legacy runtime command changed shape: %#v", ship.Run)
	}
}

// projectRendererMigrationWorkspace isolates conventional App discovery from the GoForj source tree.
func projectRendererMigrationWorkspace(t *testing.T, appNames ...string) projectRenderWorkspace {
	t.Helper()
	root := t.TempDir()
	workspace, err := resolveProjectRenderWorkspace(root)
	if err != nil {
		t.Fatalf("resolve migration workspace: %v", err)
	}
	for _, appName := range appNames {
		testkit.WriteAppLauncher(t, workspace.path("cmd", appName, "main.go"))
	}
	return workspace
}

// TestMigrateGeneratedDevWatchersRespectsStructuredAppPresence prevents legacy shapes from expanding a native allowlist.
func TestMigrateGeneratedDevWatchersRespectsStructuredAppPresence(t *testing.T) {
	for _, test := range []struct {
		name string
		apps map[string]project.DevApp
	}{
		{name: "explicit empty", apps: map[string]project.DevApp{}},
		{name: "sparse named App", apps: map[string]project.DevApp{"billing": {}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			workspace := projectRendererMigrationWorkspace(t)
			config := &project.Config{Dev: project.DevConfig{
				Apps: test.apps,
				Run:  map[string]string{project.DefaultAppName: "run"},
				Watches: []project.DevWatch{
					{
						Name:  "Build App",
						Watch: "-file .go -file .env -file .env.* -xdir forj -xdir _data -xfile app/wire/wire_gen\\.go$ -postpone",
						Exec:  "forj build -o ./bin/app",
					},
					{
						Name:  "Run App",
						Watch: "-file ./bin/app -file .env -file .env.*",
						Exec:  "./bin/app run",
					},
				},
			}}

			if workspace.migrateGeneratedDevWatchers(config) {
				t.Fatal("native dev.apps presence unexpectedly triggered legacy migration")
			}
			if _, exists := config.Dev.Apps[project.DefaultAppName]; exists {
				t.Fatalf("legacy migration enrolled omitted default App: %#v", config.Dev.Apps)
			}
			if len(config.Dev.Watches) != 2 || config.Dev.Run[project.DefaultAppName] != "run" {
				t.Fatalf("legacy fields changed despite native authority: %#v", config.Dev)
			}
		})
	}
}

// TestMigrateGeneratedDevWatchersPreservesModifiedFrameworkWatch verifies that
// familiar names do not override evidence of user customization.
func TestMigrateGeneratedDevWatchersPreservesModifiedFrameworkWatch(t *testing.T) {
	workspace := projectRendererMigrationWorkspace(t)
	config := &project.Config{Dev: project.DevConfig{
		Run: map[string]string{project.DefaultAppName: "run"},
		Watches: []project.DevWatch{
			{
				Name:  "Build App",
				Watch: "-file .go -file .env -file .env.* -xdir forj -xdir _data -xfile app/wire/wire_gen\\.go$ -postpone",
				Exec:  "forj build -o ./bin/app",
				Env:   map[string]string{"CUSTOM_BUILD": "1"},
			},
			{
				Name:  "Run App",
				Watch: "-file ./bin/app -file .env -file .env.*",
				Exec:  "./bin/app run",
			},
		},
	}}
	wantWatches := append([]project.DevWatch(nil), config.Dev.Watches...)

	if workspace.migrateGeneratedDevWatchers(config) {
		t.Fatal("expected modified framework watcher set not to migrate")
	}
	if !reflect.DeepEqual(config.Dev.Watches, wantWatches) {
		t.Fatalf("modified watchers changed from %#v to %#v", wantWatches, config.Dev.Watches)
	}
	if config.Dev.Apps != nil {
		t.Fatalf("expected no native apps after skipped migration, got %#v", config.Dev.Apps)
	}
}

func TestNormalizeDevWatchWireGenExclusionIsIdempotent(t *testing.T) {
	tests := map[string]string{
		"-file .go -xfile wire/wire_gen\\.go$ -postpone":                         "-file .go -xfile app/wire/wire_gen\\.go$ -postpone",
		"-file .go -xfile app/wire/wire_gen\\.go$ -postpone":                     "-file .go -xfile app/wire/wire_gen\\.go$ -postpone",
		"-file .go -xfile app/app/app/wire/wire_gen\\.go$ -postpone":             "-file .go -xfile app/wire/wire_gen\\.go$ -postpone",
		"-file .go -xfile app/customer-portal/wire/wire_gen\\.go$ -postpone":     "-file .go -xfile app/customer-portal/wire/wire_gen\\.go$ -postpone",
		"-file .go -xfile app/app/customer-portal/wire/wire_gen\\.go$ -postpone": "-file .go -xfile app/customer-portal/wire/wire_gen\\.go$ -postpone",
	}

	for input, want := range tests {
		if got := normalizeDevWatchWireGenExclusion(input); got != want {
			t.Fatalf("normalizeDevWatchWireGenExclusion(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestNormalizeFrontendNPMWatchExclusions(t *testing.T) {
	input := "-cd ./cmd/app/frontend -xdir _data -xdir ."
	got := normalizeFrontendNPMWatchExclusions(input)
	for _, expected := range []string{"-cd ./cmd/app/frontend -xdir _data", "-xdir node_modules", "-xdir dist"} {
		if !strings.Contains(got, expected) {
			t.Fatalf("expected normalized NPM watch to contain %q, got %q", expected, got)
		}
	}
	if strings.Contains(got, "-xdir .") {
		t.Fatalf("expected normalized NPM watch to remove wildcard directory exclusion, got %q", got)
	}
	if gotAgain := normalizeFrontendNPMWatchExclusions(got); gotAgain != got {
		t.Fatalf("expected NPM watch normalization to be idempotent, got %q then %q", got, gotAgain)
	}
}

func TestNormalizeTemplBuildWatchExclusions(t *testing.T) {
	input := "-file .go -file .templ -xfile app/wire/wire_gen\\.go$ -postpone"
	got := normalizeTemplBuildWatchExclusions(input)
	if !strings.Contains(got, ".*_templ\\.go$") {
		t.Fatalf("expected templ build watch to exclude generated templ go files, got %q", got)
	}
	if gotAgain := normalizeTemplBuildWatchExclusions(got); gotAgain != got {
		t.Fatalf("expected templ build watch normalization to be idempotent, got %q then %q", got, gotAgain)
	}
}

func TestRenderAppUsesPersistedAppComponents(t *testing.T) {
	root := t.TempDir()
	originalWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	if err := os.Chdir(root); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	defer func() { _ = os.Chdir(originalWD) }()

	renderer := &ProjectRenderer{
		workspace: currentProjectRenderWorkspace(t),
		config: &project.Config{
			ProjectName:  "Test",
			GoModuleName: "example.com/test",
			Render: project.RenderConfig{
				Components: project.Components{WebAPI: true, WebUI: true},
				StarterKit: project.StarterKitVue,
			},
			Apps: map[string]project.AppConfig{
				"billing": {
					Components: project.Components{CLI: true, WebAPI: true},
					StarterKit: project.StarterKitNone,
				},
			},
		},
		stats: &renderStats{},
	}

	app := project.DefaultNamedApp("billing")
	if err := renderer.renderApp(app); err != nil {
		t.Fatalf("renderApp returned error: %v", err)
	}

	mainSrc := readMakeAppTestFile(t, filepath.Join("cmd", "billing", "main.go"))
	if strings.Contains(mainSrc, `"embed"`) || strings.Contains(mainSrc, "RegisterSpa") {
		t.Fatalf("expected app components to omit frontend embedding:\n%s", mainSrc)
	}
	if _, err := os.Stat(filepath.Join("cmd", "billing", "frontend", "dist", "index.html")); !os.IsNotExist(err) {
		t.Fatalf("expected app components to omit frontend placeholder, stat err = %v", err)
	}
}

// TestRenderAppsDeriveBareBehaviorIndependently verifies a mixed project does
// not leak the default App's runtime behavior into a CLI-only binary.
func TestRenderAppsDeriveBareBehaviorIndependently(t *testing.T) {
	root := t.TempDir()
	originalWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	if err := os.Chdir(root); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	defer func() { _ = os.Chdir(originalWD) }()

	renderer := &ProjectRenderer{
		workspace: currentProjectRenderWorkspace(t),
		config: &project.Config{
			ProjectName:  "Mixed Launch",
			GoModuleName: "example.com/mixedlaunch",
			Render: project.RenderConfig{
				Components: project.Components{CLI: true, WebAPI: true},
			},
			Apps: map[string]project.AppConfig{
				"ship": {Components: project.Components{CLI: true}},
			},
		},
		stats: &renderStats{},
	}

	if err := renderer.renderApp(project.DefaultApp()); err != nil {
		t.Fatalf("render default runtime app: %v", err)
	}
	if err := renderer.renderApp(project.DefaultNamedApp("ship")); err != nil {
		t.Fatalf("render CLI-only app: %v", err)
	}

	assertProjectRendererFileContains(t, filepath.Join("app", "wire", "app.go"),
		`HasRuntime:  true`,
	)
	assertProjectRendererFileContains(t, filepath.Join("app", "root_cmd.go"),
		`cmd.RunCmd`,
	)
	assertProjectRendererFileContains(t, filepath.Join("app", "wire", "inject_cmd.go"),
		`provideRunCmd,`,
	)

	assertProjectRendererFileContains(t, filepath.Join("app", "make_commands.go"), "makecmd.ControllerCmd")
	cliMakers := filepath.Join("app", "ship", "make_commands.go")
	assertProjectRendererFileContains(t, cliMakers, "makecmd.CommandCmd", "makecmd.MigrationCmd")
	assertProjectRendererFileNotContains(t, cliMakers, "makecmd.ControllerCmd", "makecmd.ModelCmd", "/database")

	assertProjectRendererFileContains(t, filepath.Join("app", "ship", "wire", "app.go"),
		`HasRuntime:  false`,
	)
	assertProjectRendererFileNotContains(t, filepath.Join("app", "ship", "root_cmd.go"),
		`cmd.RunCmd`,
	)
	assertProjectRendererFileNotContains(t, filepath.Join("app", "ship", "wire", "inject_cmd.go"),
		`provideRunCmd,`,
	)
}

func TestRenderAppWritesAppAwareFrontendPlaceholder(t *testing.T) {
	root := t.TempDir()
	originalWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	if err := os.Chdir(root); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	defer func() { _ = os.Chdir(originalWD) }()

	renderer := &ProjectRenderer{
		workspace: currentProjectRenderWorkspace(t),
		config: &project.Config{
			ProjectName:  "Test",
			GoModuleName: "example.com/test",
			Render: project.RenderConfig{
				Components: project.Components{WebUI: true},
			},
		},
		stats: &renderStats{},
	}

	app := project.DefaultNamedApp("billing")
	if err := renderer.renderApp(app); err != nil {
		t.Fatalf("renderApp returned error: %v", err)
	}

	assertProjectRendererFileContains(t, filepath.Join("cmd", "billing", "frontend", "dist", "index.html"),
		"<title>Test / billing</title>",
		`data-goforj-placeholder="temper-v2"`,
		`<link rel="icon" href="./goforj-mark-dark.svg" type="image/svg+xml" media="(prefers-color-scheme: dark)">`,
		`<link rel="icon" href="./goforj-mark-light.svg" type="image/svg+xml" media="(prefers-color-scheme: light)">`,
		`<picture class="mark">`,
		`<span class="brand-tagline">The composable stack for building with Go.</span>`,
		`<div class="status"><span class="status-dot"></span>Running</div>`,
		"<h1>billing</h1>",
		`<div class="app-meta">`,
		`<span>billing</span>`,
		`<span class="app-meta-divider"></span>`,
		"Build the interface",
		`<section class="visual" aria-hidden="true">`,
		`<div class="core">`,
		`<div class="cube">`,
		`<img src="./goforj-mark-dark.svg" alt="">`,
	)
	assertProjectRendererLogoCopied(t, filepath.Join("cmd", "billing", "frontend", "dist", "goforj-mark-dark.svg"))
	assertProjectRendererLogoCopied(t, filepath.Join("cmd", "billing", "frontend", "dist", "goforj-mark-light.svg"))
}

func TestGeneratedFrontendPlaceholderRefreshesPreTemperDesign(t *testing.T) {
	legacy := `<span class="brand-tagline">Composable apps for Go</span>
<section class="visual" aria-hidden="true">
<div class="connector-mask"></div>`
	if !isGeneratedFrontendDistPlaceholderNeedingRefresh(legacy, "Test") {
		t.Fatal("expected the previous generated design to be refreshed")
	}

	intermediate := `<main data-goforj-placeholder="temper-v1"></main>`
	if !isGeneratedFrontendDistPlaceholderNeedingRefresh(intermediate, "Test") {
		t.Fatal("expected the intermediate PNG design to be refreshed")
	}

	current := legacy + `<main data-goforj-placeholder="temper-v2"></main>`
	if isGeneratedFrontendDistPlaceholderNeedingRefresh(current, "Test") {
		t.Fatal("expected the current design marker to prevent another refresh")
	}
}

func TestRenderAppMigratesOldFrontendPlaceholder(t *testing.T) {
	root := t.TempDir()
	originalWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	if err := os.Chdir(root); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	defer func() { _ = os.Chdir(originalWD) }()

	renderer := &ProjectRenderer{
		workspace: currentProjectRenderWorkspace(t),
		config: &project.Config{
			ProjectName:  "Test",
			GoModuleName: "example.com/test",
			Render: project.RenderConfig{
				Components: project.Components{WebUI: true},
			},
		},
		stats: &renderStats{},
	}

	app := project.DefaultNamedApp("billing")
	indexPath := filepath.Join("cmd", "billing", "frontend", "dist", "index.html")
	writeProjectRendererTestFile(t, indexPath, oldFrontendDistPlaceholder("Test")+"\n")

	if err := renderer.renderApp(app); err != nil {
		t.Fatalf("renderApp returned error: %v", err)
	}

	assertProjectRendererFileContains(t, indexPath,
		"<title>Test / billing</title>",
		`<link rel="icon" href="./goforj-mark-dark.svg" type="image/svg+xml" media="(prefers-color-scheme: dark)">`,
		`<link rel="icon" href="./goforj-mark-light.svg" type="image/svg+xml" media="(prefers-color-scheme: light)">`,
		`<picture class="mark">`,
		`<span class="brand-tagline">The composable stack for building with Go.</span>`,
		`<div class="status"><span class="status-dot"></span>Running</div>`,
		"<h1>billing</h1>",
		`<div class="app-meta">`,
		`<span>billing</span>`,
		`<span class="app-meta-divider"></span>`,
		"Build the interface",
		`<section class="visual" aria-hidden="true">`,
		`<div class="core">`,
		`<div class="cube">`,
		`<img src="./goforj-mark-dark.svg" alt="">`,
	)
	assertProjectRendererLogoCopied(t, filepath.Join("cmd", "billing", "frontend", "dist", "goforj-mark-dark.svg"))
	assertProjectRendererLogoCopied(t, filepath.Join("cmd", "billing", "frontend", "dist", "goforj-mark-light.svg"))
}

func TestRenderAppMigratesStyledFrontendPlaceholderWithoutLogo(t *testing.T) {
	root := t.TempDir()
	originalWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	if err := os.Chdir(root); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	defer func() { _ = os.Chdir(originalWD) }()

	renderer := &ProjectRenderer{
		workspace: currentProjectRenderWorkspace(t),
		config: &project.Config{
			ProjectName:  "Test",
			GoModuleName: "example.com/test",
			Render: project.RenderConfig{
				Components: project.Components{WebUI: true},
			},
		},
		stats: &renderStats{},
	}

	app := project.DefaultNamedApp("billing")
	indexPath := filepath.Join("cmd", "billing", "frontend", "dist", "index.html")
	writeProjectRendererTestFile(t, indexPath, styledFrontendPlaceholderWithoutLogo("Test / billing"))

	if err := renderer.renderApp(app); err != nil {
		t.Fatalf("renderApp returned error: %v", err)
	}

	assertProjectRendererFileContains(t, indexPath,
		"<title>Test / billing</title>",
		`<link rel="icon" href="./goforj-mark-dark.svg" type="image/svg+xml" media="(prefers-color-scheme: dark)">`,
		`<link rel="icon" href="./goforj-mark-light.svg" type="image/svg+xml" media="(prefers-color-scheme: light)">`,
		`<picture class="mark">`,
		`<span class="brand-tagline">The composable stack for building with Go.</span>`,
		`<div class="status"><span class="status-dot"></span>Running</div>`,
		"<h1>billing</h1>",
		`<div class="app-meta">`,
		`<span>billing</span>`,
		`<span class="app-meta-divider"></span>`,
		"Build the interface",
		`<section class="visual" aria-hidden="true">`,
		`<div class="core">`,
		`<div class="cube">`,
		`<img src="./goforj-mark-dark.svg" alt="">`,
	)
	assertProjectRendererLogoCopied(t, filepath.Join("cmd", "billing", "frontend", "dist", "goforj-mark-dark.svg"))
	assertProjectRendererLogoCopied(t, filepath.Join("cmd", "billing", "frontend", "dist", "goforj-mark-light.svg"))
}

func TestRenderAppMigratesStyledFrontendPlaceholderWithLegacyLogoName(t *testing.T) {
	root := t.TempDir()
	originalWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	if err := os.Chdir(root); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	defer func() { _ = os.Chdir(originalWD) }()

	renderer := &ProjectRenderer{
		workspace: currentProjectRenderWorkspace(t),
		config: &project.Config{
			ProjectName:  "Test",
			GoModuleName: "example.com/test",
			Render: project.RenderConfig{
				Components: project.Components{WebUI: true},
			},
		},
		stats: &renderStats{},
	}

	app := project.DefaultNamedApp("billing")
	indexPath := filepath.Join("cmd", "billing", "frontend", "dist", "index.html")
	legacyLogoName := "goforj-" + "v7.png"
	writeProjectRendererTestFile(t, indexPath, styledFrontendPlaceholderWithLogo("Test / billing", legacyLogoName))

	if err := renderer.renderApp(app); err != nil {
		t.Fatalf("renderApp returned error: %v", err)
	}

	assertProjectRendererFileContains(t, indexPath,
		`<link rel="icon" href="./goforj-mark-dark.svg" type="image/svg+xml" media="(prefers-color-scheme: dark)">`,
		`<link rel="icon" href="./goforj-mark-light.svg" type="image/svg+xml" media="(prefers-color-scheme: light)">`,
		`<picture class="mark">`,
		`<span class="brand-tagline">The composable stack for building with Go.</span>`,
		`<div class="status"><span class="status-dot"></span>Running</div>`,
		`<div class="app-meta">`,
		`<span class="app-meta-divider"></span>`,
		"Build the interface",
		`<section class="visual" aria-hidden="true">`,
		`<div class="core">`,
		`<div class="cube">`,
		`<img src="./goforj-mark-dark.svg" alt="">`,
	)
	assertProjectRendererLogoCopied(t, filepath.Join("cmd", "billing", "frontend", "dist", "goforj-mark-dark.svg"))
	assertProjectRendererLogoCopied(t, filepath.Join("cmd", "billing", "frontend", "dist", "goforj-mark-light.svg"))
}

func TestRenderAppPreservesCustomFrontendPlaceholder(t *testing.T) {
	root := t.TempDir()
	originalWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	if err := os.Chdir(root); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	defer func() { _ = os.Chdir(originalWD) }()

	renderer := &ProjectRenderer{
		workspace: currentProjectRenderWorkspace(t),
		config: &project.Config{
			ProjectName:  "Test",
			GoModuleName: "example.com/test",
			Render: project.RenderConfig{
				Components: project.Components{WebUI: true},
			},
		},
		stats: &renderStats{},
	}

	app := project.DefaultNamedApp("billing")
	indexPath := filepath.Join("cmd", "billing", "frontend", "dist", "index.html")
	custom := "<!doctype html><html><body>custom</body></html>\n"
	writeProjectRendererTestFile(t, indexPath, custom)

	if err := renderer.renderApp(app); err != nil {
		t.Fatalf("renderApp returned error: %v", err)
	}

	content, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatalf("read %s: %v", indexPath, err)
	}
	if string(content) != custom {
		t.Fatalf("expected custom frontend placeholder to be preserved, got:\n%s", content)
	}
	if _, err := os.Stat(filepath.Join("cmd", "billing", "frontend", "dist", "goforj-logo.png")); !os.IsNotExist(err) {
		t.Fatalf("expected custom frontend placeholder not to receive logo asset, stat err = %v", err)
	}
}

// TestRenderAppWritesDefaultAppShape verifies the direct helper emits every default App composition boundary.
func TestRenderAppWritesDefaultAppShape(t *testing.T) {
	root := t.TempDir()
	originalWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	if err := os.Chdir(root); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	defer func() { _ = os.Chdir(originalWD) }()

	renderer := &ProjectRenderer{
		workspace: currentProjectRenderWorkspace(t),
		config: &project.Config{
			GoModuleName: "example.com/test",
			Render: project.RenderConfig{
				Components: project.Components{
					WebAPI:         true,
					DatabaseSQLite: true,
					Scheduler:      true,
					Jobs:           true,
				},
			},
		},
		stats: &renderStats{},
	}
	initializeDefaultResourceStateForTest(t, renderer)
	if err := renderer.renderApp(project.DefaultApp()); err != nil {
		t.Fatalf("renderApp returned error: %v", err)
	}

	for _, path := range []string{
		filepath.Join("cmd", "app", "main.go"),
		filepath.Join("app", "commands.go"),
		filepath.Join("app", "lifecycle.go"),
		filepath.Join("app", "root_cmd.go"),
		filepath.Join("app", "routes.go"),
		filepath.Join("app", "schedules.go"),
		filepath.Join("app", "wire", "wire.go"),
		filepath.Join("app", "wire", "inject_cmd.go"),
		filepath.Join("app", "wire", "inject_cmd_app.go"),
		filepath.Join("app", "wire", "inject_db.go"),
		filepath.Join("app", "wire", "inject_http.go"),
		filepath.Join("app", "wire", "inject_jobs.go"),
		filepath.Join("app", "wire", "inject_jobs_app.go"),
		filepath.Join("app", "wire", "inject_repositories_app.go"),
		filepath.Join("app", "wire", "inject_schedules_app.go"),
		filepath.Join("app", "wire", "inject_scheduler.go"),
	} {
		assertProjectRendererTestFile(t, path)
	}
}

// writeProjectRendererTestFile centralizes write project renderer test file persistence for the surrounding workflow.
func writeProjectRendererTestFile(t *testing.T, path string, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// assertProjectRendererTestFile centralizes assert project renderer test file behavior so callers follow the same contract.
func assertProjectRendererTestFile(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("expected %s: %v", path, err)
	}
}

// assertProjectRendererTestFileMissing centralizes assert project renderer test file missing behavior so callers follow the same contract.
func assertProjectRendererTestFileMissing(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); err == nil {
		t.Fatalf("expected %s to be missing", path)
	} else if !os.IsNotExist(err) {
		t.Fatalf("stat %s: %v", path, err)
	}
}

// assertProjectRendererFileContains centralizes assert project renderer file contains behavior so callers follow the same contract.
func assertProjectRendererFileContains(t *testing.T, path string, snippets ...string) {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	source := string(content)
	for _, snippet := range snippets {
		if !strings.Contains(source, snippet) {
			t.Fatalf("expected %s to contain %q:\n%s", path, snippet, source)
		}
	}
}

// assertProjectRendererFileNotContains centralizes assert project renderer file not contains behavior so callers follow the same contract.
func assertProjectRendererFileNotContains(t *testing.T, path string, snippets ...string) {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	source := string(content)
	for _, snippet := range snippets {
		if strings.Contains(source, snippet) {
			t.Fatalf("expected %s not to contain %q:\n%s", path, snippet, source)
		}
	}
}

// styledFrontendPlaceholderWithoutLogo centralizes styled frontend placeholder without logo behavior so callers follow the same contract.
func styledFrontendPlaceholderWithoutLogo(title string) string {
	return fmt.Sprintf(`<!doctype html>
<html lang="en">
<head>
    <meta charset="UTF-8">
    <meta name="viewport" content="width=device-width, initial-scale=1">
    <title>%s</title>
</head>
<body>
    <main>
        <div class="brand">
            <span class="mark">G</span>
            <span>GoForj</span>
        </div>
        <h1>%s</h1>
        <p>%s</p>
    </main>
</body>
</html>
`, title, title, oldStyledFrontendPlaceholderCopy())
}

// styledFrontendPlaceholderWithLogo centralizes styled frontend placeholder with logo behavior so callers follow the same contract.
func styledFrontendPlaceholderWithLogo(title string, logo string) string {
	return fmt.Sprintf(`<!doctype html>
<html lang="en">
<head>
    <meta charset="UTF-8">
    <meta name="viewport" content="width=device-width, initial-scale=1">
    <title>%s</title>
</head>
<body>
    <main>
        <div class="brand">
            <img class="mark" src="./%s" alt="GoForj logo">
            <span>GoForj</span>
        </div>
        <h1>%s</h1>
        <p>%s</p>
    </main>
</body>
</html>
`, title, logo, title, oldStyledFrontendPlaceholderCopy())
}

// oldStyledFrontendPlaceholderCopy centralizes old styled frontend placeholder copy behavior so callers follow the same contract.
func oldStyledFrontendPlaceholderCopy() string {
	return "This app is running, but no frontend build has been deployed yet."
}

// assertProjectRendererLogoCopied centralizes assert project renderer logo copied behavior so callers follow the same contract.
func assertProjectRendererLogoCopied(t *testing.T, path string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read copied logo %s: %v", path, err)
	}
	templatePath := ""
	for _, asset := range frontendPlaceholderAssets {
		if filepath.Base(path) == asset.name {
			templatePath = asset.template
			break
		}
	}
	if templatePath == "" {
		t.Fatalf("no placeholder asset template registered for %s", path)
	}
	want, err := templatesFS.ReadFile(templatePath)
	if err != nil {
		t.Fatalf("read template logo: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("copied logo %s did not match template asset", path)
	}
}

// TestAppServiceSetOwnership verifies that regenerating framework defaults preserves the owner's registrations.
func TestAppServiceSetOwnership(t *testing.T) {
	usePrimitiveRendererRoot(t)
	config := primitiveRendererConfig(primitiveComponentsWith(project.ComponentWebAPI))
	renderer := projectRendererForTest(t, config)
	renderer.resources.plan = defaultResourcePlanForTest(t, project.ProjectComponents(config))
	renderer.stats = &renderStats{}
	app := project.DefaultApp()
	if err := renderer.renderApp(app); err != nil {
		t.Fatal(err)
	}
	owner := filepath.Join(app.WireDir, "inject_services_app.go")
	services := readPrimitiveRendererFile(t, owner)
	const empty = "var appSet = wire.NewSet(\n\t// Register App-owned dependencies here.\n)"
	if !strings.Contains(services, empty) {
		t.Fatalf("unexpected initial registration list:\n%s", services)
	}
	custom := strings.Replace(services, empty, `var appSet = wire.NewSet(wire.Value("staff"))`, 1)
	if err := os.WriteFile(owner, []byte(custom), 0o644); err != nil {
		t.Fatal(err)
	}
	generated := filepath.Join(app.WireDir, "inject_services.go")
	if err := os.Remove(generated); err != nil {
		t.Fatal(err)
	}
	if err := renderer.renderApp(app); err != nil {
		t.Fatal(err)
	}
	const want = "var serviceSet = wire.NewSet(\n\tappSet,\n\tapp.NewLifecycleRegistry,\n\truntime.NewTimeouts,\n)"
	if got := readPrimitiveRendererFile(t, generated); !strings.Contains(got, want) {
		t.Fatalf("missing runtime defaults after regeneration:\n%s", got)
	}
	if got := readPrimitiveRendererFile(t, owner); got != custom {
		t.Fatalf("rerender changed App-owned registrations:\n%s", got)
	}
}

// TestInsertIntoEmptyServiceSet covers enabling demo providers after creating a plain app.
func TestInsertIntoEmptyServiceSet(t *testing.T) {
	got := insertIntoWireSet("var appSet = wire.NewSet()\n", "appSet", "\tposts.NewService,")
	if got != "var appSet = wire.NewSet(\n\tposts.NewService,\n)\n" {
		t.Fatalf("unexpected service set: %s", got)
	}
}

func TestSyncLegacyAppServiceInjectorMovesLifecycleRegistryToCompositionApp(t *testing.T) {
	legacy := `package wire

import (
	"github.com/goforj/wire"

	"example.com/testapp/internal/app"
	"example.com/testapp/internal/makecmd"
	"example.com/testapp/internal/metrics"
)

var appSet = wire.NewSet(
	app.NewLifecycleRegistry,
	app.NewTimeouts,
	makecmd.NewEventCmd,
	metrics.NewManager,
)
`

	updated := syncLegacyAppServiceInjector(legacy, "example.com/testapp", "app")
	for _, want := range []string{
		`"example.com/testapp/app"`,
		`"example.com/testapp/internal/runtime"`,
		"app.NewLifecycleRegistry",
		"runtime.NewTimeouts",
	} {
		if !strings.Contains(updated, want) {
			t.Fatalf("expected migrated service injector to contain %q:\n%s", want, updated)
		}
	}
	for _, unexpected := range []string{
		"\t\"example.com/testapp/internal/app\"",
		"\tapp.NewTimeouts",
		"\t\"example.com/testapp/internal/makecmd\"",
		"\t\"example.com/testapp/internal/metrics\"",
		"makecmd.NewEventCmd",
		"metrics.NewManager",
		"compositionapp",
		"runtimeruntime",
		"runtimeapp",
	} {
		if strings.Contains(updated, unexpected) {
			t.Fatalf("expected migrated service injector not to contain %q:\n%s", unexpected, updated)
		}
	}

	idempotent := syncLegacyAppServiceInjector(updated, "example.com/testapp", "app")
	if idempotent != updated {
		t.Fatalf("expected migration to be idempotent:\n%s", idempotent)
	}
}

// TestSyncLegacyAppServiceInjectorPreservesCustomMakeCommandUse verifies import cleanup is selector-aware.
func TestSyncLegacyAppServiceInjectorPreservesCustomMakeCommandUse(t *testing.T) {
	legacy := `package wire

import (
	"github.com/goforj/wire"

	"example.com/testapp/app"
	"example.com/testapp/internal/makecmd"
	"example.com/testapp/internal/runtime"
)

var appSet = wire.NewSet(
	app.NewLifecycleRegistry,
	runtime.NewTimeouts,
	makecmd.NewEventCmd,
	provideCustomCommand,
)

func provideCustomCommand() any { return makecmd.NewCommandCmd() }
`

	updated := syncLegacyAppServiceInjector(legacy, "example.com/testapp", "app")
	for _, want := range []string{`"example.com/testapp/internal/makecmd"`, "provideCustomCommand", "makecmd.NewCommandCmd"} {
		if !strings.Contains(updated, want) {
			t.Fatalf("expected migrated service injector to preserve %q:\n%s", want, updated)
		}
	}
	if strings.Contains(updated, "makecmd.NewEventCmd") {
		t.Fatalf("expected migrated service injector to remove the framework Event command provider:\n%s", updated)
	}
}

func TestSyncLegacyAppServiceInjectorUsesNamedAppImport(t *testing.T) {
	legacy := `package wire

import (
	"github.com/goforj/wire"

	targetapp "example.com/testapp/app/billing"
)

var appSet = wire.NewSet(
	targetapp.NewLifecycleRegistry,
)
`

	updated := syncLegacyAppServiceInjector(legacy, "example.com/testapp", "app/billing")
	for _, want := range []string{
		`"example.com/testapp/app/billing"`,
		"billingapp.NewLifecycleRegistry",
	} {
		if !strings.Contains(updated, want) {
			t.Fatalf("expected migrated service injector to contain %q:\n%s", want, updated)
		}
	}
	if strings.Contains(updated, "targetapp") {
		t.Fatalf("expected targetapp alias to be replaced:\n%s", updated)
	}
}

func TestSyncLegacyAppLifecycleRegistryRenamesRuntimePackage(t *testing.T) {
	legacy := `package app

import (
	"context"

	runtimeapp "example.com/testapp/internal/app"
)

type LifecycleRegistry struct{}

func (r *LifecycleRegistry) Register(lifecycle *runtimeapp.Lifecycle) {
	lifecycle.On(runtimeapp.BeforeStartup, r.BeforeStartup)
	lifecycle.On(runtimeapp.Startup, r.Startup)
	lifecycle.On(runtimeapp.AfterStartup, r.AfterStartup)
	lifecycle.On(runtimeapp.BeforeShutdown, r.BeforeShutdown)
	lifecycle.On(runtimeapp.Shutdown, r.Shutdown)
	lifecycle.On(runtimeapp.AfterShutdown, r.AfterShutdown)
}

func (r *LifecycleRegistry) BeforeStartup(context.Context) error { return nil }
func (r *LifecycleRegistry) Startup(context.Context) error { return nil }
func (r *LifecycleRegistry) AfterStartup(context.Context) error { return nil }
func (r *LifecycleRegistry) BeforeShutdown(context.Context) error { return nil }
func (r *LifecycleRegistry) Shutdown(context.Context) error { return nil }
func (r *LifecycleRegistry) AfterShutdown(context.Context) error { return nil }
`

	updated := syncLegacyAppLifecycleRegistry(legacy, "example.com/testapp")
	for _, want := range []string{
		`"example.com/testapp/internal/runtime"`,
		"func (r *LifecycleRegistry) Register(lifecycle *runtime.Lifecycle)",
		"lifecycle.On(runtime.BeforeStartup, r.BeforeStartup)",
		"lifecycle.On(runtime.AfterShutdown, r.AfterShutdown)",
	} {
		if !strings.Contains(updated, want) {
			t.Fatalf("expected migrated lifecycle registry to contain %q:\n%s", want, updated)
		}
	}
	for _, unexpected := range []string{
		"internal/app",
		"runtimeapp",
	} {
		if strings.Contains(updated, unexpected) {
			t.Fatalf("expected migrated lifecycle registry not to contain %q:\n%s", unexpected, updated)
		}
	}

	idempotent := syncLegacyAppLifecycleRegistry(updated, "example.com/testapp")
	if idempotent != updated {
		t.Fatalf("expected migration to be idempotent:\n%s", idempotent)
	}
}

func TestSyncLegacyScheduleInjectorAddsAppRegistryProvider(t *testing.T) {
	legacy := `package wire

import (
	"github.com/goforj/wire"
	"example.com/testapp/internal/reports"
	"example.com/testapp/internal/schedules"
)

var appScheduleSet = wire.NewSet(
	ProvideAppSchedules,
	reports.NewDailySchedule,
)

func ProvideAppSchedules(
	dailySchedule *reports.DailySchedule,
) *schedules.AppSchedules {
	return schedules.NewAppSchedules(
		dailySchedule,
	)
}
`

	updated := syncLegacyScheduleInjector(legacy, "example.com/testapp", "app")
	for _, want := range []string{
		`"example.com/testapp/app"`,
		`"example.com/testapp/internal/schedules"`,
		"app.NewScheduleRegistry",
		"wire.Bind(new(schedules.ScheduleRegistry), new(*app.ScheduleRegistry))",
		"ProvideAppSchedules",
		"reports.NewDailySchedule",
		"dailySchedule *reports.DailySchedule",
	} {
		if !strings.Contains(updated, want) {
			t.Fatalf("expected migrated schedule injector to contain %q:\n%s", want, updated)
		}
	}

	idempotent := syncLegacyScheduleInjector(updated, "example.com/testapp", "app")
	if idempotent != updated {
		t.Fatalf("expected schedule migration to be idempotent:\n%s", idempotent)
	}
}

func TestSyncLegacyScheduleInjectorAliasesExistingAppImport(t *testing.T) {
	legacy := `package wire

import (
	"github.com/goforj/wire"
	targetapp "example.com/testapp/app"
	"example.com/testapp/internal/schedules"
)

var appScheduleSet = wire.NewSet(
	ProvideAppSchedules,
	targetapp.NewScheduleRegistry,
	wire.Bind(new(schedules.ScheduleRegistry), new(*targetapp.ScheduleRegistry)),
	compositionapp.NewScheduleRegistry,
	wire.Bind(new(schedules.ScheduleRegistry), new(*compositionapp.ScheduleRegistry)),
)

func ProvideAppSchedules() *schedules.AppSchedules {
	return schedules.NewAppSchedules()
}
`

	updated := syncLegacyScheduleInjector(legacy, "example.com/testapp", "app")
	for _, want := range []string{
		`"example.com/testapp/app"`,
		"app.NewScheduleRegistry",
		"wire.Bind(new(schedules.ScheduleRegistry), new(*app.ScheduleRegistry))",
	} {
		if !strings.Contains(updated, want) {
			t.Fatalf("expected migrated schedule injector to contain %q:\n%s", want, updated)
		}
	}
	if strings.Contains(updated, "targetapp.") {
		t.Fatalf("expected targetapp references to be replaced:\n%s", updated)
	}
	if count := strings.Count(updated, "app.NewScheduleRegistry"); count != 1 {
		t.Fatalf("expected one schedule registry provider, got %d:\n%s", count, updated)
	}
	if count := strings.Count(updated, "wire.Bind(new(schedules.ScheduleRegistry), new(*app.ScheduleRegistry))"); count != 1 {
		t.Fatalf("expected one schedule registry binding, got %d:\n%s", count, updated)
	}
}

func TestSyncLegacyScheduleInjectorUsesNamedAppImport(t *testing.T) {
	legacy := `package wire

import (
	"github.com/goforj/wire"
	targetapp "example.com/testapp/app/billing"
	"example.com/testapp/internal/schedules"
)

var appScheduleSet = wire.NewSet(
	targetapp.NewScheduleRegistry,
	wire.Bind(new(schedules.ScheduleRegistry), new(*targetapp.ScheduleRegistry)),
)
`

	updated := syncLegacyScheduleInjector(legacy, "example.com/testapp", "app/billing")
	for _, want := range []string{
		`"example.com/testapp/app/billing"`,
		"billingapp.NewScheduleRegistry",
		"wire.Bind(new(schedules.ScheduleRegistry), new(*billingapp.ScheduleRegistry))",
	} {
		if !strings.Contains(updated, want) {
			t.Fatalf("expected migrated schedule injector to contain %q:\n%s", want, updated)
		}
	}
	if strings.Contains(updated, "targetapp") {
		t.Fatalf("expected targetapp alias to be replaced:\n%s", updated)
	}
}

func TestSyncLegacyScheduleInjectorReplacesVariadicScheduleProvider(t *testing.T) {
	legacy := `package wire

import (
	"github.com/goforj/wire"

	compositionapp "example.com/testapp/app"
	"example.com/testapp/internal/schedules"
)

var appScheduleSet = wire.NewSet(
	schedules.NewAppSchedules,
	compositionapp.NewScheduleRegistry,
	wire.Bind(new(schedules.ScheduleRegistry), new(*compositionapp.ScheduleRegistry)),
)
`

	updated := syncLegacyScheduleInjector(legacy, "example.com/testapp", "app")
	for _, want := range []string{
		"ProvideAppSchedules,",
		"func ProvideAppSchedules() *schedules.AppSchedules",
		"return schedules.NewAppSchedules()",
	} {
		if !strings.Contains(updated, want) {
			t.Fatalf("expected migrated schedule injector to contain %q:\n%s", want, updated)
		}
	}
	if strings.Contains(updated, "\tschedules.NewAppSchedules,") {
		t.Fatalf("expected direct variadic provider to be removed:\n%s", updated)
	}
}

func TestSyncDemoAppJobInjectorAddsMissingProviders(t *testing.T) {
	legacy := `package wire

import (
	"github.com/goforj/wire"
	"example.com/testapp/internal/jobs"
)

var appJobSet = wire.NewSet(
	jobs.NewExampleHelloJob,
	jobs.NewExampleHelloJobCmd,
)
`

	updated := syncDemoAppJobInjector(legacy, "example.com/testapp", project.Components{
		DemoApp: true,
		Jobs:    true,
	})
	for _, want := range []string{
		`"example.com/testapp/internal/alerts"`,
		`"example.com/testapp/internal/monitoring"`,
		"alerts.NewDispatchJob",
		"monitoring.NewCheckService",
		"monitoring.NewMonitorCheckJob",
		"jobs.NewExampleHelloJob",
	} {
		if !strings.Contains(updated, want) {
			t.Fatalf("expected demo job injector migration to contain %q:\n%s", want, updated)
		}
	}

	idempotent := syncDemoAppJobInjector(updated, "example.com/testapp", project.Components{
		DemoApp: true,
		Jobs:    true,
	})
	if idempotent != updated {
		t.Fatalf("expected demo job injector migration to be idempotent:\n%s", idempotent)
	}
}

func TestSyncDemoAppRepositoryInjectorAddsMissingProviders(t *testing.T) {
	legacy := `package wire

import (
	"github.com/goforj/wire"
)

var repositorySet = wire.NewSet(
	wire.Value(repositorySetPlaceholder{}),
)

type repositorySetPlaceholder struct{}
`

	updated := syncDemoAppRepositoryInjector(legacy, "example.com/testapp", project.Components{
		DemoApp:       true,
		DatabaseMySQL: true,
	})
	for _, want := range []string{
		`"example.com/testapp/internal/appsettings"`,
		`"example.com/testapp/internal/models"`,
		`"example.com/testapp/internal/notification"`,
		"appsettings.NewAppSettingRepo",
		"models.NewMonitorRepo",
		"notification.NewChannelRepo",
	} {
		if !strings.Contains(updated, want) {
			t.Fatalf("expected demo repository injector migration to contain %q:\n%s", want, updated)
		}
	}
	if strings.Contains(updated, "wire.Value(repositorySetPlaceholder{})") {
		t.Fatalf("expected repository placeholder to be removed:\n%s", updated)
	}

	idempotent := syncDemoAppRepositoryInjector(updated, "example.com/testapp", project.Components{
		DemoApp:       true,
		DatabaseMySQL: true,
	})
	if idempotent != updated {
		t.Fatalf("expected demo repository injector migration to be idempotent:\n%s", idempotent)
	}
}

func TestSyncDemoAppServiceInjectorAddsMissingProviders(t *testing.T) {
	legacy := `package wire

import (
	"github.com/goforj/wire"
	compositionapp "example.com/testapp/app"
	"example.com/testapp/internal/runtime"
	"example.com/testapp/internal/makecmd"
)

var appSet = wire.NewSet(
	compositionapp.NewLifecycleRegistry,
	runtime.NewTimeouts,
	makecmd.NewEventCmd,
	makecmd.NewSubscriberCmd,
)
`

	updated := syncDemoAppServiceInjector(legacy, "example.com/testapp", project.Components{
		DemoApp:       true,
		DatabaseMySQL: true,
	})
	for _, want := range []string{
		`"example.com/testapp/internal/appsettings"`,
		`"example.com/testapp/internal/logger"`,
		`"example.com/testapp/internal/monitoring"`,
		`"example.com/testapp/internal/notification"`,
		"monitoring.NewIncidentTransitionService",
		"monitoring.NewRetentionService",
		"notification.NewManager",
		"preseedDemoDefaults",
		"type demoPreseedReady struct{}",
	} {
		if !strings.Contains(updated, want) {
			t.Fatalf("expected demo service injector migration to contain %q:\n%s", want, updated)
		}
	}

	idempotent := syncDemoAppServiceInjector(updated, "example.com/testapp", project.Components{
		DemoApp:       true,
		DatabaseMySQL: true,
	})
	if idempotent != updated {
		t.Fatalf("expected demo service injector migration to be idempotent:\n%s", idempotent)
	}
}

func TestUpsertEnvDefaultsAddsAppDatabaseDriver(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, ".env")
	if err := os.WriteFile(path, []byte("DB_DRIVER=mysql\nDB_SUPPORTED_DRIVERS=mysql\n"), 0o644); err != nil {
		t.Fatalf("write env: %v", err)
	}

	err := currentProjectRenderWorkspace(t).upsertEnvDefaults(path, appDatabaseEnvDefaults("REPORTING", "postgres", "mysql", false))
	if err != nil {
		t.Fatalf("upsert env defaults: %v", err)
	}

	text := readMakeAppTestFile(t, path)
	for _, want := range []string{
		"DB_DRIVER=mysql",
		"DB_SUPPORTED_DRIVERS=mysql,postgres",
		"REPORTING_DB_DRIVER=postgres",
		"REPORTING_DB_DATABASE=reporting",
		"REPORTING_DB_HOST=postgres",
		"REPORTING_DB_PORT=5432",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("expected env to contain %q:\n%s", want, text)
		}
	}
}

func TestUpsertAppEnvDefaultsGroupsAndOrdersAppKeys(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, ".env")
	initial := strings.Join([]string{
		"APP_NAME=Test",
		"BILLING_DB_DATABASE=old",
		"# Billing",
		"BILLING_APP_URL=http://localhost:2999",
		"",
	}, "\n")
	if err := os.WriteFile(path, []byte(initial), 0o644); err != nil {
		t.Fatalf("write env: %v", err)
	}

	defaults := map[string]string{
		"BILLING_DB_DATABASE":        "billing",
		"BILLING_APP_URL":            "http://localhost:3001",
		"BILLING_API_HTTP_PORT":      "3001",
		"BILLING_DB_SQLITE_DATABASE": "./_data/sqlite/billing.db",
	}
	err := currentProjectRenderWorkspace(t).upsertAppEnvDefaults(path, "billing", "BILLING", defaults)
	if err != nil {
		t.Fatalf("upsert app env defaults: %v", err)
	}

	text := readMakeAppTestFile(t, path)
	want := strings.Join([]string{
		"APP_NAME=Test",
		"",
		"# Billing",
		"BILLING_APP_URL=http://localhost:3001",
		"BILLING_API_HTTP_PORT=3001",
		"BILLING_DB_DATABASE=billing",
		"BILLING_DB_SQLITE_DATABASE=./_data/sqlite/billing.db",
		"",
	}, "\n")
	if text != want {
		t.Fatalf("unexpected app env section:\nwant:\n%s\ngot:\n%s", want, text)
	}
	if strings.Count(text, "BILLING_DB_DATABASE=") != 1 {
		t.Fatalf("expected exactly one app database override:\n%s", text)
	}
}

func TestAppDatabaseHostDefaultsUseLocalhostForHostEnv(t *testing.T) {
	defaults := appDatabaseEnvDefaults("REPORTING", "postgres", "mysql", true)
	if got := defaults["REPORTING_DB_HOST"]; got != "localhost" {
		t.Fatalf("REPORTING_DB_HOST = %q, want localhost", got)
	}
}

func TestAppDatabaseEnvDefaultsInheritSharedConnection(t *testing.T) {
	defaults := appDatabaseEnvDefaults("BILLING", "mysql", "mysql", false)
	for _, want := range []string{
		"DB_SUPPORTED_DRIVERS",
		"BILLING_DB_DATABASE",
		"BILLING_DB_SQLITE_DATABASE",
	} {
		if _, ok := defaults[want]; !ok {
			t.Fatalf("expected %s in app database defaults: %#v", want, defaults)
		}
	}
	for _, unwanted := range []string{
		"BILLING_DB_DRIVER",
		"BILLING_DB_HOST",
		"BILLING_DB_USERNAME",
		"BILLING_DB_PASSWORD",
		"BILLING_DB_PORT",
	} {
		if _, ok := defaults[unwanted]; ok {
			t.Fatalf("did not expect inherited connection key %s in app database defaults: %#v", unwanted, defaults)
		}
	}
	if defaults["BILLING_DB_DATABASE"] != "billing" {
		t.Fatalf("BILLING_DB_DATABASE = %q, want billing", defaults["BILLING_DB_DATABASE"])
	}
	if defaults["BILLING_DB_SQLITE_DATABASE"] != "./_data/sqlite/billing.db" {
		t.Fatalf("BILLING_DB_SQLITE_DATABASE = %q, want sqlite fallback", defaults["BILLING_DB_SQLITE_DATABASE"])
	}
}

func TestAppDatabaseEnvDefaultsDoNotDuplicateActiveSQLiteDatabase(t *testing.T) {
	defaults := appDatabaseEnvDefaults("BILLING", "sqlite", "sqlite", false)
	if defaults["BILLING_DB_DATABASE"] != "./_data/sqlite/billing.db" {
		t.Fatalf("BILLING_DB_DATABASE = %q, want sqlite path", defaults["BILLING_DB_DATABASE"])
	}
	if _, ok := defaults["BILLING_DB_SQLITE_DATABASE"]; ok {
		t.Fatalf("did not expect duplicate sqlite fallback for active sqlite driver: %#v", defaults)
	}
}

func TestWriteAppEnvDefaultsKeepsSupportedDriversInBaseEnv(t *testing.T) {
	root := t.TempDir()
	originalWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("get wd: %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(originalWD) })
	if err := os.Chdir(root); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	if err := os.WriteFile(".env", []byte("DB_SUPPORTED_DRIVERS=mysql\n"), 0o644); err != nil {
		t.Fatalf("write .env: %v", err)
	}
	if err := os.WriteFile(".env.host", []byte("DB_HOST=localhost\n"), 0o644); err != nil {
		t.Fatalf("write .env.host: %v", err)
	}

	renderer := unitProjectRenderer(t)
	renderer.config = &project.Config{
		Render: project.RenderConfig{
			Components: project.Components{DatabaseMySQL: true},
		},
	}
	err = renderer.writeAppEnvDefaults(project.DefaultNamedApp("reporting"), project.Components{WebAPI: true, Metrics: true, DatabasePostgres: true})
	if err != nil {
		t.Fatalf("write app env defaults: %v", err)
	}

	envText := readMakeAppTestFile(t, ".env")
	for _, want := range []string{
		"DB_SUPPORTED_DRIVERS=mysql,postgres",
		"# Reporting",
		"REPORTING_APP_URL=http://localhost:3001",
		"REPORTING_API_HTTP_PORT=3001",
		"REPORTING_DB_DRIVER=postgres",
		"REPORTING_DB_DATABASE=reporting",
		"REPORTING_DB_SQLITE_DATABASE=./_data/sqlite/reporting.db",
	} {
		if !strings.Contains(envText, want) {
			t.Fatalf(".env did not include %q:\n%s", want, envText)
		}
	}
	for _, unwanted := range []string{
		"REPORTING_METRICS_API_PORT",
		"REPORTING_METRICS_SCHEDULER_PORT",
		"REPORTING_METRICS_JOBS_PORT",
	} {
		if strings.Contains(envText, unwanted) {
			t.Fatalf(".env should not include generated metrics override %q:\n%s", unwanted, envText)
		}
	}
	hostText := readMakeAppTestFile(t, ".env.host")
	if strings.Contains(hostText, "DB_SUPPORTED_DRIVERS") {
		t.Fatalf(".env.host should not override supported drivers:\n%s", hostText)
	}
	if !strings.Contains(hostText, "# Reporting") {
		t.Fatalf(".env.host missing app section heading:\n%s", hostText)
	}
	if !strings.Contains(hostText, "REPORTING_DB_HOST=localhost") {
		t.Fatalf(".env.host missing app localhost override:\n%s", hostText)
	}
}

// TestCoreModulesNeedingSyncPreservesNewerMinimums verifies fixes upgrade old consumers without downgrading newer selections or local replacements.
func TestCoreModulesNeedingSyncPreservesNewerMinimums(t *testing.T) {
	cases := []struct {
		name, module, current, desired, replacement string
		pending                                     bool
	}{
		{name: "older minimum", module: "golang.org/x/net", current: "v0.58.0", desired: "v0.61.0", pending: true},
		{name: "older WebSocket minimum", module: "github.com/gorilla/websocket", current: "v1.5.3", desired: "v1.5.4-0.20240701034025-d67f41855da4", pending: true},
		{name: "equal WebSocket minimum", module: "github.com/gorilla/websocket", current: "v1.5.4-0.20240701034025-d67f41855da4", desired: "v1.5.4-0.20240701034025-d67f41855da4"},
		{name: "newer WebSocket minimum", module: "github.com/gorilla/websocket", current: "v1.5.4", desired: "v1.5.4-0.20240701034025-d67f41855da4"},
		{name: "equal minimum", module: "golang.org/x/net", current: "v0.61.0", desired: "v0.61.0"},
		{name: "newer minimum", module: "golang.org/x/net", current: "v0.62.0", desired: "v0.61.0"},
		{name: "newer prerelease", module: "golang.org/x/net", current: "v0.62.0-rc.1", desired: "v0.61.0"},
		{name: "framework replacement for selected version", module: "goforj.dev", current: "v0.45.5", desired: "v0.46.0", replacement: "\nreplace goforj.dev v0.45.5 => ../framework\n"},
		{name: "framework replacement for another version", module: "goforj.dev", current: "v0.45.5", desired: "v0.46.0", replacement: "\nreplace (\n goforj.dev v0.45.4 => ../framework\n)\n", pending: true},
		{name: "replacement", module: "golang.org/x/net", current: "v0.58.0", desired: "v0.61.0", replacement: "\nreplace golang.org/x/net => ../net\n"},
		{name: "exact framework pin", module: "goforj.dev/web", current: "v0.8.0", desired: "v0.7.0", pending: true},
		{name: "missing minimum", module: "golang.org/x/net", desired: "v0.61.0", pending: true},
		{name: "older Echo minimum", module: "github.com/labstack/echo/v5", current: "v5.2.0", desired: "v5.4.0", pending: true},
		{name: "equal Echo minimum", module: "github.com/labstack/echo/v5", current: "v5.4.0", desired: "v5.4.0"},
		{name: "newer Echo minimum", module: "github.com/labstack/echo/v5", current: "v5.5.0", desired: "v5.4.0"},
		{name: "Echo replacement", module: "github.com/labstack/echo/v5", current: "v5.2.0", desired: "v5.4.0", replacement: "\nreplace github.com/labstack/echo/v5 => ../echo\n"},
		{name: "older compression minimum", module: "github.com/klauspost/compress", current: "v1.20.1", desired: "v1.20.2", pending: true},
		{name: "equal compression minimum", module: "github.com/klauspost/compress", current: "v1.20.2", desired: "v1.20.2"},
		{name: "newer compression minimum", module: "github.com/klauspost/compress", current: "v1.20.3", desired: "v1.20.2"},
		{name: "compression replacement", module: "github.com/klauspost/compress", current: "v1.20.1", desired: "v1.20.2", replacement: "\nreplace github.com/klauspost/compress => ../compress\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "go.mod")
			body := "module example.com/app\n\ngo 1.26.0\n"
			if tc.current != "" {
				body += "\nrequire " + tc.module + " " + tc.current + "\n"
			}
			if err := os.WriteFile(path, []byte(body+tc.replacement), 0o644); err != nil {
				t.Fatal(err)
			}
			spec := tc.module + "@" + tc.desired
			pending, skipped, err := coreModulesNeedingSync(path, []string{spec})
			if err != nil {
				t.Fatal(err)
			}
			if tc.pending {
				if !reflect.DeepEqual(pending, []string{spec}) || skipped != 0 {
					t.Fatalf("pending=%v skipped=%d, want %s pending", pending, skipped, spec)
				}
			} else if len(pending) != 0 || skipped != 1 {
				t.Fatalf("pending=%v skipped=%d, want retained selection", pending, skipped)
			}
		})
	}
}

// TestAuthRenderOwnership keeps framework wiring and App edits on the same auth implementation.
func TestAuthRenderOwnership(t *testing.T) {
	for _, legacy := range []bool{true, false} {
		name := "library"
		if legacy {
			name = "legacy"
		}
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			t.Chdir(root)
			r := &ProjectRenderer{
				workspace: currentProjectRenderWorkspace(t),
				config: &project.Config{
					GoModuleName: "example.com/shop",
					Render:       project.RenderConfig{Components: project.Components{WebAPI: true, Auth: true, OAuth: true, DatabaseSQLite: true}},
				},
				stats: &renderStats{},
			}
			initializeDefaultResourceStateForTest(t, r)
			service := "internal/auth/service.go"
			options := "app/wire/auth_options.go"
			owned := options
			path, other := "github.com/goforj/auth/authapp", "example.com/shop/internal/auth"
			if legacy {
				owned = service
				path, other = other, path
				writeProjectRendererTestFile(t, service, "package auth\n")
			}
			if err := r.renderApp(project.DefaultApp()); err != nil {
				t.Fatal(err)
			}
			f, err := os.OpenFile(owned, os.O_APPEND|os.O_WRONLY, 0)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = f.WriteString("// custom account policy\n"); err != nil {
				t.Fatal(err)
			}
			if err = f.Close(); err != nil {
				t.Fatal(err)
			}
			if err := r.renderApp(project.DefaultApp()); err != nil {
				t.Fatal(err)
			}
			assertProjectRendererFileContains(t, owned, "custom account policy")
			for _, file := range []string{"app/routes.go", "app/wire/inject_auth.go", "app/wire/inject_http_controllers_app.go"} {
				assertProjectRendererFileContains(t, file, path)
				assertProjectRendererFileNotContains(t, file, other)
			}
			if legacy {
				assertProjectRendererTestFileMissing(t, options)
			} else {
				assertProjectRendererTestFileMissing(t, service)
			}
		})
	}
}

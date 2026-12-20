package generate

import (
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"golang.org/x/mod/modfile"

	"goforj.dev/internal/coredeps"
	"goforj.dev/internal/testkit/process"
)

const fixtureGoVersion = "1.24"

var fixtureGoCommands = make(chan struct{}, 3)

type fixtureReplace struct {
	module string
	path   string
}

type fixtureGoModSpec struct {
	module   string
	required []string
	pinned   []string
	replaces []fixtureReplace
}

// fixtureGenerationInput isolates generator fixtures from process-wide environment mutation so expensive compile checks can run concurrently.
func fixtureGenerationInput(projectDir string, values map[string]string) generationInput {
	environmentValues := make(map[string]string, len(values))
	for key, value := range values {
		environmentValues[key] = value
	}
	environment := generationEnvironment{values: environmentValues}
	filter := newGenerationEnvironmentFilter(projectDir, environment)
	return generationInput{
		projectDir:  projectDir,
		environment: environment,
		appPrefixes: filter.sortedAppPrefixes(),
	}
}

// writeFixtureGoMod centralizes write fixture go mod persistence for the surrounding workflow.
func writeFixtureGoMod(t *testing.T, root string, spec fixtureGoModSpec) {
	t.Helper()

	if strings.TrimSpace(spec.module) == "" {
		t.Fatal("fixture go.mod requires a module path")
	}

	lines := []string{
		"module " + spec.module,
		"",
		"go " + fixtureGoVersion,
		"",
		"require (",
	}
	for _, module := range fixtureRequireList(t, spec.required, spec.pinned) {
		lines = append(lines, "\t"+module+" "+fixtureModuleVersion(t, module))
	}
	lines = append(lines, ")")

	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}
	// The generated resource managers use the instance types from the same framework checkout.
	addFixtureReplaceIfPresent(t, root, fixtureReplace{"goforj.dev", repoRoot(t)})
	for _, replace := range spec.replaces {
		addFixtureReplaceIfPresent(t, root, replace)
	}
}

// fixtureModuleVersion centralizes fixture module version behavior so callers follow the same contract.
func fixtureModuleVersion(t *testing.T, module string) string {
	t.Helper()

	version, ok := coredeps.VersionFor(module)
	if !ok {
		t.Fatalf("missing fixture module version for %s", module)
	}
	return version
}

// fixtureRequireList centralizes fixture require list behavior so callers follow the same contract.
func fixtureRequireList(t *testing.T, required []string, pinned []string) []string {
	t.Helper()

	seen := map[string]struct{}{}
	combined := make([]string, 0, len(required)+len(pinned))
	for _, group := range [][]string{required, pinned} {
		for _, module := range group {
			module = strings.TrimSpace(module)
			if module == "" {
				continue
			}
			if _, ok := coredeps.VersionFor(module); !ok {
				t.Fatalf("missing fixture module version for %s", module)
			}
			if _, ok := seen[module]; ok {
				continue
			}
			seen[module] = struct{}{}
			combined = append(combined, module)
		}
	}
	sort.Strings(combined)
	return combined
}

// addFixtureReplaceIfPresent centralizes add fixture replace if present behavior so callers follow the same contract.
func addFixtureReplaceIfPresent(t *testing.T, root string, replace fixtureReplace) {
	t.Helper()

	if strings.TrimSpace(replace.module) == "" || strings.TrimSpace(replace.path) == "" {
		return
	}
	data, err := os.ReadFile(filepath.Join(replace.path, "go.mod"))
	if err != nil {
		if os.IsNotExist(err) {
			return
		}
		t.Fatalf("read local replace %s: %v", replace.path, err)
	}
	// A sibling checkout on a different module path cannot supply this fixture's pinned dependency.
	if path := modfile.ModulePath(data); path != replace.module {
		t.Logf("ignoring %s declaring %q, keeping pinned %s", replace.path, path, replace.module)
		return
	}
	edit := exec.Command("go", "mod", "edit", "-replace", replace.module+"="+replace.path)
	edit.Dir = root
	edit.Env = fixtureGoEnv(nil)
	output, err := edit.CombinedOutput()
	if err != nil {
		t.Fatalf("go mod edit replace failed for %s: %v\n%s", replace.module, err, strings.TrimSpace(string(output)))
	}
}

// fixtureGoEnv inherits cache locations so local policy and CI-restored caches remain effective for nested Go commands.
func fixtureGoEnv(extra map[string]string) []string {
	env := append(os.Environ(),
		// Generated fixtures use public modules; proxy resolution avoids a CI-wide GOPRIVATE setting forcing slow direct Git fetches.
		"GOPRIVATE=",
		"GONOSUMDB=",
	)
	// The generated modules compile driver SDKs that the root module never imports.
	if cache := os.Getenv("GOFORJ_GENERATOR_TEST_CACHE"); cache != "" {
		env = append(env, "GOCACHE="+cache)
	}
	for key, value := range extra {
		env = append(env, key+"="+value)
	}
	return env
}

// TestFixtureGoEnvPreservesCallerCaches prevents nested fixture commands from bypassing local or CI-restored Go caches.
func TestFixtureGoEnvPreservesCallerCaches(t *testing.T) {
	t.Setenv("GOCACHE", "/tmp/caller-build-cache")
	t.Setenv("GOMODCACHE", "/tmp/caller-module-cache")

	for _, tc := range []struct {
		name, cache, want string
		extra             map[string]string
	}{
		{"caller", "", "/tmp/caller-build-cache", nil},
		{"generator", "/tmp/fixture-cache", "/tmp/fixture-cache", map[string]string{"GOFLAGS": "-race"}},
		{"explicit", "/tmp/fixture-cache", "/tmp/explicit", map[string]string{"GOCACHE": "/tmp/explicit"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GOFORJ_GENERATOR_TEST_CACHE", tc.cache)
			values := map[string]string{}
			for _, entry := range fixtureGoEnv(tc.extra) {
				key, value, ok := strings.Cut(entry, "=")
				if ok {
					values[key] = value
				}
			}
			if got := values["GOCACHE"]; got != tc.want {
				t.Fatalf("GOCACHE = %q, want %q", got, tc.want)
			}
			if got := values["GOMODCACHE"]; got != "/tmp/caller-module-cache" {
				t.Fatalf("GOMODCACHE = %q, want caller cache", got)
			}
			if flags, ok := tc.extra["GOFLAGS"]; ok && values["GOFLAGS"] != flags {
				t.Fatalf("GOFLAGS = %q, want %q", values["GOFLAGS"], flags)
			}
		})
	}
}

// runFixtureGoModTidy centralizes run fixture go mod tidy behavior so callers follow the same contract.
func runFixtureGoModTidy(t *testing.T, root string, extra map[string]string) {
	t.Helper()
	release := acquireFixtureGoCommand()
	defer release()

	cmd := exec.Command("go", "mod", "tidy")
	cmd.Dir = root
	cmd.Env = fixtureGoEnv(extra)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go mod tidy failed: %v\n%s", err, strings.TrimSpace(string(output)))
	}
}

// runFixtureGoTest centralizes run fixture go test behavior so callers follow the same contract.
func runFixtureGoTest(t *testing.T, root, pkg, run string, extra map[string]string) string {
	t.Helper()
	release := acquireFixtureGoCommand()
	defer release()

	args := []string{"test", pkg, "-count=1"}
	if strings.TrimSpace(run) != "" {
		args = append(args, "-run", run)
	}
	output, err := process.CombinedOutputWithWindowsStartupRetry(t, func() *exec.Cmd {
		command := exec.CommandContext(t.Context(), "go", args...)
		command.Dir = root
		command.Env = fixtureGoEnv(extra)
		return command
	})
	if err != nil {
		t.Fatalf("go test %s failed: %v\n%s", strings.Join(args[1:], " "), err, strings.TrimSpace(string(output)))
	}
	return string(output)
}

// acquireFixtureGoCommand caps nested toolchains so parallel fixture tests reduce wall time without exhausting CI memory.
func acquireFixtureGoCommand() func() {
	fixtureGoCommands <- struct{}{}
	return func() { <-fixtureGoCommands }
}

// assertFixtureGoModContains centralizes assert fixture go mod contains behavior so callers follow the same contract.
func assertFixtureGoModContains(t *testing.T, root string, modules ...string) {
	t.Helper()

	goModAfter, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatalf("read go.mod after tidy: %v", err)
	}
	source := string(goModAfter)
	for _, module := range modules {
		if !strings.Contains(source, module) {
			t.Fatalf("expected go.mod to contain %s after tidy", module)
		}
	}
}

// assertFixtureGoModPins verifies tidy retained the repository-approved version for each requested fixture module.
func assertFixtureGoModPins(t *testing.T, root string, modules ...string) {
	t.Helper()

	goModAfter, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatalf("read go.mod after tidy: %v", err)
	}
	source := string(goModAfter)
	for _, module := range modules {
		want := module + " " + fixtureModuleVersion(t, module)
		if !strings.Contains(source, want) {
			t.Fatalf("expected go.mod to retain %s after tidy", want)
		}
	}
}

// queueLocalReplaces centralizes queue local replaces behavior so callers follow the same contract.
func queueLocalReplaces(t *testing.T) []fixtureReplace {
	t.Helper()

	repoRoot := repoRoot(t)
	return []fixtureReplace{
		{module: "goforj.dev/queue", path: filepath.Join(repoRoot, "..", "queue")},
		{module: "goforj.dev/queue/driver/redisqueue", path: filepath.Join(repoRoot, "..", "queue", "driver", "redisqueue")},
	}
}

// cacheLocalReplaces centralizes cache local replaces behavior so callers follow the same contract.
func cacheLocalReplaces(t *testing.T) []fixtureReplace {
	t.Helper()

	repoRoot := repoRoot(t)
	cacheRoot := filepath.Join(repoRoot, "..", "cache")
	return []fixtureReplace{
		{module: "goforj.dev/cache", path: cacheRoot},
		{module: "goforj.dev/cache/cachecore", path: filepath.Join(cacheRoot, "cachecore")},
		{module: "goforj.dev/cache/cachetest", path: filepath.Join(cacheRoot, "cachetest")},
		{module: "goforj.dev/cache/driver/dynamocache", path: filepath.Join(cacheRoot, "driver", "dynamocache")},
		{module: "goforj.dev/cache/driver/memcachedcache", path: filepath.Join(cacheRoot, "driver", "memcachedcache")},
		{module: "goforj.dev/cache/driver/mysqlcache", path: filepath.Join(cacheRoot, "driver", "mysqlcache")},
		{module: "goforj.dev/cache/driver/natscache", path: filepath.Join(cacheRoot, "driver", "natscache")},
		{module: "goforj.dev/cache/driver/postgrescache", path: filepath.Join(cacheRoot, "driver", "postgrescache")},
		{module: "goforj.dev/cache/driver/rediscache", path: filepath.Join(cacheRoot, "driver", "rediscache")},
		{module: "goforj.dev/cache/driver/sqlcore", path: filepath.Join(cacheRoot, "driver", "sqlcore")},
		{module: "goforj.dev/cache/driver/sqlitecache", path: filepath.Join(cacheRoot, "driver", "sqlitecache")},
	}
}

// eventsLocalReplaces centralizes events local replaces behavior so callers follow the same contract.
func eventsLocalReplaces(t *testing.T) []fixtureReplace {
	t.Helper()

	repoRoot := repoRoot(t)
	eventsRoot := filepath.Join(repoRoot, "..", "events")
	return []fixtureReplace{
		{module: "goforj.dev/events", path: eventsRoot},
		{module: "goforj.dev/events/eventscore", path: filepath.Join(eventsRoot, "eventscore")},
	}
}

// mailLocalReplaces centralizes mail local replaces behavior so callers follow the same contract.
func mailLocalReplaces(t *testing.T) []fixtureReplace {
	t.Helper()

	repoRoot := repoRoot(t)
	return []fixtureReplace{
		{module: "goforj.dev/mail", path: filepath.Join(repoRoot, "..", "mail")},
	}
}

// mustTempGeneratedModuleRoot keeps generated modules outside the source checkout while retaining predictable fixture names.
func mustTempGeneratedModuleRoot(t *testing.T, pattern, packageDir string) string {
	t.Helper()

	root, err := os.MkdirTemp("", pattern)
	if err != nil {
		t.Fatalf("mkdir temp module root: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	if strings.TrimSpace(packageDir) != "" {
		if err := os.MkdirAll(filepath.Join(root, packageDir), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", packageDir, err)
		}
	}
	return root
}

// fixtureModuleSpec centralizes fixture module spec behavior so callers follow the same contract.
func fixtureModuleSpec(module string, required []string, pinned []string, replaces []fixtureReplace) fixtureGoModSpec {
	return fixtureGoModSpec{
		module:   module,
		required: required,
		pinned:   pinned,
		replaces: replaces,
	}
}

// TestFixtureReplaceModulePath keeps a stale checkout from redirecting generated module imports.
func TestFixtureReplaceModulePath(t *testing.T) {
	root, sibling := t.TempDir(), t.TempDir()
	writeFixtureGoMod(t, root, fixtureGoModSpec{module: "example.com/fixture"})
	for _, path := range []string{"example.com/old", "example.com/current"} {
		if err := os.WriteFile(filepath.Join(sibling, "go.mod"), []byte("module "+path+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		addFixtureReplaceIfPresent(t, root, fixtureReplace{module: "example.com/current", path: sibling})
		data, err := os.ReadFile(filepath.Join(root, "go.mod"))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "example.com/current") != (path == "example.com/current") {
			t.Fatalf("unexpected replacement for %s in %s", path, data)
		}
	}
}

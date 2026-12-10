package coredeps

import (
	"runtime/debug"
	"slices"
	"testing"

	"github.com/goforj/goforj/project"
	"github.com/goforj/goforj/version"
)

// TestSyncCoreLibrariesIncludesStr verifies every rendered project receives the fluent helper used by shared templates.
func TestSyncCoreLibrariesIncludesStr(t *testing.T) {
	want := "github.com/goforj/str/v2@v2.0.1"
	for _, components := range []project.Components{
		{},
		{CLI: true},
		{WebAPI: true},
		{Jobs: true},
	} {
		if got := SyncCoreLibraries(components); !slices.Contains(got, want) {
			t.Fatalf("SyncCoreLibraries(%#v) = %#v, want %q", components, got, want)
		}
	}
}

// TestSyncCoreLibrariesIncludesBaseModules verifies generated Apps pin every always-rendered GoForj dependency explicitly.
func TestSyncCoreLibrariesIncludesBaseModules(t *testing.T) {
	modules := []string{
		"github.com/goforj/goforj",
		"google.golang.org/grpc", "github.com/andybalholm/brotli",
		"go.opentelemetry.io/otel/log",
		"go.opentelemetry.io/otel/sdk/log",
		"go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploghttp",
		"go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploggrpc",
		"go.opentelemetry.io/otel",
		"go.opentelemetry.io/otel/trace",
		"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp",
		"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc",
		"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp",
		"go.opentelemetry.io/otel/sdk",
		"charm.land/bubbles/v2",
		"charm.land/bubbletea/v2",
		"charm.land/lipgloss/v2",
		"github.com/charmbracelet/x/cellbuf",
		"github.com/goforj/console",
		"github.com/goforj/metrics",
		"github.com/goforj/httpclient",
		"github.com/klauspost/compress",
		"github.com/goforj/godump",
		"github.com/goforj/web",
		"github.com/labstack/echo/v5",
		"github.com/goforj/str/v2",
		"github.com/goforj/scheduler/v2",
		"github.com/goforj/env/v2",
		"github.com/goforj/str",
		"github.com/goforj/null/v6",
		"github.com/goforj/wire",
		"github.com/gorilla/websocket",
	}
	want := make([]string, 0, len(modules))
	for _, module := range modules {
		want = append(want, module+"@"+MustVersionFor(module))
	}
	if got := SyncCoreLibraries(project.Components{}); !slices.Equal(got, want) {
		t.Fatalf("SyncCoreLibraries(base) = %#v, want %#v", got, want)
	}
}

// TestSyncCoreLibrariesGatesCacheModules verifies every Cache module is synchronized only for Cache projects.
func TestSyncCoreLibrariesGatesCacheModules(t *testing.T) {
	assertModulesGated(t, project.Components{}, project.Components{Cache: true}, cacheRendererSyncModules)
}

// TestSyncCoreLibrariesGatesSchedulerModules verifies Scheduler projects pin the Cache API used for distributed locks.
func TestSyncCoreLibrariesGatesSchedulerModules(t *testing.T) {
	assertModulesGated(t, project.Components{}, project.Components{Scheduler: true}, schedulerRendererSyncModules)
}

// TestSyncCoreLibrariesDeduplicatesSharedModules verifies capabilities sharing a module produce one go.mod selection.
func TestSyncCoreLibrariesDeduplicatesSharedModules(t *testing.T) {
	selection := "github.com/goforj/cache@" + MustVersionFor("github.com/goforj/cache")
	count := 0
	for _, module := range SyncCoreLibraries(project.Components{Cache: true, Scheduler: true}) {
		if module == selection {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("SyncCoreLibraries(Cache+Scheduler) contains %d copies of %q, want 1", count, selection)
	}
}

// TestSyncCoreLibrariesGatesEventsModules verifies every Events runtime module is synchronized only for Events projects.
func TestSyncCoreLibrariesGatesEventsModules(t *testing.T) {
	assertModulesGated(t, project.Components{}, project.Components{Events: true}, eventsRendererSyncModules)
}

// TestSyncCoreLibrariesGatesStorageModules verifies every Storage module is synchronized only for Storage projects.
func TestSyncCoreLibrariesGatesStorageModules(t *testing.T) {
	assertModulesGated(t, project.Components{}, project.Components{Storage: true}, storageRendererSyncModules)
}

// TestSyncCoreLibrariesGatesMailModules verifies Mail and its independently versioned SES driver are synchronized only for Mail projects.
func TestSyncCoreLibrariesGatesMailModules(t *testing.T) {
	assertModulesGated(t, project.Components{}, project.Components{Mail: true}, mailRendererSyncModules)
}

// TestSyncCoreLibrariesGatesCryptModule verifies database-capable projects retain the encryption dependency used by generated model hooks.
func TestSyncCoreLibrariesGatesCryptModule(t *testing.T) {
	assertModulesGated(t, project.Components{}, project.Components{DatabaseSQLite: true}, databaseRendererSyncModules)
}

// TestSyncCoreLibrariesGatesJobsModules verifies Queue and every compiled Queue driver remain pinned but are synchronized only for Jobs projects.
func TestSyncCoreLibrariesGatesJobsModules(t *testing.T) {
	assertModulesGated(t, project.Components{}, project.Components{Jobs: true}, jobsRendererSyncModules)
}

// TestQualityReleaseVersionsArePinned prevents independently versioned modules from drifting away from the release set validated by GoForj.
func TestQualityReleaseVersionsArePinned(t *testing.T) {
	cases := []struct {
		module  string
		version string
	}{
		{module: "github.com/goforj/metrics", version: "v0.2.1"},
		{module: "github.com/goforj/cache", version: "v0.6.0"},
		{module: "github.com/goforj/cache/cachecore", version: "v0.6.0"},
		{module: "github.com/goforj/cache/cachetest", version: "v0.6.0"},
		{module: "github.com/goforj/cache/driver/dynamocache", version: "v0.6.0"},
		{module: "github.com/goforj/cache/driver/memcachedcache", version: "v0.6.0"},
		{module: "github.com/goforj/cache/driver/mysqlcache", version: "v0.6.0"},
		{module: "github.com/goforj/cache/driver/natscache", version: "v0.6.0"},
		{module: "github.com/goforj/cache/driver/postgrescache", version: "v0.6.0"},
		{module: "github.com/goforj/cache/driver/rediscache", version: "v0.6.0"},
		{module: "github.com/goforj/cache/driver/sqlcore", version: "v0.6.0"},
		{module: "github.com/goforj/cache/driver/sqlitecache", version: "v0.6.0"},
		{module: "github.com/goforj/console", version: "v0.4.0"},
		{module: "github.com/goforj/mail", version: "v0.3.1"},
		{module: "github.com/goforj/mail/mailses", version: "v0.3.1"},
		{module: "github.com/goforj/execx", version: "v1.2.2"},
		{module: "github.com/goforj/godump", version: "v1.10.0"},
		{module: "github.com/goforj/httpclient", version: "v0.2.0"},
		{module: "github.com/goforj/validation", version: "v0.2.1-0.20261210192249-10d6117cb8f0"},
		{module: "github.com/goforj/web", version: "v0.8.1-0.20261210192547-f6fb73be5c40"},
		{module: "github.com/goforj/scheduler/v2", version: "v2.3.0"},
		{module: "github.com/goforj/null/v6", version: "v6.0.2"},
		{module: "github.com/goforj/wire", version: "v1.3.1"},
		{module: "github.com/goforj/events", version: "v0.3.0"},
		{module: "github.com/goforj/events/eventscore", version: "v0.3.0"},
		{module: "github.com/goforj/events/driver/gcppubsubevents", version: "v0.3.0"},
		{module: "github.com/goforj/events/driver/kafkaevents", version: "v0.3.0"},
		{module: "github.com/goforj/events/driver/natsevents", version: "v0.3.0"},
		{module: "github.com/goforj/events/driver/natsjetstreamevents", version: "v0.3.0"},
		{module: "github.com/goforj/events/driver/redisevents", version: "v0.3.0"},
		{module: "github.com/goforj/events/driver/snsevents", version: "v0.3.0"},
		{module: "github.com/goforj/events/eventsfake", version: "v0.3.0"},
		{module: "github.com/goforj/events/eventstest", version: "v0.3.0"},
		{module: "github.com/goforj/env/v2", version: "v2.6.1"},
		{module: "github.com/goforj/str", version: "v1.3.0"},
		{module: "github.com/goforj/str/v2", version: "v2.0.1"},
		{module: "github.com/goforj/queue", version: "v0.5.0"},
		{module: "github.com/goforj/queue/driver/mysqlqueue", version: "v0.5.0"},
		{module: "github.com/goforj/queue/driver/natsqueue", version: "v0.5.0"},
		{module: "github.com/goforj/queue/driver/postgresqueue", version: "v0.5.0"},
		{module: "github.com/goforj/queue/driver/rabbitmqqueue", version: "v0.5.0"},
		{module: "github.com/goforj/queue/driver/redisqueue", version: "v0.5.0"},
		{module: "github.com/goforj/queue/driver/sqlitequeue", version: "v0.5.0"},
		{module: "github.com/goforj/queue/driver/sqlqueuecore", version: "v0.5.0"},
		{module: "github.com/goforj/queue/driver/sqsqueue", version: "v0.5.0"},
		{module: "github.com/goforj/storage", version: "v0.19.1"},
		{module: "github.com/goforj/storage/storagecore", version: "v0.19.1"},
		{module: "github.com/goforj/storage/storagetest", version: "v0.19.1"},
		{module: "github.com/goforj/storage/driver/dropboxstorage", version: "v0.19.1"},
		{module: "github.com/goforj/storage/driver/ftpstorage", version: "v0.19.1"},
		{module: "github.com/goforj/storage/driver/gcsstorage", version: "v0.19.1"},
		{module: "github.com/goforj/storage/driver/localstorage", version: "v0.19.1"},
		{module: "github.com/goforj/storage/driver/memorystorage", version: "v0.19.1"},
		{module: "github.com/goforj/storage/driver/rclonestorage", version: "v0.19.1"},
		{module: "github.com/goforj/storage/driver/redisstorage", version: "v0.19.1"},
		{module: "github.com/goforj/storage/driver/s3storage", version: "v0.19.1"},
		{module: "github.com/goforj/storage/driver/sftpstorage", version: "v0.19.1"},
		{module: "github.com/goforj/crypt", version: "v1.2.0"},
	}

	for _, tc := range cases {
		t.Run(tc.module, func(t *testing.T) {
			version, ok := VersionFor(tc.module)
			if !ok {
				t.Fatalf("pinned module catalog omits %q", tc.module)
			}
			if version != tc.version {
				t.Fatalf("VersionFor(%q) = %q, want %q", tc.module, version, tc.version)
			}
		})
	}
}

// assertModulesGated verifies a capability adds exactly its ordered module set and does not leak those modules when disabled.
func assertModulesGated(t *testing.T, disabledComponents, enabledComponents project.Components, gatedModules []string) {
	t.Helper()

	disabled := SyncCoreLibraries(disabledComponents)
	enabled := SyncCoreLibraries(enabledComponents)
	want := append([]string(nil), disabled...)
	for _, module := range gatedModules {
		selection := module + "@" + MustVersionFor(module)
		if slices.Contains(disabled, selection) {
			t.Fatalf("disabled modules contain %q: %#v", selection, disabled)
		}
		want = append(want, selection)
	}
	if !slices.Equal(enabled, want) {
		t.Fatalf("enabled modules = %#v, want %#v", enabled, want)
	}
}

// TestSyncCoreLibrariesGatesWebMinimums keeps CLI-only projects free of Web indexer requirements.
func TestSyncCoreLibrariesGatesWebMinimums(t *testing.T) {
	for _, components := range []project.Components{{WebAPI: true}, {WebUI: true}} {
		assertModulesGated(t, project.Components{}, components, webRendererSyncModules)
	}
}

// TestUsesMinimumVersion keeps ecosystem security floors separate from exact framework release pins.
func TestUsesMinimumVersion(t *testing.T) {
	for _, module := range []string{
		"github.com/gorilla/websocket",
		"google.golang.org/grpc", "github.com/andybalholm/brotli",
		"go.opentelemetry.io/otel", "go.opentelemetry.io/otel/trace",
		"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp",
		"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc",
		"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp",
		"github.com/klauspost/compress", "github.com/labstack/echo/v5", "github.com/rabbitmq/amqp091-go", "golang.org/x/net", "golang.org/x/text", "golang.org/x/tools", "github.com/rclone/rclone", "go.opentelemetry.io/otel/sdk", "go.opentelemetry.io/otel/sdk/metric"} {
		if !UsesMinimumVersion(module) {
			t.Fatalf("%s must retain newer consumer versions", module)
		}
		if _, ok := VersionFor(module); !ok {
			t.Fatalf("%s has no minimum version", module)
		}
	}
	for _, module := range []string{"github.com/goforj/web", "example.com/unknown"} {
		if UsesMinimumVersion(module) {
			t.Fatalf("%s must not use ecosystem minimum semantics", module)
		}
	}
}

// TestSyncCoreLibrariesDeduplicatesSecurityMinimums prevents shared capabilities from producing competing selections.
func TestSyncCoreLibrariesDeduplicatesSecurityMinimums(t *testing.T) {
	seen := map[string]bool{}
	for _, spec := range SyncCoreLibraries(project.Components{WebAPI: true, Cache: true, Jobs: true, Events: true, Storage: true}) {
		if seen[spec] {
			t.Fatalf("duplicate module selection %s", spec)
		}
		seen[spec] = true
	}
}

// TestFrameworkModuleFollowsInstalledCLI keeps generated Apps on the same published framework implementation as the CLI.
func TestFrameworkModuleFollowsInstalledCLI(t *testing.T) {
	const module = "github.com/goforj/goforj"
	original, originalDirty := version.Version, version.Dirty
	t.Cleanup(func() { version.Version, version.Dirty = original, originalDirty })
	for _, tc := range []struct {
		version string
		dirty   bool
		want    string
	}{
		{"dev", false, FrameworkModuleMinimum},
		{"v0.45.5", false, FrameworkModuleMinimum},
		{"v0.45.6-integration", false, "v0.45.6-integration"},
		{"v1.0.0", false, "v1.0.0"},
		{"v1.0.0-rc.1", false, "v1.0.0-rc.1"},
		{"v1.0.0", true, FrameworkModuleMinimum},
		{"v1.0.0+dirty", false, FrameworkModuleMinimum},
		{"v0.45.6-0.20261209095714-e20e1d3f0727", false, FrameworkModuleMinimum},
	} {
		value, want := tc.version, tc.want
		version.Version, version.Dirty = value, tc.dirty
		if got := MustVersionFor(module); got != want || AllPinnedModules()[module] != want {
			t.Errorf("CLI %s: got %s, want %s", value, got, want)
		}
	}
}

// TestIsDownloadedFramework checks which build provenance permits pinning a CLI's pseudo-version.
func TestIsDownloadedFramework(t *testing.T) {
	const target = "v0.45.6-0.20261209095714-e20e1d3f0727"
	const path = "github.com/goforj/goforj"
	for _, tc := range []struct {
		name string
		info *debug.BuildInfo
		want bool
	}{
		{"installed", &debug.BuildInfo{Main: debug.Module{Path: path, Version: target, Sum: "h1:fixture"}}, true},
		{"missing build info", nil, false},
		{"other module", &debug.BuildInfo{Main: debug.Module{Path: "example.com/app", Version: target, Sum: "h1:fixture"}}, false},
		{"other version", &debug.BuildInfo{Main: debug.Module{Path: path, Version: "v0.45.5", Sum: "h1:fixture"}}, false},
		{"checkout", &debug.BuildInfo{Main: debug.Module{Path: path, Version: target}}, false},
		{"replacement", &debug.BuildInfo{Main: debug.Module{Path: path, Version: target, Sum: "h1:fixture", Replace: &debug.Module{Path: "../framework"}}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := isDownloadedFramework(tc.info, target); got != tc.want {
				t.Errorf("isDownloadedFramework = %t, want %t", got, tc.want)
			}
		})
	}
}

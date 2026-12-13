package generate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGenerateCacheFilesSupportsDefaultAndNamedAccessors(t *testing.T) {
	t.Parallel()
	environment := map[string]string{
		"CACHE_DRIVER":            "memory",
		"CACHE_SESSIONS_DRIVER":   "file",
		"CACHE_SESSIONS_FILE_DIR": filepath.Join(t.TempDir(), "sessions"),
		"CACHE_PAGES_DRIVER":      "null",
	}

	root := mustTempGeneratedModuleRoot(t, ".tmp-cache-generation-*", filepath.Join("internal", "resources", "caches"))
	writeFixtureGoMod(t, root, fixtureModuleSpec(
		"example.com/cachegeneration",
		[]string{
			"goforj.dev/cache",
			"goforj.dev/cache/cachecore",
			"goforj.dev/cache/cachetest",
			"goforj.dev/env/v3",
			"goforj.dev/str/v3",
		},
		nil,
		cacheLocalReplaces(t),
	))

	written, err := generateCacheFiles(fixtureGenerationInput(root, environment))
	if err != nil {
		t.Fatalf("GenerateCacheFiles returned error: %v", err)
	}
	if written == 0 {
		t.Fatal("expected generated cache files to be written")
	}

	for _, generatedPath := range []string{
		filepath.Join(root, "internal", "resources", "caches", "manager_gen.go"),
		filepath.Join(root, "internal", "resources", "caches", "accessors_gen.go"),
	} {
		if _, err := os.Stat(generatedPath); err != nil {
			t.Fatalf("expected generated file %s: %v", generatedPath, err)
		}
	}

	storesGen, err := os.ReadFile(filepath.Join(root, "internal", "resources", "caches", "accessors_gen.go"))
	if err != nil {
		t.Fatalf("read accessors_gen.go: %v", err)
	}
	for _, snippet := range []string{
		"func (m *Manager) Sessions()",
		"return m.sessions",
		"func (m *Manager) Pages()",
	} {
		if !strings.Contains(string(storesGen), snippet) {
			t.Fatalf("expected generated accessors to contain %q", snippet)
		}
	}
	managerGen, err := os.ReadFile(filepath.Join(root, "internal", "resources", "caches", "manager_gen.go"))
	if err != nil {
		t.Fatalf("read manager_gen.go: %v", err)
	}
	for _, snippet := range []string{
		`Name: "cache_sessions"`,
		`func (m *Manager) ReadinessChecks() []ReadinessCheck`,
	} {
		if !strings.Contains(string(managerGen), snippet) {
			t.Fatalf("expected generated manager to contain %q", snippet)
		}
	}

	testSource := `package caches

import (
	"context"
	"os"
	"testing"
)

// TestIsolatedCacheStores checks that runtime drivers and other tests cannot affect an App's stores.
func TestIsolatedCacheStores(t *testing.T) {
	t.Setenv("CACHE_DRIVER", "invalid")
	t.Setenv("CACHE_SESSIONS_DRIVER", "invalid")
	first, second := NewIsolatedManager(), NewIsolatedManager()
	for _, name := range []string{"default", "sessions", "pages"} {
		if err := first.Named(name).SetString(t.Context(), "shared", name, 0); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range first.Names() {
		if value, ok, err := first.Named(name).GetString(t.Context(), "shared"); err != nil || !ok || value != name {
			t.Fatalf("store %s returned %q, found=%t, err=%v", name, value, ok, err)
		}
		if _, ok, err := second.Named(name).GetString(t.Context(), "shared"); err != nil || ok {
			t.Fatalf("store %s leaked between Apps, found=%t, err=%v", name, ok, err)
		}
	}
}

func TestGeneratedAccessors(t *testing.T) {
	sessionsDir := t.TempDir()

	t.Setenv("CACHE_DRIVER", "memory")
	t.Setenv("CACHE_SESSIONS_DRIVER", "file")
	t.Setenv("CACHE_SESSIONS_FILE_DIR", sessionsDir)
	t.Setenv("CACHE_PAGES_DRIVER", "null")

	mgr, err := NewManager()
	if err != nil {
		t.Fatalf("NewManager returned error: %v", err)
	}

	if err := mgr.Default().SetString(context.Background(), "default", "alpha", 0); err != nil {
		t.Fatalf("default SetString returned error: %v", err)
	}
	if err := mgr.Sessions().SetString(context.Background(), "session", "bravo", 0); err != nil {
		t.Fatalf("sessions SetString returned error: %v", err)
	}
	if err := mgr.Pages().SetString(context.Background(), "page", "charlie", 0); err != nil {
		t.Fatalf("pages SetString returned error: %v", err)
	}

	if got, ok, err := mgr.Default().GetString(context.Background(), "default"); err != nil || !ok || got != "alpha" {
		t.Fatalf("default GetString = (%q, %v, %v), want (%q, true, nil)", got, ok, err, "alpha")
	}
	if got, ok, err := mgr.Sessions().GetString(context.Background(), "session"); err != nil || !ok || got != "bravo" {
		t.Fatalf("sessions GetString = (%q, %v, %v), want (%q, true, nil)", got, ok, err, "bravo")
	}
	if _, ok, err := mgr.Pages().GetString(context.Background(), "page"); err != nil || ok {
		t.Fatalf("pages GetString = (ok=%v, err=%v), want (false, nil)", ok, err)
	}

	checks := mgr.ReadinessChecks()
	if len(checks) != 3 {
		t.Fatalf("len(ReadinessChecks()) = %d, want 3", len(checks))
	}
	for _, check := range checks {
		if err := check.Check(t.Context()); err != nil {
			t.Fatalf("readiness check %s returned error: %v", check.Name, err)
		}
	}

	var observed []string
	mgr = mgr.WithObserver(ObserverFunc(func(_ context.Context, event CacheOpEvent) {
		if event.Err != nil {
			t.Fatalf("observer saw error: %v", event.Err)
		}
		observed = append(observed, event.Name+":"+event.Operation+":"+string(event.Driver))
		if event.Operation == "get_string" && !event.Hit {
			t.Fatal("expected cache hit for generated observer test")
		}
	}))

	if _, ok, err := mgr.Sessions().GetString(context.Background(), "session"); err != nil || !ok {
		t.Fatalf("observer get string = (ok=%v, err=%v), want (true, nil)", ok, err)
	}
	if len(observed) == 0 {
		t.Fatal("expected observer to capture cache operations")
	}
}

func TestGeneratedAccessorsFallbackWithoutRuntimeEnv(t *testing.T) {
	for _, key := range []string{
		"CACHE_DRIVER",
		"CACHE_SESSIONS_DRIVER",
		"CACHE_SESSIONS_FILE_DIR",
		"CACHE_PAGES_DRIVER",
	} {
		if err := os.Unsetenv(key); err != nil {
			t.Fatalf("unset %s: %v", key, err)
		}
	}

	mgr, err := NewManager()
	if err != nil {
		t.Fatalf("NewManager returned error: %v", err)
	}
	if mgr.Default() == nil {
		t.Fatal("expected default cache fallback")
	}
	if mgr.Sessions() == nil {
		t.Fatal("expected sessions cache fallback")
	}
	if mgr.Pages() == nil {
		t.Fatal("expected pages cache fallback")
	}
	if err := mgr.Sessions().SetString(context.Background(), "session", "fallback", 0); err != nil {
		t.Fatalf("sessions fallback SetString returned error: %v", err)
	}
	if got, ok, err := mgr.Sessions().GetString(context.Background(), "session"); err != nil || !ok || got != "fallback" {
		t.Fatalf("sessions fallback GetString = (%q, %v, %v), want (%q, true, nil)", got, ok, err, "fallback")
	}
}
`
	if err := os.WriteFile(filepath.Join(root, "internal", "resources", "caches", "generated_accessors_test.go"), []byte(testSource), 0o644); err != nil {
		t.Fatalf("write generated test: %v", err)
	}

	runFixtureGoModTidy(t, root, nil)
	runFixtureGoTest(t, root, "./internal/resources/caches", "TestGeneratedAccessors", nil)
}

func TestGenerateCacheFilesChainsMultipleObservers(t *testing.T) {
	t.Parallel()
	environment := map[string]string{
		"CACHE_DRIVER":          "memory",
		"CACHE_SESSIONS_DRIVER": "memory",
	}

	root := mustTempGeneratedModuleRoot(t, ".tmp-cache-observer-chain-*", filepath.Join("internal", "resources", "caches"))
	writeFixtureGoMod(t, root, fixtureModuleSpec(
		"example.com/cacheobserverchain",
		[]string{
			"goforj.dev/cache",
			"goforj.dev/cache/cachecore",
			"goforj.dev/cache/cachetest",
			"goforj.dev/env/v3",
			"goforj.dev/str/v3",
		},
		nil,
		cacheLocalReplaces(t),
	))

	if _, err := generateCacheFiles(fixtureGenerationInput(root, environment)); err != nil {
		t.Fatalf("GenerateCacheFiles returned error: %v", err)
	}

	testSource := `package caches

import (
	"context"
	"testing"

	"goforj.dev/cache"
	"goforj.dev/cache/cachecore"
)

type boundObserverSpy struct {
	t     *testing.T
	calls *int
}

func (spy boundObserverSpy) OnCacheOp(context.Context, CacheOpEvent) {
	spy.t.Fatal("expected the bound observer to handle the event")
}

func (spy boundObserverSpy) BindCacheObserver(name string, driver cachecore.Driver) cache.Observer {
	if name == "default" {
		return nil
	}
	return cache.ObserverFunc(func(_ context.Context, event cache.CacheOpEvent) {
		if name != "sessions" || driver != cachecore.DriverMemory || (event.Operation != "get" && event.Operation != "get_string") || event.Err != nil {
			spy.t.Fatalf("bound observer received unexpected store or event: %q %q %#v", name, driver, event)
		}
		*spy.calls += 1
	})
}

func TestObserverChain(t *testing.T) {
	t.Setenv("CACHE_DRIVER", "memory")
	t.Setenv("CACHE_SESSIONS_DRIVER", "memory")

	mgr, err := NewManager()
	if err != nil {
		t.Fatalf("NewManager returned error: %v", err)
	}
	if err := mgr.Sessions().SetString(context.Background(), "session", "alpha", 0); err != nil {
		t.Fatalf("prime session cache: %v", err)
	}

	var metricsOps int
	var inspectOps int
	mgr = mgr.WithObserver(boundObserverSpy{t: t, calls: &metricsOps})
	mgr = mgr.WithObserver(ObserverFunc(func(_ context.Context, event CacheOpEvent) {
		if event.Err != nil {
			t.Fatalf("inspect observer saw error: %v", event.Err)
		}
		if event.Name == "sessions" && (event.Operation == "get" || event.Operation == "get_string") {
			if metricsOps != inspectOps+1 {
				t.Fatalf("observer order changed: metric observer count = %d", metricsOps)
			}
			inspectOps++
		}
	}))

	if err := mgr.Default().SetString(context.Background(), "default", "beta", 0); err != nil {
		t.Fatalf("write default cache with an opted-out observer: %v", err)
	}
	if _, ok, err := mgr.Sessions().GetString(context.Background(), "session"); err != nil || !ok {
		t.Fatalf("sessions GetString = (ok=%v, err=%v), want (true, nil)", ok, err)
	}
	if metricsOps != 2 {
		t.Fatalf("metrics observer count = %d, want 2", metricsOps)
	}
	if inspectOps != 2 {
		t.Fatalf("inspect observer count = %d, want 2", inspectOps)
	}
}
`
	if err := os.WriteFile(filepath.Join(root, "internal", "resources", "caches", "observer_chain_test.go"), []byte(testSource), 0o644); err != nil {
		t.Fatalf("write generated test: %v", err)
	}

	runFixtureGoModTidy(t, root, nil)
	runFixtureGoTest(t, root, "./internal/resources/caches", "TestObserverChain", nil)
}

// TestGenerateCacheFilesRejectsInvalidShapingConfiguration proves invalid shaping cannot hide behind fail-closed stores.
func TestGenerateCacheFilesRejectsInvalidShapingConfiguration(t *testing.T) {
	t.Parallel()
	environment := map[string]string{"CACHE_DRIVER": "memory"}

	root := mustTempGeneratedModuleRoot(t, ".tmp-cache-shaping-validation-*", filepath.Join("internal", "resources", "caches"))
	writeFixtureGoMod(t, root, fixtureModuleSpec(
		"example.com/cacheshapingvalidation",
		[]string{
			"goforj.dev/cache",
			"goforj.dev/cache/cachecore",
			"goforj.dev/cache/cachetest",
			"goforj.dev/env/v3",
			"goforj.dev/str/v3",
		},
		nil,
		cacheLocalReplaces(t),
	))

	if _, err := generateCacheFiles(fixtureGenerationInput(root, environment)); err != nil {
		t.Fatalf("GenerateCacheFiles returned error: %v", err)
	}

	testSource := `package caches

import (
	"errors"
	"strings"
	"testing"

	"goforj.dev/cache/cachecore"
)

// TestInvalidShapingConfiguration verifies manager construction identifies configuration errors before returning a store.
func TestInvalidShapingConfiguration(t *testing.T) {
	tests := []struct {
		name  string
		key   string
		value string
		want  error
	}{
		{name: "invalid encryption key", key: "CACHE_ENCRYPTION_KEY", value: "too-short", want: cachecore.ErrEncryptionKey},
		{name: "negative max value bytes", key: "CACHE_MAX_VALUE_BYTES", value: "-1", want: cachecore.ErrInvalidMaxValueBytes},
		{name: "reserved compression", key: "CACHE_COMPRESSION", value: "snappy", want: cachecore.ErrUnsupportedCodec},
		{name: "unknown compression", key: "CACHE_COMPRESSION", value: "brotli", want: cachecore.ErrUnsupportedCodec},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("CACHE_DRIVER", "memory")
			t.Setenv(tt.key, tt.value)

			manager, err := NewManager()
			if manager != nil {
				t.Fatal("expected invalid shaping configuration to return a nil manager")
			}
			if !errors.Is(err, tt.want) {
				t.Fatalf("NewManager error = %v, want %v", err, tt.want)
			}
			if !strings.Contains(err.Error(), "cache \"default\": invalid shaping configuration") {
				t.Fatalf("NewManager error %q does not identify the default cache", err)
			}
		})
	}
}
`
	if err := os.WriteFile(filepath.Join(root, "internal", "resources", "caches", "shaping_validation_test.go"), []byte(testSource), 0o644); err != nil {
		t.Fatalf("write generated test: %v", err)
	}

	runFixtureGoModTidy(t, root, nil)
	runFixtureGoTest(t, root, "./internal/resources/caches", "TestInvalidShapingConfiguration", nil)
}

func TestGenerateCacheFilesUsesSupportedDriverImports(t *testing.T) {
	t.Setenv("CACHE_DRIVER", "redis")
	t.Setenv("CACHE_SUPPORTED_DRIVERS", "redis")

	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "internal", "resources", "caches"), 0o755); err != nil {
		t.Fatalf("mkdir cache package: %v", err)
	}

	if _, err := GenerateCacheFiles(root); err != nil {
		t.Fatalf("GenerateCacheFiles returned error: %v", err)
	}

	managerGen, err := os.ReadFile(filepath.Join(root, "internal", "resources", "caches", "manager_gen.go"))
	if err != nil {
		t.Fatalf("read manager_gen.go: %v", err)
	}
	source := string(managerGen)
	if !strings.Contains(source, `"goforj.dev/cache/driver/rediscache"`) {
		t.Fatal("expected generated cache manager to import rediscache from CACHE_SUPPORTED_DRIVERS")
	}
	if !strings.Contains(source, `case driverMemory:`) {
		t.Fatal("expected generated cache manager to keep memory as the no-env fallback")
	}
}

// TestGeneratedCacheManifestIncludesLocalFallbacks proves runtime changes can select local drivers but cannot add external ones.
func TestGeneratedCacheManifestIncludesLocalFallbacks(t *testing.T) {
	t.Parallel()
	environment := map[string]string{
		"CACHE_DRIVER":            "redis",
		"CACHE_SUPPORTED_DRIVERS": "redis",
	}

	root := mustTempGeneratedModuleRoot(t, ".tmp-cache-driver-manifest-*", filepath.Join("internal", "resources", "caches"))
	writeFixtureGoMod(t, root, fixtureModuleSpec(
		"example.com/cachedrivermanifest",
		[]string{
			"goforj.dev/cache",
			"goforj.dev/cache/cachecore",
			"goforj.dev/cache/cachetest",
			"goforj.dev/cache/driver/rediscache",
			"goforj.dev/env/v3",
			"goforj.dev/str/v3",
		},
		nil,
		cacheLocalReplaces(t),
	))
	if _, err := generateCacheFiles(fixtureGenerationInput(root, environment)); err != nil {
		t.Fatalf("GenerateCacheFiles returned error: %v", err)
	}

	testSource := `package caches

import (
	"strings"
	"testing"
)

// TestRuntimeManifestAuthority verifies local drivers remain available while runtime environment cannot add external drivers.
func TestRuntimeManifestAuthority(t *testing.T) {
	t.Setenv("CACHE_DRIVER", "memory")
	t.Setenv("CACHE_SUPPORTED_DRIVERS", "memory,redis")
	_, err := NewManager()
	if err != nil {
		t.Fatalf("build manager with local memory driver: %v", err)
	}

	t.Setenv("CACHE_DRIVER", "memcached")
	_, err = NewManager()
	if err == nil {
		t.Fatal("expected omitted external memcached driver to be rejected")
	}
	for _, expected := range []string{
		"active driver \"memcached\"",
		"compiled choices: file, memory, null, redis",
		"forj generate --cache",
	} {
		if !strings.Contains(err.Error(), expected) {
			t.Fatalf("manifest error %q does not contain %q", err, expected)
		}
	}
}
`
	if err := os.WriteFile(filepath.Join(root, "internal", "resources", "caches", "driver_manifest_test.go"), []byte(testSource), 0o644); err != nil {
		t.Fatalf("write generated manifest test: %v", err)
	}

	runFixtureGoModTidy(t, root, nil)
	runFixtureGoTest(t, root, "./internal/resources/caches", "TestRuntimeManifestAuthority", nil)
}

func TestGenerateCacheFilesAlwaysExposesSessionsAccessor(t *testing.T) {
	t.Parallel()
	environment := map[string]string{"CACHE_DRIVER": "memory"}

	root := mustTempGeneratedModuleRoot(t, ".tmp-cache-sessions-accessor-*", filepath.Join("internal", "resources", "caches"))
	writeFixtureGoMod(t, root, fixtureModuleSpec(
		"example.com/cachesessionsaccessor",
		[]string{
			"goforj.dev/cache",
			"goforj.dev/cache/cachecore",
			"goforj.dev/cache/cachetest",
			"goforj.dev/env/v3",
			"goforj.dev/str/v3",
		},
		nil,
		cacheLocalReplaces(t),
	))

	written, err := generateCacheFiles(fixtureGenerationInput(root, environment))
	if err != nil {
		t.Fatalf("GenerateCacheFiles returned error: %v", err)
	}
	if written == 0 {
		t.Fatal("expected generated cache files to be written")
	}

	accessorsGen, err := os.ReadFile(filepath.Join(root, "internal", "resources", "caches", "accessors_gen.go"))
	if err != nil {
		t.Fatalf("read accessors_gen.go: %v", err)
	}
	if !strings.Contains(string(accessorsGen), "func (m *Manager) Sessions() *cache.Cache") {
		t.Fatal("expected generated cache accessors to always expose Sessions accessor")
	}

	testSource := `package caches

import "testing"

func TestSessionsAccessorExistsWithoutNamedStore(t *testing.T) {
	mgr, err := NewManager()
	if err != nil {
		t.Fatalf("NewManager returned error: %v", err)
	}
	if mgr.Sessions() != nil {
		t.Fatal("expected Sessions accessor to return nil when sessions cache is not configured")
	}
}
`
	if err := os.WriteFile(filepath.Join(root, "internal", "resources", "caches", "sessions_accessor_test.go"), []byte(testSource), 0o644); err != nil {
		t.Fatalf("write generated test: %v", err)
	}

	runFixtureGoModTidy(t, root, nil)
	runFixtureGoTest(t, root, "./internal/resources/caches", "TestSessionsAccessorExistsWithoutNamedStore", nil)
}

func TestGenerateCacheFilesDerivesAccessorNamesFromCacheNames(t *testing.T) {
	t.Parallel()
	environment := map[string]string{
		"CACHE_DRIVER":               "memory",
		"CACHE_SESSIONS_DRIVER":      "redis",
		"CACHE_PAGE_CACHE_DRIVER":    "memcached",
		"CACHE_USER_SESSIONS_DRIVER": "sqlite",
		"CACHE_USER_SESSIONS_DSN":    "file::memory:?cache=shared",
	}

	root := mustTempGeneratedModuleRoot(t, ".tmp-cache-accessor-names-*", filepath.Join("internal", "resources", "caches"))
	writeFixtureGoMod(t, root, fixtureModuleSpec(
		"example.com/cacheaccessornametest",
		[]string{
			"goforj.dev/cache",
			"goforj.dev/cache/cachecore",
			"goforj.dev/cache/cachetest",
			"goforj.dev/cache/driver/dynamocache",
			"goforj.dev/cache/driver/memcachedcache",
			"goforj.dev/cache/driver/mysqlcache",
			"goforj.dev/cache/driver/natscache",
			"goforj.dev/cache/driver/postgrescache",
			"goforj.dev/cache/driver/rediscache",
			"goforj.dev/cache/driver/sqlcore",
			"goforj.dev/cache/driver/sqlitecache",
			"goforj.dev/env/v3",
			"github.com/nats-io/nats.go",
			"goforj.dev/str/v3",
		},
		nil,
		cacheLocalReplaces(t),
	))
	written, err := generateCacheFiles(fixtureGenerationInput(root, environment))
	if err != nil {
		t.Fatalf("GenerateCacheFiles returned error: %v", err)
	}
	if written == 0 {
		t.Fatal("expected generated cache files to be written")
	}

	storesGen, err := os.ReadFile(filepath.Join(root, "internal", "resources", "caches", "accessors_gen.go"))
	if err != nil {
		t.Fatalf("read accessors_gen.go: %v", err)
	}
	for _, snippet := range []string{
		"func (m *Manager) Sessions()",
		"func (m *Manager) PageCache()",
		"func (m *Manager) UserSessions()",
	} {
		if !strings.Contains(string(storesGen), snippet) {
			t.Fatalf("expected generated accessor to contain %q", snippet)
		}
	}

	testSource := `package caches

import "testing"

func TestGeneratedAccessorNames(t *testing.T) {
	_ = (*Manager).Sessions
	_ = (*Manager).PageCache
	_ = (*Manager).UserSessions
}
`
	if err := os.WriteFile(filepath.Join(root, "internal", "resources", "caches", "generated_accessor_names_test.go"), []byte(testSource), 0o644); err != nil {
		t.Fatalf("write generated test: %v", err)
	}

	runFixtureGoModTidy(t, root, nil)
	runFixtureGoTest(t, root, "./internal/resources/caches", "TestGeneratedAccessorNames", nil)
}

// TestGenerateCacheFilesIgnoresUnknownEnvVars leaves similarly prefixed application settings unclaimed.
func TestGenerateCacheFilesIgnoresUnknownEnvVars(t *testing.T) {
	t.Setenv("CACHE_DRIVER", "memory")
	t.Setenv("CACHE_SESSIONS_DRVIER", "redis")

	if _, err := GenerateCacheFiles(t.TempDir()); err != nil {
		t.Fatalf("GenerateCacheFiles() rejected an unrecognized application env var: %v", err)
	}
}

func TestGenerateCacheFilesRejectsWrongDriverEnvVars(t *testing.T) {
	t.Setenv("CACHE_DRIVER", "memory")
	t.Setenv("CACHE_SESSIONS_DRIVER", "redis")
	t.Setenv("CACHE_SESSIONS_FILE_DIR", t.TempDir())

	_, err := GenerateCacheFiles(t.TempDir())
	if err == nil {
		t.Fatal("expected GenerateCacheFiles to reject wrong-driver cache env vars")
	}
	if !strings.Contains(err.Error(), "CACHE_SESSIONS_FILE_DIR") {
		t.Fatalf("expected error to mention wrong-driver env var, got: %v", err)
	}
	if !strings.Contains(err.Error(), `driver "redis"`) {
		t.Fatalf("expected error to mention redis driver, got: %v", err)
	}
}

func TestGenerateCacheFilesAllowsInactiveRootDriverEnvVars(t *testing.T) {
	t.Setenv("CACHE_DRIVER", "memory")
	t.Setenv("CACHE_ADDR", "127.0.0.1:6379")
	t.Setenv("CACHE_DB", "0")

	if _, err := GenerateCacheFiles(t.TempDir()); err != nil {
		t.Fatalf("expected GenerateCacheFiles to allow documented inactive root cache env vars, got %v", err)
	}
}

// TestGenerateCacheFilesDriverMatrixCompiles keeps every generated Cache driver compatible with the versions shipped together by GoForj.
func TestGenerateCacheFilesDriverMatrixCompiles(t *testing.T) {
	t.Parallel()
	driverModules := []string{
		"goforj.dev/cache/driver/dynamocache",
		"goforj.dev/cache/driver/memcachedcache",
		"goforj.dev/cache/driver/mysqlcache",
		"goforj.dev/cache/driver/natscache",
		"goforj.dev/cache/driver/postgrescache",
		"goforj.dev/cache/driver/rediscache",
		"goforj.dev/cache/driver/sqlitecache",
		"github.com/nats-io/nats.go",
	}
	environment := map[string]string{
		"CACHE_DRIVER":                     "memory",
		"CACHE_REDIS_DRIVER":               "redis",
		"CACHE_REDIS_ADDR":                 "127.0.0.1:6379",
		"CACHE_REDIS_TLS":                  "true",
		"CACHE_REDIS_INSECURE_SKIP_VERIFY": "true",
		"CACHE_MEMCACHED_DRIVER":           "memcached",
		"CACHE_MEMCACHED_ADDRESSES":        "127.0.0.1:11211,127.0.0.1:11212",
		"CACHE_DYNAMO_DRIVER":              "dynamodb",
		"CACHE_DYNAMO_REGION":              "us-east-1",
		"CACHE_DYNAMO_ENDPOINT":            "http://127.0.0.1:8000",
		"CACHE_DYNAMO_TABLE":               "cache_entries",
		"CACHE_SQLITE_DRIVER":              "sqlite",
		"CACHE_SQLITE_DSN":                 "file::memory:?cache=shared",
		"CACHE_SQLITE_TABLE":               "cache_entries",
		"CACHE_POSTGRES_DRIVER":            "postgres",
		"CACHE_POSTGRES_DSN":               "postgres://user:pass@127.0.0.1:5432/app?sslmode=disable",
		"CACHE_POSTGRES_TABLE":             "cache_entries",
		"CACHE_MYSQL_DRIVER":               "mysql",
		"CACHE_MYSQL_DSN":                  "user:pass@tcp(127.0.0.1:3306)/app?parseTime=true",
		"CACHE_MYSQL_TABLE":                "cache_entries",
		"CACHE_NATS_DRIVER":                "nats",
		"CACHE_NATS_URL":                   "nats://127.0.0.1:4222",
		"CACHE_NATS_BUCKET":                "CACHE_TEST",
		"CACHE_NATS_BUCKET_TTL":            "true",
		"CACHE_NATS_BUCKET_TTL_SECONDS":    "60",
		"CACHE_NATS_DESCRIPTION":           "cache test bucket",
		"CACHE_NATS_HISTORY":               "5",
		"CACHE_NATS_MAX_BYTES":             "4096",
		"CACHE_NATS_MAX_VALUE_SIZE":        "1024",
		"CACHE_NATS_REPLICAS":              "1",
		"CACHE_NATS_STORAGE":               "file",
		"CACHE_NATS_COMPRESSED":            "true",
	}

	root := mustTempGeneratedModuleRoot(t, ".tmp-cache-driver-matrix-*", filepath.Join("internal", "resources", "caches"))
	writeFixtureGoMod(t, root, fixtureModuleSpec(
		"example.com/cachedrivermatrix",
		[]string{
			"goforj.dev/cache",
			"goforj.dev/cache/cachecore",
			"goforj.dev/cache/cachetest",
			"goforj.dev/cache/driver/sqlcore",
			"goforj.dev/env/v3",
			"goforj.dev/str/v3",
		},
		driverModules,
		cacheLocalReplaces(t),
	))
	written, err := generateCacheFiles(fixtureGenerationInput(root, environment))
	if err != nil {
		t.Fatalf("GenerateCacheFiles returned error: %v", err)
	}
	if written == 0 {
		t.Fatal("expected generated cache files to be written")
	}

	configGenPath := filepath.Join(root, "internal", "resources", "caches", "manager_gen.go")
	configGen, err := os.ReadFile(configGenPath)
	if err != nil {
		t.Fatalf("read manager_gen.go: %v", err)
	}
	for _, importPath := range []string{
		`"goforj.dev/cache/driver/rediscache"`,
		`"goforj.dev/cache/driver/memcachedcache"`,
		`"goforj.dev/cache/driver/dynamocache"`,
		`"goforj.dev/cache/driver/sqlitecache"`,
		`"goforj.dev/cache/driver/postgrescache"`,
		`"goforj.dev/cache/driver/mysqlcache"`,
		`"goforj.dev/cache/driver/natscache"`,
		`"github.com/nats-io/nats.go"`,
	} {
		if !strings.Contains(string(configGen), importPath) {
			t.Fatalf("expected manager_gen.go to import %s", importPath)
		}
	}

	runFixtureGoModTidy(t, root, nil)
	assertFixtureGoModPins(t, root, driverModules...)
	runFixtureGoTest(t, root, "./internal/resources/caches", "TestDoesNotExist", nil)
}

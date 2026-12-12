package generate

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestGenerateStorageFilesSupportsDefaultAndNamedAccessors(t *testing.T) {
	t.Setenv("STORAGE_DRIVER", "local")
	t.Setenv("STORAGE_ROOT", "storage/app/private")
	t.Setenv("STORAGE_PUBLIC_DRIVER", "local")
	t.Setenv("STORAGE_PUBLIC_ROOT", "storage/app/public")
	t.Setenv("STORAGE_AVATARS_DRIVER", "local")
	t.Setenv("STORAGE_AVATARS_ROOT", "storage/app/avatars")

	root := mustTempGeneratedModuleRoot(t, "forj-storage-generation-*", filepath.Join("internal", "resources", "storages"))
	writeFixtureGoMod(t, root, fixtureModuleSpec("example.com/storagegeneration", []string{"goforj.dev/storage", "goforj.dev/storage/storagecore", "goforj.dev/storage/driver/localstorage", "goforj.dev/env/v2"}, nil, nil))

	written, err := GenerateStorageFiles(root)
	if err != nil {
		t.Fatalf("GenerateStorageFiles returned error: %v", err)
	}
	if written == 0 {
		t.Fatal("expected generated storage files to be written")
	}

	for _, generatedPath := range []string{
		filepath.Join(root, "internal", "resources", "storages", "manager_gen.go"),
		filepath.Join(root, "internal", "resources", "storages", "accessors_gen.go"),
	} {
		if _, err := os.Stat(generatedPath); err != nil {
			t.Fatalf("expected generated file %s: %v", generatedPath, err)
		}
	}

	disksGen, err := os.ReadFile(filepath.Join(root, "internal", "resources", "storages", "accessors_gen.go"))
	if err != nil {
		t.Fatalf("read accessors_gen.go: %v", err)
	}
	for _, snippet := range []string{
		"func (m *Manager) Public()",
		"func (m *Manager) Avatars()",
	} {
		if !strings.Contains(string(disksGen), snippet) {
			t.Fatalf("expected generated accessors to contain %q", snippet)
		}
	}
	managerGen, err := os.ReadFile(filepath.Join(root, "internal", "resources", "storages", "manager_gen.go"))
	if err != nil {
		t.Fatalf("read manager_gen.go: %v", err)
	}
	for _, snippet := range []string{
		`Name: "storage_public"`,
		`func (m *Manager) ReadinessChecks() []ReadinessCheck`,
	} {
		if !strings.Contains(string(managerGen), snippet) {
			t.Fatalf("expected generated manager to contain %q", snippet)
		}
	}

	testSource := `package storages

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"goforj.dev/storage"
	"goforj.dev/storage/driver/localstorage"
	"goforj.dev/storage/storagecore"
)

// boundedStorage implements bounded reads without a stream, as some remote drivers do.
type boundedStorage struct{ storage.Storage }

// GetWithLimit rejects a file that grew after a successful preflight.
func (d boundedStorage) GetWithLimit(context.Context, string, int64) ([]byte, error) {
	return nil, storage.ErrTooLarge
}

// trackedStorage records generated-manager ownership without reimplementing storage operations.
type trackedStorage struct {
	storage.Storage
	closeCalls *atomic.Int32
	closeErr   error
}

// Close records one underlying resource release and returns its configured failure.
func (s *trackedStorage) Close() error {
	s.closeCalls.Add(1)
	return s.closeErr
}

// streamingStorage exposes the object API and validates the caller's operation context.
type streamingStorage struct {
	storage.Storage
	ctx context.Context
}

// WalkObjects supplies one entry through the observed callback.
func (s streamingStorage) WalkObjects(ctx context.Context, prefix string, visit func(storagecore.ObjectInfo) error) error {
	if ctx != s.ctx {
		return errors.New("walk lost operation context")
	}
	return visit(storagecore.ObjectInfo{Key: prefix + "/file"})
}

// OpenObject provides a response stream owned by the caller.
func (s streamingStorage) OpenObject(ctx context.Context, key string, options storagecore.OpenObjectOptions) (*storagecore.ObjectReader, error) {
	if ctx != s.ctx {
		return nil, errors.New("open lost operation context")
	}
	return &storagecore.ObjectReader{
		ReadCloser: io.NopCloser(strings.NewReader("data")),
		Info: storagecore.ObjectInfo{Key: key, Size: 4, Version: options.Version},
	}, nil
}

// PutObject reads the caller's stream and returns the recorded object size.
func (s streamingStorage) PutObject(ctx context.Context, key string, body io.Reader, options storagecore.PutObjectOptions) (storagecore.ObjectInfo, error) {
	if ctx != s.ctx {
		return storagecore.ObjectInfo{}, errors.New("put lost operation context")
	}
	size, err := io.Copy(io.Discard, body)
	if err != nil {
		return storagecore.ObjectInfo{}, err
	}
	if size != options.Size {
		return storagecore.ObjectInfo{}, errors.New("put lost declared size")
	}
	return storagecore.ObjectInfo{Key: key, Size: size, Metadata: options.Metadata}, nil
}

// TestObservedObjectCapability discovers the driver API through the generated wrapper.
func TestObservedObjectCapability(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var operations []string
	var expectedErr error
	observer := ObserverFunc(func(observedCtx context.Context, event StorageOpEvent) {
		if observedCtx != ctx || event.Err != expectedErr || event.Disk != "test" || event.Driver != "s3" {
			t.Errorf("unexpected context or error for %s: %v", event.Operation, event.Err)
		}
		operations = append(operations, event.Operation)
	})
	wrapped := wrapObservedStorage(streamingStorage{ctx: ctx}, "test", "s3", observer)
	objects, err := storage.Objects(wrapped)
	if err != nil {
		t.Fatal(err)
	}
	const key = "test//../file"
	var keys []string
	if err := objects.WalkObjects(ctx, "test//..", func(info storagecore.ObjectInfo) error {
		keys = append(keys, info.Key)
		return nil
	}); err != nil || !slices.Equal(keys, []string{key}) {
		t.Fatalf("walk = %v, %v", keys, err)
	}
	reader, err := objects.OpenObject(ctx, key, storagecore.OpenObjectOptions{Version: "v1"})
	if err != nil {
		t.Fatal(err)
	}
	data, readErr := io.ReadAll(reader)
	if err := errors.Join(readErr, reader.Close()); err != nil || string(data) != "data" || reader.Info.Key != key || reader.Info.Version != "v1" {
		t.Fatalf("open = %q, %+v, %v", data, reader.Info, err)
	}
	options := storagecore.PutObjectOptions{Size: 4, Metadata: storagecore.ObjectMetadata{ContentType: "text/plain"}}
	info, err := objects.PutObject(ctx, key, strings.NewReader("data"), options)
	if err != nil || info.Key != key || info.Size != 4 || info.Metadata.ContentType != "text/plain" {
		t.Fatalf("put = %+v, %v", info, err)
	}
	expectedErr = errors.New("stop walking")
	if err := objects.WalkObjects(ctx, "test", func(storagecore.ObjectInfo) error { return expectedErr }); err != expectedErr {
		t.Fatalf("walk callback error = %v", err)
	}
	if !slices.Equal(operations, []string{"walk_objects", "open_object", "put_object", "walk_objects"}) {
		t.Fatalf("observer operations = %v", operations)
	}

	unsupported := wrapObservedStorage(&trackedStorage{}, "test", "local", observer)
	if _, err := storage.Objects(unsupported); !errors.Is(err, storage.ErrUnsupported) {
		t.Fatalf("unsupported Objects = %v", err)
	}
}

func TestGeneratedAccessors(t *testing.T) {
	defaultRoot := t.TempDir()
	publicRoot := t.TempDir()
	avatarsRoot := t.TempDir()
	archiveLogsRoot := t.TempDir()

	t.Setenv("STORAGE_DRIVER", "local")
	t.Setenv("STORAGE_ROOT", defaultRoot)
	t.Setenv("STORAGE_PUBLIC_DRIVER", "local")
	t.Setenv("STORAGE_PUBLIC_ROOT", publicRoot)
	t.Setenv("STORAGE_AVATARS_DRIVER", "local")
	t.Setenv("STORAGE_AVATARS_ROOT", avatarsRoot)
	t.Setenv("STORAGE_ARCHIVE_LOGS_DRIVER", "local")
	t.Setenv("STORAGE_ARCHIVE_LOGS_ROOT", archiveLogsRoot)

	config, err := LoadConfigFromEnv()
	if err != nil {
		t.Fatalf("LoadConfigFromEnv returned error: %v", err)
	}
	if _, ok := config.Disks["archive_logs"]; !ok {
		t.Fatalf("LoadConfigFromEnv disks = %#v, want multiword archive_logs disk", config.Disks)
	}

	mgr, err := NewManager()
	if err != nil {
		t.Fatalf("NewManager returned error: %v", err)
	}

	if err := mgr.Default().Put(t.Context(), "default.txt", []byte("default")); err != nil {
		t.Fatalf("default Put returned error: %v", err)
	}
	if err := mgr.Public().Put(t.Context(), "public.txt", []byte("public")); err != nil {
		t.Fatalf("public Put returned error: %v", err)
	}
	if err := mgr.Avatars().Put(t.Context(), "avatar.txt", []byte("avatar")); err != nil {
		t.Fatalf("avatars Put returned error: %v", err)
	}

	for _, tc := range []struct {
		name     string
		root     string
		filename string
		want     string
	}{
		{name: "default", root: defaultRoot, filename: "default.txt", want: "default"},
		{name: "public", root: publicRoot, filename: "public.txt", want: "public"},
		{name: "avatars", root: avatarsRoot, filename: "avatar.txt", want: "avatar"},
	} {
		content, err := os.ReadFile(filepath.Join(tc.root, tc.filename))
		if err != nil {
			t.Fatalf("%s file missing: %v", tc.name, err)
		}
		if string(content) != tc.want {
			t.Fatalf("%s file content = %q, want %q", tc.name, string(content), tc.want)
		}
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
	mgr = mgr.WithObserver(ObserverFunc(func(_ context.Context, event StorageOpEvent) {
		if event.Err != nil {
			t.Fatalf("observer saw error: %v", event.Err)
		}
		observed = append(observed, event.Disk+":"+event.Operation+":"+event.Driver)
	}))

	if _, err := mgr.Public().Get(t.Context(), "public.txt"); err != nil {
		t.Fatalf("observer Get returned error: %v", err)
	}
	if len(observed) == 0 {
		t.Fatal("expected observer to capture storage operations")
	}

	if err := storage.WriteStream(t.Context(), mgr.Public(), "stream.txt", strings.NewReader("streamed")); err != nil {
		t.Fatalf("observed WriteStream: %v", err)
	}
	got, err := storage.GetWithLimit(t.Context(), mgr.Public(), "stream.txt", 8)
	if err != nil || string(got) != "streamed" {
		t.Fatalf("observed GetWithLimit = %q, %v", got, err)
	}
	for _, event := range []string{"public:write_stream:local", "public:get_with_limit:local"} {
		if !slices.Contains(observed, event) {
			t.Errorf("storage observer events = %v, want %q", observed, event)
		}
	}

	t.Run("observer preserves driver-specific bounded reads", func(t *testing.T) {
		raw := boundedStorage{Storage: mgr.Public()}
		var event StorageOpEvent
		disk := wrapObservedStorage(raw, "bounded", "remote", ObserverFunc(func(_ context.Context, got StorageOpEvent) {
			event = got
		}))
		got, err := storage.GetWithLimit(t.Context(), disk, "stream.txt", 7)
		if got != nil || !errors.Is(err, storage.ErrTooLarge) {
			t.Fatalf("bounded read returned %q, %v", got, err)
		}
		if event.Operation != "get_with_limit" || !errors.Is(event.Err, storage.ErrTooLarge) {
			t.Fatalf("observer event = %+v", event)
		}
	})

	t.Run("manager close is idempotent and deduplicates shared disks", func(t *testing.T) {
		firstInner, err := storage.Build(t.Context(), localstorage.Config{Root: t.TempDir()})
		if err != nil {
			t.Fatalf("build first disk: %v", err)
		}
		secondInner, err := storage.Build(t.Context(), localstorage.Config{Root: t.TempDir()})
		if err != nil {
			t.Fatalf("build second disk: %v", err)
		}
		firstErr := errors.New("first close failed")
		secondErr := errors.New("second close failed")
		var firstCalls atomic.Int32
		var secondCalls atomic.Int32
		first := &trackedStorage{Storage: firstInner, closeCalls: &firstCalls, closeErr: firstErr}
		second := &trackedStorage{Storage: secondInner, closeCalls: &secondCalls, closeErr: secondErr}
		owned := &Manager{ownedDisks: []ownedStorageDisk{
			{name: "default", disk: first},
			{name: "shared", disk: first},
			{name: "archive", disk: second},
		}}
		closeErr := owned.Close()
		if !errors.Is(closeErr, firstErr) || !errors.Is(closeErr, secondErr) {
			t.Fatalf("Close error = %v, want both disk failures", closeErr)
		}
		if err := owned.Close(); !errors.Is(err, firstErr) || !errors.Is(err, secondErr) {
			t.Fatalf("second Close error = %v, want retained failures", err)
		}
		if got := firstCalls.Load(); got != 1 {
			t.Fatalf("shared disk close calls = %d, want 1", got)
		}
		if got := secondCalls.Load(); got != 1 {
			t.Fatalf("archive disk close calls = %d, want 1", got)
		}
	})

	t.Run("observer closes the driver once", func(t *testing.T) {
		inner, err := storage.Build(t.Context(), localstorage.Config{Root: t.TempDir()})
		if err != nil {
			t.Fatalf("build observed disk: %v", err)
		}
		var closeCalls atomic.Int32
		tracked := &trackedStorage{Storage: inner, closeCalls: &closeCalls}
		wrapped := wrapObservedStorage(tracked, "default", "local", ObserverFunc(func(context.Context, StorageOpEvent) {}))
		if err := wrapped.Close(); err != nil {
			t.Fatalf("close observed disk: %v", err)
		}
		if err := wrapped.Close(); err != nil {
			t.Fatalf("close observed disk again: %v", err)
		}
		if got := closeCalls.Load(); got != 1 {
			t.Fatalf("observed disk close calls = %d, want 1", got)
		}
	})

	t.Run("later initialization failure closes prior disks", func(t *testing.T) {
		inner, err := storage.Build(t.Context(), localstorage.Config{Root: t.TempDir()})
		if err != nil {
			t.Fatalf("build cleanup disk: %v", err)
		}
		initializationErr := errors.New("later disk failed")
		cleanupErr := errors.New("cleanup failed")
		var closeCalls atomic.Int32
		opened := &trackedStorage{Storage: inner, closeCalls: &closeCalls, closeErr: cleanupErr}
		buildCalls := 0
		_, err = newManagerFromEnvWithBuilder(func(context.Context, storage.DriverConfig) (storage.Storage, error) {
			buildCalls++
			if buildCalls == 1 {
				return opened, nil
			}
			return nil, initializationErr
		})
		if !errors.Is(err, initializationErr) || !errors.Is(err, cleanupErr) {
			t.Fatalf("initialization error = %v, want construction and cleanup failures", err)
		}
		if got := closeCalls.Load(); got != 1 {
			t.Fatalf("previously opened disk close calls = %d, want 1", got)
		}
	})
}
`
	if err := os.WriteFile(filepath.Join(root, "internal", "resources", "storages", "generated_accessors_test.go"), []byte(testSource), 0o644); err != nil {
		t.Fatalf("write generated test: %v", err)
	}

	runFixtureGoModTidy(t, root, nil)
	runFixtureGoTest(t, root, "./internal/resources/storages", "^Test(GeneratedAccessors|ObservedObjectCapability)$", nil)
}

func TestGenerateStorageFilesUsesSupportedDriverImports(t *testing.T) {
	t.Setenv("STORAGE_DRIVER", "s3")
	t.Setenv("STORAGE_SUPPORTED_DRIVERS", "s3")

	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "internal", "resources", "storages"), 0o755); err != nil {
		t.Fatalf("mkdir storage package: %v", err)
	}

	if _, err := GenerateStorageFiles(root); err != nil {
		t.Fatalf("GenerateStorageFiles returned error: %v", err)
	}

	managerGen, err := os.ReadFile(filepath.Join(root, "internal", "resources", "storages", "manager_gen.go"))
	if err != nil {
		t.Fatalf("read manager_gen.go: %v", err)
	}
	source := string(managerGen)
	if !strings.Contains(source, `"goforj.dev/storage/driver/s3storage"`) {
		t.Fatal("expected generated storage manager to import s3storage from STORAGE_SUPPORTED_DRIVERS")
	}
	if !strings.Contains(source, `"goforj.dev/storage/driver/localstorage"`) {
		t.Fatal("expected generated storage manager to keep localstorage as the no-env fallback")
	}
}

func TestGenerateStorageFilesChainsMultipleObservers(t *testing.T) {
	t.Setenv("STORAGE_DRIVER", "local")
	t.Setenv("STORAGE_ROOT", "storage/app/private")
	t.Setenv("STORAGE_PUBLIC_DRIVER", "local")
	t.Setenv("STORAGE_PUBLIC_ROOT", "storage/app/public")

	root := mustTempGeneratedModuleRoot(t, "forj-storage-observer-chain-*", filepath.Join("internal", "resources", "storages"))
	writeFixtureGoMod(t, root, fixtureModuleSpec("example.com/storageobserverchain", []string{"goforj.dev/storage", "goforj.dev/storage/storagecore", "goforj.dev/storage/driver/localstorage", "goforj.dev/env/v2"}, nil, nil))

	if _, err := GenerateStorageFiles(root); err != nil {
		t.Fatalf("GenerateStorageFiles returned error: %v", err)
	}

	testSource := `package storages

import (
	"context"
	"testing"
)

// boundStorageObserverSpy accepts named disks and declines binding the default disk.
type boundStorageObserverSpy struct {
	t *testing.T
	boundCalls *int
	unboundCalls *int
}

// OnStorageOp verifies the default disk falls back to the original observer.
func (spy boundStorageObserverSpy) OnStorageOp(_ context.Context, event StorageOpEvent) {
	if event.Disk != "default" || event.Operation != "put" || event.Err != nil {
		spy.t.Fatalf("unbound observer received unexpected event: %#v", event)
	}
	*spy.unboundCalls += 1
}

// BindStorageObserver verifies the named disk carries its bound metadata to the observer.
func (spy boundStorageObserverSpy) BindStorageObserver(disk, driver string) Observer {
	if disk == "default" {
		return nil
	}
	return ObserverFunc(func(_ context.Context, event StorageOpEvent) {
		if event.Err != nil || disk != "public" || driver != "local" || event.Disk != disk || event.Driver != driver || event.Operation != "get" {
			spy.t.Fatalf("bound observer received unexpected disk or event: %q %q %#v", disk, driver, event)
		}
		*spy.boundCalls += 1
	})
}

// TestObserverChain verifies binding preserves observer order and the unbound fallback.
func TestObserverChain(t *testing.T) {
	mgr, err := NewManager()
	if err != nil {
		t.Fatalf("NewManager returned error: %v", err)
	}
	if err := mgr.Public().Put(t.Context(), "public.txt", []byte("hello")); err != nil {
		t.Fatalf("prime public disk: %v", err)
	}

	var metricsOps int
	var unboundOps int
	var inspectOps int
	mgr = mgr.WithObserver(boundStorageObserverSpy{t: t, boundCalls: &metricsOps, unboundCalls: &unboundOps})
	mgr = mgr.WithObserver(ObserverFunc(func(_ context.Context, event StorageOpEvent) {
		if event.Err != nil {
			t.Fatalf("inspect observer saw error: %v", event.Err)
		}
		if event.Disk == "public" && event.Operation == "get" && event.Driver == "local" {
			if metricsOps != 1 {
				t.Fatalf("observer order changed: metric observer count = %d", metricsOps)
			}
			inspectOps++
		}
	}))

	if err := mgr.Default().Put(t.Context(), "default.txt", []byte("hello")); err != nil {
		t.Fatalf("default Put returned error: %v", err)
	}
	if unboundOps != 1 {
		t.Fatalf("unbound observer saw %d default operations, want 1", unboundOps)
	}
	if _, err := mgr.Public().Get(t.Context(), "public.txt"); err != nil {
		t.Fatalf("public Get returned error: %v", err)
	}
	if metricsOps != 1 {
		t.Fatalf("metrics observer count = %d, want 1", metricsOps)
	}
	if inspectOps != 1 {
		t.Fatalf("inspect observer count = %d, want 1", inspectOps)
	}
}
`
	if err := os.WriteFile(filepath.Join(root, "internal", "resources", "storages", "observer_chain_test.go"), []byte(testSource), 0o644); err != nil {
		t.Fatalf("write generated test: %v", err)
	}

	runFixtureGoModTidy(t, root, nil)
	runFixtureGoTest(t, root, "./internal/resources/storages", "TestObserverChain", nil)
}

func TestGenerateStorageFilesTracksOptionalDiskWarnings(t *testing.T) {
	t.Setenv("STORAGE_DRIVER", "local")
	t.Setenv("STORAGE_ROOT", "storage/app/private")
	t.Setenv("STORAGE_REDIS_BACKED_DRIVER", "redis")

	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "internal", "resources", "storages"), 0o755); err != nil {
		t.Fatalf("mkdir storage package: %v", err)
	}

	if _, err := GenerateStorageFiles(root); err != nil {
		t.Fatalf("GenerateStorageFiles returned error: %v", err)
	}

	managerGen, err := os.ReadFile(filepath.Join(root, "internal", "resources", "storages", "manager_gen.go"))
	if err != nil {
		t.Fatalf("read manager_gen.go: %v", err)
	}
	source := string(managerGen)
	for _, snippet := range []string{
		`OptionalDiskWarning`,
		`type OptionalDiskWarning struct {`,
		`func (m *Manager) Warnings() []OptionalDiskWarning {`,
		`diskRedisBacked, warningRedisBacked, err := optionalDiskFromScope(storageScope, storage.DiskName("redis_backed"), build)`,
		`manager.warnings = append(manager.warnings, *warningRedisBacked)`,
		`func optionalDiskFromScope(storageScope env.Scope, name storage.DiskName, build func(context.Context, storage.DriverConfig) (storage.Storage, error)) (storage.Storage, *OptionalDiskWarning, error) {`,
		`Error:  err.Error(),`,
	} {
		if !strings.Contains(source, snippet) {
			t.Fatalf("expected generated storage manager to contain %q", snippet)
		}
	}
}

// TestGenerateStorageFilesIgnoresUnknownEnvVars leaves similarly prefixed application settings unclaimed.
func TestGenerateStorageFilesIgnoresUnknownEnvVars(t *testing.T) {
	t.Setenv("STORAGE_DRIVER", "local")
	t.Setenv("STORAGE_PUBLIC_ROOOT", "storage/app/public")

	if _, err := GenerateStorageFiles(t.TempDir()); err != nil {
		t.Fatalf("GenerateStorageFiles() rejected an unrecognized application env var: %v", err)
	}
}

func TestGenerateStorageFilesRejectsWrongDriverEnvVars(t *testing.T) {
	t.Setenv("STORAGE_DRIVER", "local")
	t.Setenv("STORAGE_PUBLIC_DRIVER", "local")
	t.Setenv("STORAGE_PUBLIC_BUCKET", "public-assets")

	_, err := GenerateStorageFiles(t.TempDir())
	if err == nil {
		t.Fatal("expected GenerateStorageFiles to reject wrong-driver storage env vars")
	}
	if !strings.Contains(err.Error(), "STORAGE_PUBLIC_BUCKET") {
		t.Fatalf("expected error to mention wrong-driver env var, got: %v", err)
	}
	if !strings.Contains(err.Error(), `driver "local"`) {
		t.Fatalf("expected error to mention local driver, got: %v", err)
	}
}

func TestGenerateStorageFilesAllowsInactiveRootDriverEnvVars(t *testing.T) {
	t.Setenv("STORAGE_DRIVER", "local")
	t.Setenv("STORAGE_BUCKET", "assets")
	t.Setenv("STORAGE_REGION", "us-east-1")

	if _, err := GenerateStorageFiles(t.TempDir()); err != nil {
		t.Fatalf("expected GenerateStorageFiles to allow documented inactive root storage env vars, got %v", err)
	}
}

func TestGenerateStorageFilesLocalManagerCreatesMissingRoots(t *testing.T) {
	t.Setenv("STORAGE_DRIVER", "local")
	t.Setenv("STORAGE_ROOT", filepath.Join(t.TempDir(), "private"))
	t.Setenv("STORAGE_FAVICONS_DRIVER", "local")
	t.Setenv("STORAGE_FAVICONS_ROOT", filepath.Join(t.TempDir(), "favicons"))

	repoRoot := repoRoot(t)
	root, err := os.MkdirTemp(repoRoot, ".tmp-storage-generation-*")
	if err != nil {
		t.Fatalf("mkdir temp generation root: %v", err)
	}
	defer os.RemoveAll(root)
	if err := os.MkdirAll(filepath.Join(root, "internal", "resources", "storages"), 0o755); err != nil {
		t.Fatalf("mkdir storage package: %v", err)
	}

	written, err := GenerateStorageFiles(root)
	if err != nil {
		t.Fatalf("GenerateStorageFiles returned error: %v", err)
	}
	if written == 0 {
		t.Fatal("expected generated storage files to be written")
	}

	testSource := `package storages

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNewManagerCreatesMissingLocalRoots(t *testing.T) {
	defaultRoot := filepath.Join(t.TempDir(), "private")
	faviconRoot := filepath.Join(t.TempDir(), "favicons")

	t.Setenv("STORAGE_DRIVER", "local")
	t.Setenv("STORAGE_ROOT", defaultRoot)
	t.Setenv("STORAGE_FAVICONS_DRIVER", "local")
	t.Setenv("STORAGE_FAVICONS_ROOT", faviconRoot)

	if _, err := os.Stat(defaultRoot); !os.IsNotExist(err) {
		t.Fatalf("expected default root to be absent before NewManager, got %v", err)
	}
	if _, err := os.Stat(faviconRoot); !os.IsNotExist(err) {
		t.Fatalf("expected favicon root to be absent before NewManager, got %v", err)
	}

	mgr, err := NewManager()
	if err != nil {
		t.Fatalf("NewManager returned error: %v", err)
	}
	if mgr.Default() == nil {
		t.Fatal("expected default disk")
	}
	if mgr.Favicons() == nil {
		t.Fatal("expected favicons disk")
	}
	for _, path := range []string{defaultRoot, faviconRoot} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("expected root %s to exist: %v", path, err)
		}
		if !info.IsDir() {
			t.Fatalf("expected root %s to be a directory", path)
		}
	}
}
`
	if err := os.WriteFile(filepath.Join(root, "internal", "resources", "storages", "generated_local_root_test.go"), []byte(testSource), 0o644); err != nil {
		t.Fatalf("write generated test: %v", err)
	}

	relRoot, err := filepath.Rel(repoRoot, root)
	if err != nil {
		t.Fatalf("relative temp path: %v", err)
	}
	pkgPath := "./" + filepath.ToSlash(filepath.Join(relRoot, "internal", "resources", "storages"))
	cmd := exec.Command("go", "test", pkgPath, "-run", "TestNewManagerCreatesMissingLocalRoots", "-count=1")
	cmd.Dir = repoRoot
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("generated storage package test failed: %v\n%s", err, strings.TrimSpace(string(output)))
	}
}

// TestGenerateStorageFilesDriverMatrixCompiles keeps every generated Storage driver compatible with the versions shipped together by GoForj.
func TestGenerateStorageFilesDriverMatrixCompiles(t *testing.T) {
	t.Parallel()
	driverModules := []string{
		"goforj.dev/storage/driver/dropboxstorage",
		"goforj.dev/storage/driver/ftpstorage",
		"goforj.dev/storage/driver/gcsstorage",
		"goforj.dev/storage/driver/localstorage",
		"goforj.dev/storage/driver/memorystorage",
		"goforj.dev/storage/driver/rclonestorage",
		"goforj.dev/storage/driver/redisstorage",
		"goforj.dev/storage/driver/s3storage",
		"goforj.dev/storage/driver/sftpstorage",
	}
	environment := map[string]string{
		"STORAGE_DRIVER":                        "local",
		"STORAGE_ROOT":                          "storage/app/private",
		"STORAGE_MEMORY_DRIVER":                 "memory",
		"STORAGE_REDIS_DRIVER":                  "redis",
		"STORAGE_REDIS_ADDR":                    "127.0.0.1:6379",
		"STORAGE_REDIS_PASSWORD":                "secret",
		"STORAGE_REDIS_DB":                      "2",
		"STORAGE_FTP_DRIVER":                    "ftp",
		"STORAGE_FTP_HOST":                      "127.0.0.1",
		"STORAGE_FTP_PORT":                      "21",
		"STORAGE_FTP_USER":                      "test",
		"STORAGE_FTP_PASSWORD":                  "secret",
		"STORAGE_FTP_TLS":                       "true",
		"STORAGE_FTP_INSECURE_SKIP_VERIFY":      "true",
		"STORAGE_SFTP_DRIVER":                   "sftp",
		"STORAGE_SFTP_HOST":                     "127.0.0.1",
		"STORAGE_SFTP_PORT":                     "22",
		"STORAGE_SFTP_USER":                     "root",
		"STORAGE_SFTP_PASSWORD":                 "secret",
		"STORAGE_SFTP_KEY_PATH":                 "/tmp/id_rsa",
		"STORAGE_SFTP_KNOWN_HOSTS_PATH":         "/tmp/known_hosts",
		"STORAGE_SFTP_INSECURE_IGNORE_HOST_KEY": "true",
		"STORAGE_S3_DRIVER":                     "s3",
		"STORAGE_S3_BUCKET":                     "app-bucket",
		"STORAGE_S3_ENDPOINT":                   "http://127.0.0.1:9000",
		"STORAGE_S3_REGION":                     "us-east-1",
		"STORAGE_S3_ACCESS_KEY_ID":              "access",
		"STORAGE_S3_SECRET_ACCESS_KEY":          "secret",
		"STORAGE_S3_USE_PATH_STYLE":             "true",
		"STORAGE_S3_UNSIGNED_PAYLOAD":           "true",
		"STORAGE_GCS_DRIVER":                    "gcs",
		"STORAGE_GCS_BUCKET":                    "gcs-bucket",
		"STORAGE_GCS_CREDENTIALS_JSON":          `{"type":"service_account"}`,
		"STORAGE_GCS_ENDPOINT":                  "http://127.0.0.1:4443",
		"STORAGE_DROPBOX_DRIVER":                "dropbox",
		"STORAGE_DROPBOX_TOKEN":                 "token",
		"STORAGE_DROPBOX_PREFIX":                "uploads",
		"STORAGE_RCLONE_DRIVER":                 "rclone",
		"STORAGE_RCLONE_REMOTE":                 "remote:",
		"STORAGE_RCLONE_RCLONE_CONFIG_PATH":     "/tmp/rclone.conf",
		"STORAGE_RCLONE_RCLONE_CONFIG_DATA":     "[remote]",
	}

	root := mustTempGeneratedModuleRoot(t, ".tmp-storage-driver-matrix-*", filepath.Join("internal", "resources", "storages"))
	writeFixtureGoMod(t, root, fixtureModuleSpec(
		"example.com/storagedrivermatrix",
		[]string{
			"goforj.dev/env/v2",
			"goforj.dev/storage",
			"goforj.dev/storage/storagecore",
			"goforj.dev/str/v3",
		},
		driverModules,
		nil,
	))
	written, err := generateStorageFiles(fixtureGenerationInput(root, environment))
	if err != nil {
		t.Fatalf("GenerateStorageFiles returned error: %v", err)
	}
	if written == 0 {
		t.Fatal("expected generated storage files to be written")
	}

	configGenPath := filepath.Join(root, "internal", "resources", "storages", "manager_gen.go")
	configGen, err := os.ReadFile(configGenPath)
	if err != nil {
		t.Fatalf("read manager_gen.go: %v", err)
	}
	for _, importPath := range []string{
		`"goforj.dev/storage/driver/localstorage"`,
		`"goforj.dev/storage/driver/memorystorage"`,
		`"goforj.dev/storage/driver/redisstorage"`,
		`"goforj.dev/storage/driver/ftpstorage"`,
		`"goforj.dev/storage/driver/sftpstorage"`,
		`"goforj.dev/storage/driver/s3storage"`,
		`"goforj.dev/storage/driver/gcsstorage"`,
		`"goforj.dev/storage/driver/dropboxstorage"`,
		`"goforj.dev/storage/driver/rclonestorage"`,
	} {
		if !strings.Contains(string(configGen), importPath) {
			t.Fatalf("expected manager_gen.go to import %s", importPath)
		}
	}

	runFixtureGoModTidy(t, root, nil)
	assertFixtureGoModPins(t, root, driverModules...)
	runFixtureGoTest(t, root, "./internal/resources/storages", "TestDoesNotExist", nil)
}

// repoRoot centralizes repo root behavior so callers follow the same contract.
func repoRoot(t *testing.T) string {
	t.Helper()
	_, currentFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("unable to resolve test file path")
	}
	return filepath.Join(filepath.Dir(currentFile), "..", "..")
}

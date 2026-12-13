package generate

import (
	"bytes"
	"fmt"
	"go/format"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"text/template"

	"goforj.dev/str/v3"
)

// storageAccessorTemplateData carries the named disk methods emitted for one project snapshot.
type storageAccessorTemplateData struct {
	Names []storageAccessorName
}

// storageAccessorName binds an environment disk name to its generated Go method.
type storageAccessorName struct {
	Method string
	Disk   string
}

// storageConfigTemplateData keeps compiled backends and named disks aligned while rendering the manager.
type storageConfigTemplateData struct {
	CompiledDrivers []string
	Drivers         []storageDriverSpec
	Names           []storageAccessorName
}

// storageDriverSpec captures the import and configuration metadata needed to emit one storage backend branch.
type storageDriverSpec struct {
	ConstName  string
	ImportPath string
	ConfigType string
	Setup      []string
	Fields     []storageConfigField
}

// storageConfigField binds a backend configuration field to its generated value expression.
type storageConfigField struct {
	Name  string
	Value string
}

var storageDriverSpecs = map[string]storageDriverSpec{
	"dropbox": {
		ConstName:  "driverDropbox",
		ImportPath: "goforj.dev/storage/driver/dropboxstorage",
		ConfigType: "dropboxstorage.Config",
		Fields: []storageConfigField{
			{Name: "Token", Value: `scope.Get("TOKEN", "")`},
			{Name: "Prefix", Value: `scope.Get("PREFIX", "")`},
		},
	},
	"ftp": {
		ConstName:  "driverFTP",
		ImportPath: "goforj.dev/storage/driver/ftpstorage",
		ConfigType: "ftpstorage.Config",
		Fields: []storageConfigField{
			{Name: "Host", Value: `scope.Get("HOST", "")`},
			{Name: "Port", Value: `env.Get(scope.Key("PORT"), 21)`},
			{Name: "User", Value: `scope.Get("USER", "")`},
			{Name: "Password", Value: `scope.Get("PASSWORD", "")`},
			{Name: "TLS", Value: `env.Get(scope.Key("TLS"), false)`},
			{Name: "InsecureSkipVerify", Value: `env.Get(scope.Key("INSECURE_SKIP_VERIFY"), false)`},
			{Name: "Prefix", Value: `scope.Get("PREFIX", "")`},
		},
	},
	"gcs": {
		ConstName:  "driverGCS",
		ImportPath: "goforj.dev/storage/driver/gcsstorage",
		ConfigType: "gcsstorage.Config",
		Fields: []storageConfigField{
			{Name: "Bucket", Value: `scope.Get("BUCKET", "")`},
			{Name: "CredentialsJSON", Value: `scope.Get("CREDENTIALS_JSON", "")`},
			{Name: "Endpoint", Value: `scope.Get("ENDPOINT", "")`},
			{Name: "Prefix", Value: `scope.Get("PREFIX", "")`},
		},
	},
	"local": {
		ConstName:  "driverLocal",
		ImportPath: "goforj.dev/storage/driver/localstorage",
		ConfigType: "localstorage.Config",
		Setup: []string{
			`root := scope.Get("ROOT", localRoot)`,
			`if err := os.MkdirAll(root, 0o755); err != nil {`,
			`	return nil, err`,
			`}`,
		},
		Fields: []storageConfigField{
			{Name: "Root", Value: `root`},
			{Name: "Prefix", Value: `scope.Get("PREFIX", "")`},
		},
	},
	"memory": {
		ConstName:  "driverMemory",
		ImportPath: "goforj.dev/storage/driver/memorystorage",
		ConfigType: "memorystorage.Config",
		Fields: []storageConfigField{
			{Name: "Prefix", Value: `scope.Get("PREFIX", "")`},
		},
	},
	"rclone": {
		ConstName:  "driverRclone",
		ImportPath: "goforj.dev/storage/driver/rclonestorage",
		ConfigType: "rclonestorage.Config",
		Fields: []storageConfigField{
			{Name: "Remote", Value: `scope.Get("REMOTE", "")`},
			{Name: "Prefix", Value: `scope.Get("PREFIX", "")`},
			{Name: "RcloneConfigPath", Value: `scope.Get("RCLONE_CONFIG_PATH", "")`},
			{Name: "RcloneConfigData", Value: `scope.Get("RCLONE_CONFIG_DATA", "")`},
		},
	},
	"redis": {
		ConstName:  "driverRedis",
		ImportPath: "goforj.dev/storage/driver/redisstorage",
		ConfigType: "redisstorage.Config",
		Setup: []string{
			`addr := str.Of(scope.Get("ADDR", "")).TrimSpace().String()`,
			`if addr == "" {`,
			`	addr = fmt.Sprintf("%s:%s", env.Get("REDIS_HOST", "redis"), env.Get("REDIS_PORT", "6379"))`,
			`}`,
		},
		Fields: []storageConfigField{
			{Name: "Addr", Value: "addr"},
			{Name: "Username", Value: `scope.Get("USERNAME", "")`},
			{Name: "Password", Value: `scope.Get("PASSWORD", env.Get("REDIS_PASSWORD", ""))`},
			{Name: "DB", Value: `env.Get(scope.Key("DB"), 0)`},
			{Name: "Prefix", Value: `scope.Get("PREFIX", "")`},
		},
	},
	"s3": {
		ConstName:  "driverS3",
		ImportPath: "goforj.dev/storage/driver/s3storage",
		ConfigType: "s3storage.Config",
		Fields: []storageConfigField{
			{Name: "Bucket", Value: `scope.Get("BUCKET", "")`},
			{Name: "Endpoint", Value: `scope.Get("ENDPOINT", "")`},
			{Name: "Region", Value: `scope.Get("REGION", "us-east-1")`},
			{Name: "AccessKeyID", Value: `scope.Get("ACCESS_KEY_ID", "")`},
			{Name: "SecretAccessKey", Value: `scope.Get("SECRET_ACCESS_KEY", "")`},
			{Name: "UsePathStyle", Value: `env.Get(scope.Key("USE_PATH_STYLE"), false)`},
			{Name: "UnsignedPayload", Value: `env.Get(scope.Key("UNSIGNED_PAYLOAD"), false)`},
			{Name: "Prefix", Value: `scope.Get("PREFIX", "")`},
		},
	},
	"sftp": {
		ConstName:  "driverSFTP",
		ImportPath: "goforj.dev/storage/driver/sftpstorage",
		ConfigType: "sftpstorage.Config",
		Fields: []storageConfigField{
			{Name: "Host", Value: `scope.Get("HOST", "")`},
			{Name: "Port", Value: `env.Get(scope.Key("PORT"), 22)`},
			{Name: "User", Value: `scope.Get("USER", "root")`},
			{Name: "Password", Value: `scope.Get("PASSWORD", "")`},
			{Name: "KeyPath", Value: `scope.Get("KEY_PATH", "")`},
			{Name: "KnownHostsPath", Value: `scope.Get("KNOWN_HOSTS_PATH", "")`},
			{Name: "InsecureIgnoreHostKey", Value: `env.Get(scope.Key("INSECURE_IGNORE_HOST_KEY"), false)`},
			{Name: "Prefix", Value: `scope.Get("PREFIX", "")`},
		},
	},
}

var storageRootKeys = []string{
	"DRIVER",
	"ROOT",
	"PREFIX",
	"ADDR",
	"USERNAME",
	"PASSWORD",
	"DB",
	"HOST",
	"PORT",
	"USER",
	"TLS",
	"INSECURE_SKIP_VERIFY",
	"KEY_PATH",
	"KNOWN_HOSTS_PATH",
	"INSECURE_IGNORE_HOST_KEY",
	"BUCKET",
	"ENDPOINT",
	"REGION",
	"ACCESS_KEY_ID",
	"SECRET_ACCESS_KEY",
	"USE_PATH_STYLE",
	"UNSIGNED_PAYLOAD",
	"CREDENTIALS_JSON",
	"TOKEN",
	"REMOTE",
	"RCLONE_CONFIG_PATH",
	"RCLONE_CONFIG_DATA",
}

var storageCommonKeys = makeSet(
	"DRIVER",
	"PREFIX",
)

var storageDriverKeys = map[string]map[string]struct{}{
	"local":   makeSet("ROOT"),
	"memory":  makeSet(),
	"redis":   makeSet("ADDR", "USERNAME", "PASSWORD", "DB"),
	"ftp":     makeSet("HOST", "PORT", "USER", "PASSWORD", "TLS", "INSECURE_SKIP_VERIFY"),
	"sftp":    makeSet("HOST", "PORT", "USER", "PASSWORD", "KEY_PATH", "KNOWN_HOSTS_PATH", "INSECURE_IGNORE_HOST_KEY"),
	"s3":      makeSet("BUCKET", "ENDPOINT", "REGION", "ACCESS_KEY_ID", "SECRET_ACCESS_KEY", "USE_PATH_STYLE", "UNSIGNED_PAYLOAD"),
	"gcs":     makeSet("BUCKET", "CREDENTIALS_JSON", "ENDPOINT"),
	"dropbox": makeSet("TOKEN"),
	"rclone":  makeSet("REMOTE", "RCLONE_CONFIG_PATH", "RCLONE_CONFIG_DATA"),
}

// storageLocalDrivers excludes memory because its optional driver module is not in the generated dependency baseline.
var storageLocalDrivers = []string{"local"}

// GenerateStorageFiles writes disk accessors whose selectable backends are fixed by the generation snapshot.
func GenerateStorageFiles(projectDir string) (int, error) {
	return generateFromAmbient(projectDir, generateStorageFiles)
}

// generateStorageFiles uses one captured environment for validation, rendering, and named-resource discovery.
func generateStorageFiles(input generationInput) (int, error) {
	if err := validatePrimitiveEnv(input, primitiveEnvContract{
		Prefix:        "STORAGE",
		DefaultDriver: "local",
		LocalDrivers:  storageLocalDrivers,
		RootKeys:      storageRootKeys,
		CommonKeys:    storageCommonKeys,
		DriverKeys:    storageDriverKeys,
		ChildNames: func(environment generationEnvironment) []string {
			return exactScopedChildNames(environment, "STORAGE", storageRootKeys)
		},
		AllowInactiveRootKeys: true,
		EagerNamedResources:   true,
	}); err != nil {
		return 0, err
	}
	manager, err := renderStorageConfig(input)
	if err != nil {
		return 0, err
	}
	formattedManager, err := format.Source(manager)
	if err != nil {
		return 0, fmt.Errorf("failed to format generated storage manager: %w", err)
	}
	accessors, err := renderStorageAccessors(discoverStorageDiskNames(input))
	if err != nil {
		return 0, err
	}
	formattedAccessors, err := format.Source(accessors)
	if err != nil {
		return 0, fmt.Errorf("failed to format generated storage accessors: %w", err)
	}
	written := 0
	changed, err := writeGeneratedSource(filepath.Join(input.projectDir, StorageManagerPath), formattedManager)
	if err != nil {
		return written, err
	}
	if changed {
		written++
	}
	changed, err = writeGeneratedSource(filepath.Join(input.projectDir, StorageAccessorsPath), formattedAccessors)
	if err != nil {
		return written, err
	}
	if changed {
		written++
	}
	for _, name := range storageLegacyGeneratedFiles {
		changed, err = removeGeneratedFileIfExists(filepath.Join(input.projectDir, filepath.Dir(StorageManagerPath), name))
		if err != nil {
			return written, err
		}
		if changed {
			written++
		}
	}
	return written, nil
}

// discoverStorageDiskNames normalizes App and resource-first scopes into generated accessor names.
func discoverStorageDiskNames(input generationInput) []string {
	names := discoverStorageChildren(input)
	for i := range names {
		names[i] = str.Of(names[i]).TrimSpace().ToLower().String()
	}
	return names
}

// discoverStorageChildren includes disks declared only through a configured App overlay.
func discoverStorageChildren(input generationInput) []string {
	return discoverPrimitiveChildNames(input, "STORAGE", storageRootKeys)
}

// exactScopedChildNames finds names only when their trailing key matches a complete resource key.
func exactScopedChildNames(environment generationEnvironment, prefix string, rootKeys []string) []string {
	prefix = str.Of(prefix).ToUpper().TrimSpace().String()
	if prefix == "" {
		return nil
	}

	rootKeyParts := make(map[string][]string, len(rootKeys))
	orderedRootKeys := make([]string, 0, len(rootKeys))
	for _, key := range rootKeys {
		normalized := str.Of(key).ToUpper().TrimSpace().String()
		if normalized == "" {
			continue
		}
		rootKeyParts[normalized] = strings.Split(normalized, "_")
		orderedRootKeys = append(orderedRootKeys, normalized)
	}
	sort.SliceStable(orderedRootKeys, func(left, right int) bool {
		return len(rootKeyParts[orderedRootKeys[left]]) > len(rootKeyParts[orderedRootKeys[right]])
	})

	seen := map[string]struct{}{}
	names := make([]string, 0)
	envPrefix := prefix + "_"

	for _, entry := range environment.Entries() {
		key := entry.key
		if !strings.HasPrefix(key, envPrefix) {
			continue
		}
		suffix := strings.TrimPrefix(key, envPrefix)
		if suffix == "" {
			continue
		}
		if _, root := rootKeyParts[strings.ToUpper(suffix)]; root {
			continue
		}
		parts := strings.Split(strings.ToUpper(suffix), "_")
		for _, root := range orderedRootKeys {
			rootParts := rootKeyParts[root]
			if len(parts) <= len(rootParts) || !slices.Equal(parts[len(parts)-len(rootParts):], rootParts) {
				continue
			}
			child := strings.Join(parts[:len(parts)-len(rootParts)], "_")
			if child == "" {
				continue
			}
			if _, exists := seen[child]; !exists {
				seen[child] = struct{}{}
				names = append(names, child)
			}
			// The longest matching key owns the assignment even when another setting already declared its child.
			break
		}
	}

	sort.Strings(names)
	return names
}

// renderStorageAccessors keeps generated methods aligned with the named disks discovered for this build.
func renderStorageAccessors(names []string) ([]byte, error) {
	data := storageAccessorTemplateData{
		Names: make([]storageAccessorName, 0, len(names)),
	}
	for _, name := range names {
		data.Names = append(data.Names, storageAccessorName{
			Method: str.Of(name).Pascal().String(),
			Disk:   name,
		})
	}
	var b bytes.Buffer
	tmpl, err := template.New("storage-accessors").Parse(storageAccessorsSourceTemplate)
	if err != nil {
		return nil, err
	}
	if err := tmpl.Execute(&b, data); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// renderStorageConfig keeps local backends in every generated build.
func renderStorageConfig(input generationInput) ([]byte, error) {
	input = legacyResourceGenerationInput(input, "STORAGE")
	names := discoverStorageDiskNames(input)
	driverSet := map[string]struct{}{}
	defaultDriver := effectivePrimitiveDriver(input.environment.Get("STORAGE_DRIVER", "local"), "local")
	driverSet[defaultDriver] = struct{}{}
	for _, child := range discoverStorageChildren(input) {
		driver := effectivePrimitiveDriver(input.environment.Get("STORAGE_"+child+"_DRIVER", ""), "local")
		driverSet[driver] = struct{}{}
	}
	for _, appPrefix := range generationAppEnvPrefixesForResource(input, "STORAGE") {
		resourcePrefix := appPrefix + "_STORAGE"
		for _, child := range exactScopedChildNames(input.environment, resourcePrefix, storageRootKeys) {
			driver := effectiveAppPrimitiveChildDriver(input.environment, appPrimitiveDriverScope{
				resourcePrefix: resourcePrefix,
				contract: primitiveEnvContract{
					Prefix:        "STORAGE",
					DefaultDriver: "local",
				},
				rootDriver:    defaultDriver,
				appRootDriver: defaultDriver,
			}, child)
			driverSet[driver] = struct{}{}
		}
	}
	for _, active := range appPrefixedActiveDrivers(input, "STORAGE", "local", false) {
		driverSet[active.driver] = struct{}{}
	}
	drivers, err := supportedDrivers(input.environment, "STORAGE", storageDriverKeys, sortStrings(driverSet), storageLocalDrivers)
	if err != nil {
		return nil, err
	}
	data := storageConfigTemplateData{
		CompiledDrivers: drivers,
		Drivers:         make([]storageDriverSpec, 0, len(drivers)),
		Names:           make([]storageAccessorName, 0, len(names)),
	}
	for _, name := range names {
		data.Names = append(data.Names, storageAccessorName{
			Method: str.Of(name).Pascal().String(),
			Disk:   name,
		})
	}
	for _, driver := range drivers {
		if spec, ok := storageDriverSpecs[driver]; ok {
			data.Drivers = append(data.Drivers, spec)
		}
	}
	var b bytes.Buffer
	tmpl, err := template.New("storage-config").Parse(storageConfigSourceTemplate)
	if err != nil {
		return nil, err
	}
	if err := tmpl.Execute(&b, data); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// writeGeneratedSource avoids rewriting unchanged artifacts so generation remains idempotent for callers and tooling.
func writeGeneratedSource(path string, content []byte) (bool, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return false, err
	}
	existing, err := os.ReadFile(path)
	if err == nil && bytes.Equal(existing, content) {
		return false, nil
	}
	if err != nil && !os.IsNotExist(err) {
		return false, err
	}
	if err := os.WriteFile(path, content, 0o644); err != nil {
		return false, err
	}
	return true, nil
}

const storageAccessorsSourceTemplate = `// Code generated by forj generate --storage. DO NOT EDIT.
// Run: forj generate --storage
//
// These storage manager accessors are derived from the current .env file
// and environment variables available when generation ran.
// Named accessors are generated from STORAGE_<NAME>_<KEY> environment variables.
package storages

import "goforj.dev/storage"

// Default returns the default storage disk instance derived from STORAGE_* configuration.
func (m *Manager) Default() storage.Storage {
	return m.defaultDisk
}

{{ range .Names }}
// {{ .Method }} returns the "{{ .Disk }}" storage disk.
func (m *Manager) {{ .Method }}() storage.Storage {
	return m.{{ .Disk }}
}
{{ end }}

// Instances returns the generated storage disk instances derived from STORAGE_* configuration.
func (m *Manager) Instances() []Instance {
	instances := []Instance{
		{Name: "default", Driver: m.defaultDriver, Disk: m.defaultDisk, IsDefault: true},
	}
{{- range .Names }}
	if m.{{ .Disk }} != nil {
		instances = append(instances, Instance{Name: "{{ .Disk }}", Driver: m.{{ .Disk }}Driver, Disk: m.{{ .Disk }}})
	}
{{- end }}
	return instances
}`

const storageConfigSourceTemplate = `// Code generated by forj generate --storage. DO NOT EDIT.
// Run: forj generate --storage
package storages

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"time"

	"goforj.dev/env/v3"
	"goforj.dev/project/resource"
	"goforj.dev/storage"
{{- range .Drivers }}
	"{{ .ImportPath }}"
{{- end }}
	"goforj.dev/storage/storagecore"
	"goforj.dev/str/v3"
)

const defaultDiskName storage.DiskName = "default"

const (
	driverDropbox = "dropbox"
	driverFTP     = "ftp"
	driverGCS     = "gcs"
	driverLocal   = "local"
	driverMemory  = "memory"
	driverRclone  = "rclone"
	driverRedis   = "redis"
	driverS3      = "s3"
	driverSFTP    = "sftp"
)

var compiledStorageDrivers = []string{
{{- range .CompiledDrivers }}
	"{{ . }}",
{{- end }}
}

var storageRootKeys = []string{
	"DRIVER",
	"ROOT",
	"PREFIX",
	"ADDR",
	"USERNAME",
	"PASSWORD",
	"DB",
	"HOST",
	"PORT",
	"USER",
	"TLS",
	"INSECURE_SKIP_VERIFY",
	"KEY_PATH",
	"KNOWN_HOSTS_PATH",
	"INSECURE_IGNORE_HOST_KEY",
	"BUCKET",
	"ENDPOINT",
	"REGION",
	"ACCESS_KEY_ID",
	"SECRET_ACCESS_KEY",
	"USE_PATH_STYLE",
	"UNSIGNED_PAYLOAD",
	"CREDENTIALS_JSON",
	"TOKEN",
	"REMOTE",
	"RCLONE_CONFIG_PATH",
	"RCLONE_CONFIG_DATA",
}

// NewIsolatedManager confines every disk to a separate directory under the test root.
func NewIsolatedManager(ctx context.Context, root string) (*Manager, error) {
	manager := &Manager{defaultDriver: driverLocal}
	open := func(name string) (storage.Storage, error) {
		dir := filepath.Join(root, name)
		if err := os.MkdirAll(dir, 0700); err != nil {
			return nil, err
		}
		disk, err := storage.Build(ctx, localstorage.Config{Root: dir})
		if err != nil {
			return nil, err
		}
		manager.ownedDisks = append(manager.ownedDisks, ownedStorageDisk{name: name, disk: disk})
		return disk, nil
	}
	var err error
	manager.defaultDisk, err = open("default")
	if err != nil {
		return nil, err
	}
{{- range .Names }}
	manager.{{ .Disk }}, err = open("{{ .Disk }}")
	if err != nil {
		return nil, errors.Join(err, manager.Close())
	}
	manager.{{ .Disk }}Driver = driverLocal
{{- end }}
	return manager, nil
}

// Manager owns the storage disks generated from the project's build contract.
type Manager struct {
	defaultDisk storage.Storage
	observer Observer
	defaultDriver string
	warnings []OptionalDiskWarning
	ownedDisks []ownedStorageDisk
	closeOnce sync.Once
	closeErr error
{{- range .Names }}
	{{ .Disk }} storage.Storage
	{{ .Disk }}Driver string
{{- end }}
}

// ownedStorageDisk retains the construction name needed for deterministic cleanup diagnostics.
type ownedStorageDisk struct {
	name string
	disk storage.Storage
}

// storageCloserIdentity distinguishes shared pointer-backed closers without assuming every implementation is comparable.
type storageCloserIdentity struct {
	typeName string
	pointer  uintptr
}

// Instance gives tooling a uniform view of each initialized storage disk.
type Instance = resource.Disk[storage.Storage]

// ReadinessCheck pairs a stable disk name with its health probe.
type ReadinessCheck struct {
	Name  string
	Check func(context.Context) error
}

// OptionalDiskWarning retains startup diagnostics when a non-default disk is unavailable.
type OptionalDiskWarning struct {
	Name   string
	Driver string
	Error  string
}

// Observer decouples generated storage instrumentation from its metrics and tracing consumers.
type Observer interface {
	// OnStorageOp gives generated storage wrappers one stable hook for operation telemetry.
	OnStorageOp(ctx context.Context, event StorageOpEvent)
}

// StorageOpEvent provides bounded operation details without exposing driver-specific instrumentation.
type StorageOpEvent struct {
	Operation string
	Disk      string
	Path      string
	Driver    string
	Err       error
	Duration  time.Duration
}

// ObserverFunc lets a callback participate in the generated storage observer contract.
type ObserverFunc func(ctx context.Context, event StorageOpEvent)

// OnStorageOp adapts a callback so generated managers can compose it with interface-based observers.
func (f ObserverFunc) OnStorageOp(ctx context.Context, event StorageOpEvent) {
	if f == nil {
		return
	}
	f(ctx, event)
}

// observerChain retains multiple storage observers without exposing composition to callers.
type observerChain []Observer

// OnStorageOp preserves registration order when a storage operation is fanned out to multiple observers.
func (c observerChain) OnStorageOp(ctx context.Context, event StorageOpEvent) {
	for _, observer := range c {
		if observer == nil {
			continue
		}
		observer.OnStorageOp(ctx, event)
	}
}

// bindStorageObserver prepares disk-specific observers when an observer supports it.
func bindStorageObserver(disk, driver string, observer Observer) Observer {
	switch observer := observer.(type) {
	case interface {
		Observer
		BindStorageObserver(string, string) Observer
	}:
		if bound := observer.BindStorageObserver(disk, driver); bound != nil {
			return bound
		}
		return observer
	case observerChain:
		bound := make(observerChain, 0, len(observer))
		for _, child := range observer {
			if child != nil {
				bound = append(bound, bindStorageObserver(disk, driver, child))
			}
		}
		return bound
	default:
		return observer
	}
}

// NewManager builds storage disks from the environment contract captured by this generated artifact.
func NewManager() (*Manager, error) {
	return newManagerFromEnv()
}

// Close releases every initialized disk once in reverse construction order.
func (m *Manager) Close() error {
	m.closeOnce.Do(func() {
		m.closeErr = closeOwnedStorageDisks(m.ownedDisks)
	})
	return m.closeErr
}

// WithObserver adds observability without replacing observers already attached by framework wiring.
func (m *Manager) WithObserver(observer Observer) *Manager {
	if observer == nil {
		return m
	}
	if m.observer == nil {
		m.observer = observer
	} else {
		switch existing := m.observer.(type) {
		case observerChain:
			m.observer = append(existing, observer)
		default:
			m.observer = observerChain{existing, observer}
		}
	}
	combined := m.observer
	m.defaultDisk = wrapObservedStorage(m.defaultDisk, "default", m.defaultDriver, combined)
{{- range .Names }}
	if m.{{ .Disk }} != nil {
		m.{{ .Disk }} = wrapObservedStorage(m.{{ .Disk }}, "{{ .Disk }}", m.{{ .Disk }}Driver, combined)
	}
{{- end }}
	return m
}

// Warnings preserves diagnostics for optional disks whose unavailable infrastructure did not prevent startup.
func (m *Manager) Warnings() []OptionalDiskWarning {
	if len(m.warnings) == 0 {
		return nil
	}
	out := make([]OptionalDiskWarning, len(m.warnings))
	copy(out, m.warnings)
	return out
}

// ReadinessChecks exposes one probe per initialized disk so health excludes optional disks skipped at startup.
func (m *Manager) ReadinessChecks() []ReadinessCheck {
	checks := []ReadinessCheck{
		{
			Name: "storage_default",
			Check: func(ctx context.Context) error {
				return storageReadinessCheck(ctx, m.defaultDisk)
			},
		},
	}
{{- range .Names }}
	if m.{{ .Disk }} != nil {
		checks = append(checks, ReadinessCheck{
			Name: "storage_{{ .Disk }}",
			Check: func(ctx context.Context) error {
				return storageReadinessCheck(ctx, m.{{ .Disk }})
			},
		})
	}
{{- end }}
	return checks
}

// LoadConfigFromEnv materializes the generated disk contract for callers that build storage independently.
func LoadConfigFromEnv() (storage.Config, error) {
	storageScope := env.WithPrefix("STORAGE")
	disks, err := loadDisksFromEnv(storageScope)
	if err != nil {
		return storage.Config{}, err
	}
	return storage.Config{
		Default: defaultDiskName,
		Disks:   disks,
	}, nil
}

// loadDisksFromEnv keeps default and named disk parsing under one validation boundary.
func loadDisksFromEnv(storageScope env.Scope) (map[storage.DiskName]storage.DriverConfig, error) {
	disks := map[storage.DiskName]storage.DriverConfig{}

	defaultCfg, err := buildDiskConfig(defaultDiskName, storageScope)
	if err != nil {
		return nil, err
	}
	disks[defaultDiskName] = defaultCfg

	for _, child := range storageScope.ChildNames(storageRootKeys) {
		name := storage.DiskName(str.Of(child).TrimSpace().ToLower().String())
		cfg, err := buildDiskConfig(name, storageScope.Child(child))
		if err != nil {
			return nil, err
		}
		disks[name] = cfg
	}

	return disks, nil
}
// newManagerFromEnv eagerly initializes the default disk while allowing generated optional disks to degrade visibly.
func newManagerFromEnv() (*Manager, error) {
	return newManagerFromEnvWithBuilder(storage.Build)
}

// newManagerFromEnvWithBuilder keeps partial-construction cleanup testable without replacing the production builder.
func newManagerFromEnvWithBuilder(build func(context.Context, storage.DriverConfig) (storage.Storage, error)) (*Manager, error) {
	storageScope := env.WithPrefix("STORAGE")
	defaultCfg, err := buildDiskConfig(defaultDiskName, storageScope)
	if err != nil {
		return nil, err
	}
	defaultDisk, err := build(context.Background(), defaultCfg)
	if err != nil {
		return nil, fmt.Errorf("storage: initialize disk %q: %w", defaultDiskName, err)
	}
	manager := &Manager{
		defaultDisk: defaultDisk,
		defaultDriver: storageDriverNameFromScope(storageScope),
		ownedDisks: []ownedStorageDisk{
			{name: string(defaultDiskName), disk: defaultDisk},
		},
	}
{{- range .Names }}
	disk{{ .Method }}, warning{{ .Method }}, err := optionalDiskFromScope(storageScope, storage.DiskName("{{ .Disk }}"), build)
	if err != nil {
		return nil, joinStorageInitializationCleanup(err, manager.Close())
	}
	manager.{{ .Disk }} = disk{{ .Method }}
	if disk{{ .Method }} != nil {
		manager.{{ .Disk }}Driver = storageDriverNameFromScope(storageScope.Child(str.Of("{{ .Disk }}").Snake().ToUpper().String()))
		manager.ownedDisks = append(manager.ownedDisks, ownedStorageDisk{name: "{{ .Disk }}", disk: disk{{ .Method }}})
	} else if warning{{ .Method }} != nil {
		manager.warnings = append(manager.warnings, *warning{{ .Method }})
	}
{{- end }}
	return manager, nil
}

// optionalDiskFromScope keeps expected infrastructure outages nonfatal for non-default disks while retaining diagnostics.
func optionalDiskFromScope(storageScope env.Scope, name storage.DiskName, build func(context.Context, storage.DriverConfig) (storage.Storage, error)) (storage.Storage, *OptionalDiskWarning, error) {
	childScope := storageScope.Child(str.Of(string(name)).Snake().ToUpper().String())
	cfg, err := buildDiskConfig(name, childScope)
	if err != nil {
		return nil, nil, err
	}
	disk, err := build(context.Background(), cfg)
	if err == nil {
		return disk, nil, nil
	}
	if isOptionalStorageDiskError(err) {
		driver := storageDriverNameFromScope(childScope)
		return nil, &OptionalDiskWarning{
			Name:   string(name),
			Driver: driver,
			Error:  err.Error(),
		}, nil
	}
	return nil, nil, err
}

// joinStorageInitializationCleanup retains both the construction failure and any cleanup failures it triggered.
func joinStorageInitializationCleanup(initializationErr error, cleanupErr error) error {
	if cleanupErr == nil {
		return initializationErr
	}
	return errors.Join(initializationErr, cleanupErr)
}

// closeOwnedStorageDisks closes unique resource handles in reverse construction order and retains every failure.
func closeOwnedStorageDisks(disks []ownedStorageDisk) error {
	seen := map[storageCloserIdentity]struct{}{}
	var closeErrs []error
	for i := len(disks) - 1; i >= 0; i-- {
		closer := disks[i].disk
		if identity, identifiable := storageCloseIdentity(closer); identifiable {
			if _, duplicate := seen[identity]; duplicate {
				continue
			}
			seen[identity] = struct{}{}
		}
		if err := closer.Close(); err != nil {
			closeErrs = append(closeErrs, fmt.Errorf("storage: close disk %q: %w", disks[i].name, err))
		}
	}
	return errors.Join(closeErrs...)
}

// storageCloseIdentity returns stable identity only for pointer-backed closers that can represent a shared resource.
func storageCloseIdentity(closer storage.Storage) (storageCloserIdentity, bool) {
	value := reflect.ValueOf(closer)
	if !value.IsValid() || value.Kind() != reflect.Pointer || value.IsNil() {
		return storageCloserIdentity{}, false
	}
	return storageCloserIdentity{typeName: value.Type().String(), pointer: value.Pointer()}, true
}

// isOptionalStorageDiskError limits startup leniency to missing or unreachable optional backends.
func isOptionalStorageDiskError(err error) bool {
	if err == nil {
		return false
	}
	if strings.HasPrefix(err.Error(), "storage: disk \"") && strings.HasSuffix(err.Error(), "\" not found") {
		return true
	}
	return strings.Contains(err.Error(), "connect: connection refused") ||
		strings.Contains(err.Error(), "no such host") ||
		strings.Contains(err.Error(), "i/o timeout") ||
		strings.Contains(err.Error(), "network is unreachable")
}

// storageDriverNameFromScope normalizes driver labels shared by diagnostics and operation observers.
func storageDriverNameFromScope(scope env.Scope) string {
	driver := str.Of(scope.Get("DRIVER", driverLocal)).TrimSpace().ToLower().String()
	if driver == "" {
		return driverLocal
	}
	return driver
}

// buildDiskConfig rejects backends outside the generated manifest before endpoint configuration is constructed.
// The local driver is always compiled; optional drivers come from STORAGE_SUPPORTED_DRIVERS,
// falling back to active root and named Storage scopes when that list is unset.
func buildDiskConfig(name storage.DiskName, scope env.Scope) (storage.DriverConfig, error) {
	driver := str.Of(scope.Get("DRIVER", driverLocal)).TrimSpace().ToLower().String()
	if driver == "" {
		driver = driverLocal
	}
	if !storageDriverCompiled(driver) {
		return nil, fmt.Errorf("storage: active driver %q is not built in; compiled choices: %s; run forj generate --storage after updating STORAGE_SUPPORTED_DRIVERS", driver, strings.Join(compiledStorageDrivers, ", "))
	}

	localRoot := filepath.Join("storage", "app", "private")
	if name != defaultDiskName {
		localRoot = filepath.Join("storage", "app", string(name))
	}

	switch driver {
{{- range .Drivers }}
	case {{ .ConstName }}:
{{- range .Setup }}
		{{ . }}
{{- end }}
		return {{ .ConfigType }}{
{{- range .Fields }}
			{{ .Name }}: {{ .Value }},
{{- end }}
		}, nil
{{- end }}
	default:
		return nil, fmt.Errorf("storage: unsupported driver %q", driver)
	}
}

// storageDriverCompiled reports whether driver is selectable in this generated artifact.
func storageDriverCompiled(driver string) bool {
	for _, compiled := range compiledStorageDrivers {
		if driver == compiled {
			return true
		}
	}
	return false
}

// storageReadinessCheck prefers explicit driver health contracts and falls back to a lightweight listing operation.
func storageReadinessCheck(ctx context.Context, disk storage.Storage) error {
	if ready, ok := any(disk).(interface{ Ready(context.Context) error }); ok {
		return ready.Ready(ctx)
	}
	if ready, ok := any(disk).(interface{ Ready() error }); ok {
		return ready.Ready()
	}
	_, err := disk.List(ctx, "")
	return err
}

// observedStorage decorates any storage driver with context-aware operation telemetry.
type observedStorage struct {
	inner    storage.Storage
	name     string
	driver   string
	observer Observer
	closeOnce sync.Once
	closeErr  error
}

// observedCursorStorage preserves provider pagination on drivers that support it.
type observedCursorStorage struct {
	*observedStorage
	cursor storage.CursorStorage
}

// observed returns the shared instrumentation when an observed disk is wrapped again.
func (s *observedStorage) observed() *observedStorage {
	return s
}

// ListCursorPage records one event for one provider page.
func (s *observedCursorStorage) ListCursorPage(ctx context.Context, p, cursor string, limit int) (storage.CursorPage, error) {
	start := time.Now()
	page, err := s.cursor.ListCursorPage(ctx, p, cursor, limit)
	s.observe(ctx, "list_cursor_page", p, start, err)
	return page, err
}

// wrapObservedStorage reuses an existing wrapper so adding observers does not stack duplicate instrumentation.
func wrapObservedStorage(inner storage.Storage, name string, driver string, observer Observer) storage.Storage {
	if observer == nil {
		return inner
	}
	observer = bindStorageObserver(name, driver, observer)
	if existing, ok := inner.(interface{ observed() *observedStorage }); ok {
		wrapped := existing.observed()
		wrapped.name = name
		wrapped.driver = driver
		wrapped.observer = observer
		return inner
	}
	wrapped := &observedStorage{
		inner:    inner,
		name:     name,
		driver:   driver,
		observer: observer,
	}
	if cursor, ok := inner.(storage.CursorStorage); ok {
		return &observedCursorStorage{observedStorage: wrapped, cursor: cursor}
	}
	return wrapped
}

// observe emits one uniform event after a delegated storage operation completes.
func (s *observedStorage) observe(ctx context.Context, op string, path string, start time.Time, err error) {
	s.observer.OnStorageOp(ctx, StorageOpEvent{
		Operation: op,
		Disk:      s.name,
		Path:      path,
		Driver:    s.driver,
		Err:       err,
		Duration:  time.Since(start),
	})
}

// Close releases the underlying driver once.
func (s *observedStorage) Close() error {
	s.closeOnce.Do(func() {
		s.closeErr = s.inner.Close()
	})
	return s.closeErr
}

// Get records read telemetry around the underlying driver without changing its behavior.
func (s *observedStorage) Get(ctx context.Context, p string) ([]byte, error) {
	start := time.Now()
	body, err := s.inner.Get(ctx, p)
	s.observe(ctx, "get", p, start, err)
	return body, err
}

// GetWithLimit records the bounded read and preserves driver-specific limit enforcement.
func (s *observedStorage) GetWithLimit(ctx context.Context, p string, limit int64) ([]byte, error) {
	start := time.Now()
	body, err := storage.GetWithLimit(ctx, s.inner, p, limit)
	s.observe(ctx, "get_with_limit", p, start, err)
	return body, err
}

// Put records write telemetry around the underlying driver without changing its behavior.
func (s *observedStorage) Put(ctx context.Context, p string, contents []byte) error {
	start := time.Now()
	err := s.inner.Put(ctx, p, contents)
	s.observe(ctx, "put", p, start, err)
	return err
}

// ReadStream forwards a logical stream and records errors from opening it.
func (s *observedStorage) ReadStream(ctx context.Context, p string) (io.ReadCloser, error) {
	start := time.Now()
	reader, err := storage.ReadStream(ctx, s.inner, p)
	s.observe(ctx, "read_stream", p, start, err)
	return reader, err
}

// WriteStream preserves the driver's write capability and records the transfer result.
func (s *observedStorage) WriteStream(ctx context.Context, p string, src io.Reader) error {
	start := time.Now()
	err := storage.WriteStream(ctx, s.inner, p, src)
	s.observe(ctx, "write_stream", p, start, err)
	return err
}

// MakeDir records directory-creation telemetry around the underlying driver.
func (s *observedStorage) MakeDir(ctx context.Context, p string) error {
	start := time.Now()
	err := s.inner.MakeDir(ctx, p)
	s.observe(ctx, "make_dir", p, start, err)
	return err
}

// Delete records deletion telemetry around the underlying driver without changing its behavior.
func (s *observedStorage) Delete(ctx context.Context, p string) error {
	start := time.Now()
	err := s.inner.Delete(ctx, p)
	s.observe(ctx, "delete", p, start, err)
	return err
}

// Stat records metadata-read telemetry around the underlying driver.
func (s *observedStorage) Stat(ctx context.Context, p string) (storage.Entry, error) {
	start := time.Now()
	entry, err := s.inner.Stat(ctx, p)
	s.observe(ctx, "stat", p, start, err)
	return entry, err
}

// Exists records existence-check telemetry around the underlying driver.
func (s *observedStorage) Exists(ctx context.Context, p string) (bool, error) {
	start := time.Now()
	exists, err := s.inner.Exists(ctx, p)
	s.observe(ctx, "exists", p, start, err)
	return exists, err
}

// List records directory-listing telemetry around the underlying driver.
func (s *observedStorage) List(ctx context.Context, p string) ([]storage.Entry, error) {
	start := time.Now()
	entries, err := s.inner.List(ctx, p)
	s.observe(ctx, "list", p, start, err)
	return entries, err
}

// Walk records traversal telemetry around the underlying driver.
func (s *observedStorage) Walk(ctx context.Context, p string, fn func(storage.Entry) error) error {
	start := time.Now()
	err := s.inner.Walk(ctx, p, fn)
	s.observe(ctx, "walk", p, start, err)
	return err
}

// Copy records both paths in telemetry so cross-location operations remain diagnosable.
func (s *observedStorage) Copy(ctx context.Context, src, dst string) error {
	start := time.Now()
	err := s.inner.Copy(ctx, src, dst)
	s.observe(ctx, "copy", src+" -> "+dst, start, err)
	return err
}

// Move records both paths in telemetry so cross-location operations remain diagnosable.
func (s *observedStorage) Move(ctx context.Context, src, dst string) error {
	start := time.Now()
	err := s.inner.Move(ctx, src, dst)
	s.observe(ctx, "move", src+" -> "+dst, start, err)
	return err
}

// URL records URL-generation telemetry around the underlying driver.
func (s *observedStorage) URL(ctx context.Context, p string) (string, error) {
	start := time.Now()
	url, err := s.inner.URL(ctx, p)
	s.observe(ctx, "url", p, start, err)
	return url, err
}

// Objects forwards streaming discovery through the observation wrapper.
func (s *observedStorage) Objects() (storagecore.ObjectStorage, error) {
	objects, err := storage.Objects(s.inner)
	if err != nil {
		return nil, err
	}
	return observedObjects{disk: s, inner: objects}, nil
}

// observedObjects records operations on a driver's optional object API.
type observedObjects struct {
	disk *observedStorage
	inner storagecore.ObjectStorage
}

// WalkObjects observes the paged walk without collecting its entries.
func (s observedObjects) WalkObjects(ctx context.Context, prefix string, visit func(storagecore.ObjectInfo) error) error {
	start := time.Now()
	err := s.inner.WalkObjects(ctx, prefix, visit)
	s.disk.observe(ctx, "walk_objects", prefix, start, err)
	return err
}

// OpenObject observes opening the stream without consuming the caller's response body.
func (s observedObjects) OpenObject(ctx context.Context, key string, options storagecore.OpenObjectOptions) (*storagecore.ObjectReader, error) {
	start := time.Now()
	reader, err := s.inner.OpenObject(ctx, key, options)
	s.disk.observe(ctx, "open_object", key, start, err)
	return reader, err
}

// PutObject observes an upload while preserving the caller's context and reader ownership.
func (s observedObjects) PutObject(ctx context.Context, key string, body io.Reader, options storagecore.PutObjectOptions) (storagecore.ObjectInfo, error) {
	start := time.Now()
	info, err := s.inner.PutObject(ctx, key, body, options)
	s.disk.observe(ctx, "put_object", key, start, err)
	return info, err
}

// ListPage records telemetry for a paged listing, including the fallback for drivers that only implement List.
func (s *observedStorage) ListPage(ctx context.Context, p string, offset, limit int) (storage.ListPageResult, error) {
	start := time.Now()
	result, err := storage.ListPage(ctx, s.inner, p, offset, limit)
	s.observe(ctx, "list_page", p, start, err)
	return result, err
}`

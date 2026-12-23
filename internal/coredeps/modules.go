package coredeps

import (
	"runtime/debug"
	"sort"

	"goforj.dev/project"
	"goforj.dev/version"
	"golang.org/x/mod/module"
	"golang.org/x/mod/semver"
)

// FrameworkModuleMinimum keeps App-owned make commands compatible with the generated schedule runtime.
const FrameworkModuleMinimum = "v0.56.1-0.20261219013056-2481b3e43380"

// authorizationFrameworkMinimum keeps the controller and policy makers aligned with the generated access rules.
const authorizationFrameworkMinimum = "v0.57.1-0.20261222034005-90cd1d7a8293"

// FrameworkMinimumFor keeps existing Projects on their usual baseline until they opt in.
func FrameworkMinimumFor(components project.Components) string {
	if components.Authorization || components.RBAC {
		return authorizationFrameworkMinimum
	}
	return FrameworkModuleMinimum
}

// FrameworkModuleFallback supplies compatible runtime APIs for locally built renderers.
const FrameworkModuleFallback = FrameworkModuleMinimum

// pinnedModuleVersions records validated framework releases and ecosystem security minimums for rendered projects.
var pinnedModuleVersions = map[string]string{
	"github.com/goforj/authz":                                       "v0.2.1-0.20261222061207-a7ac70be05fc",
	"github.com/goforj/authz/rbac/ormrbac":                          "v0.0.0-20261222061222-62d023024b08",
	"github.com/imroc/req/v3":                                       "v3.61.0",
	"github.com/gomodule/redigo":                                    "v1.9.3",
	"github.com/fsnotify/fsnotify":                                  "v1.10.1",
	"goforj.dev/feature":                                            "v0.3.0",
	"goforj.dev/search":                                             "v0.3.0",
	"goforj.dev/search/driver/blevesearch":                          "v0.3.0",
	"go.opentelemetry.io/otel/log":                                  "v1.47.0",
	"go.opentelemetry.io/otel/sdk/log":                              "v1.47.0",
	"google.golang.org/grpc":                                        "v1.83.2",
	"github.com/andybalholm/brotli":                                 "v1.2.7",
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp": "v0.70.0",
	"go.opentelemetry.io/otel/trace":                                "v1.47.0",
	"go.opentelemetry.io/otel":                                      "v1.47.0",
	"github.com/a-h/templ":                                          "v0.3.1020",
	"github.com/charmbracelet/x/cellbuf":                            "v0.0.15",
	"goforj.dev/cache":                                              "v0.10.2",
	"goforj.dev/cache/cachecore":                                    "v0.10.2",
	"goforj.dev/cache/cachetest":                                    "v0.10.2",
	"goforj.dev/cache/driver/dynamocache":                           "v0.10.2",
	"goforj.dev/cache/driver/memcachedcache":                        "v0.10.2",
	"goforj.dev/cache/driver/mysqlcache":                            "v0.10.2",
	"goforj.dev/cache/driver/natscache":                             "v0.10.2",
	"goforj.dev/cache/driver/postgrescache":                         "v0.10.2",
	"goforj.dev/cache/driver/rediscache":                            "v0.10.2",
	"goforj.dev/cache/driver/sqlcore":                               "v0.10.2",
	"goforj.dev/cache/driver/sqlitecache":                           "v0.10.2",
	"goforj.dev":                                                    FrameworkModuleFallback,
	"goforj.dev/command":                                            "v0.4.0",
	"goforj.dev/console":                                            "v0.7.1-0.20261223073153-3092f8ac7eaf",
	"goforj.dev/crypt/v2":                                           "v2.0.0",
	"goforj.dev/env/v3":                                             "v3.0.0",
	"goforj.dev/events":                                             "v0.5.2",
	"goforj.dev/events/driver/gcppubsubevents":                      "v0.5.2",
	"goforj.dev/events/driver/kafkaevents":                          "v0.5.2",
	"goforj.dev/events/driver/natsevents":                           "v0.5.2",
	"goforj.dev/events/driver/natsjetstreamevents":                  "v0.5.2",
	"goforj.dev/events/driver/redisevents":                          "v0.5.2",
	"goforj.dev/events/driver/snsevents":                            "v0.5.2",
	"goforj.dev/events/eventscore":                                  "v0.5.2",
	"goforj.dev/events/eventsfake":                                  "v0.5.2",
	"goforj.dev/events/eventstest":                                  "v0.5.2",
	"github.com/goforj/execx":                                       "v1.2.2",
	"goforj.dev/godump":                                             "v1.11.0",
	"goforj.dev/httpclient":                                         "v0.6.0",
	"goforj.dev/notification":                                       "v0.2.1",
	"goforj.dev/mail":                                               "v0.4.1",
	"goforj.dev/mail/mailses":                                       "v0.4.0",
	"goforj.dev/metrics":                                            "v0.3.0",
	"github.com/goforj/null/v6":                                     "v6.0.2",
	"goforj.dev/queue":                                              "v0.8.1",
	"goforj.dev/queue/driver/mysqlqueue":                            "v0.8.0",
	"goforj.dev/queue/driver/natsqueue":                             "v0.8.0",
	"goforj.dev/queue/driver/postgresqueue":                         "v0.8.0",
	"goforj.dev/queue/driver/rabbitmqqueue":                         "v0.8.0",
	"goforj.dev/queue/driver/redisqueue":                            "v0.8.0",
	"goforj.dev/queue/driver/sqlitequeue":                           "v0.8.0",
	"goforj.dev/queue/driver/sqlqueuecore":                          "v0.8.0",
	"goforj.dev/queue/driver/sqsqueue":                              "v0.8.0",
	"goforj.dev/scheduler/v2":                                       "v2.6.0",
	"github.com/go-sql-driver/mysql":                                "v1.11.0",
	"github.com/jackc/pgx/v5":                                       "v5.13.0",
	"github.com/goforj/auth/authapp":                                "v0.0.0-20261222061714-a6ff9ac27482",
	"goforj.dev/orm":                                                "v0.4.1",
	"goforj.dev/sqlite":                                             "v1.0.0",
	"goforj.dev/storage":                                            "v0.21.0",
	"goforj.dev/storage/driver/dropboxstorage":                      "v0.21.0",
	"goforj.dev/storage/driver/ftpstorage":                          "v0.21.0",
	"goforj.dev/storage/driver/gcsstorage":                          "v0.21.0",
	"goforj.dev/storage/driver/localstorage":                        "v0.21.0",
	"goforj.dev/storage/driver/memorystorage":                       "v0.21.0",
	"goforj.dev/storage/driver/rclonestorage":                       "v0.21.0",
	"goforj.dev/storage/driver/redisstorage":                        "v0.21.0",
	"goforj.dev/storage/driver/s3storage":                           "v0.21.0",
	"goforj.dev/storage/driver/sftpstorage":                         "v0.21.0",
	"goforj.dev/storage/storagecore":                                "v0.21.0",
	"goforj.dev/storage/storagetest":                                "v0.21.1",
	"goforj.dev/str/v3":                                             "v3.1.0",
	"goforj.dev/validation":                                         "v0.5.0",
	"goforj.dev/web":                                                "v0.14.0",
	"github.com/goforj/wire":                                        "v1.4.0",
	"github.com/gorilla/websocket":                                  "v1.5.4-0.20240701034025-d67f41855da4",
	"github.com/klauspost/compress":                                 "v1.20.5",
	"github.com/labstack/echo/v5":                                   "v5.4.7",
	"github.com/nats-io/nats.go":                                    "v1.56.0",
	"github.com/rabbitmq/amqp091-go":                                "v1.15.0",
	"github.com/rclone/rclone":                                      "v1.75.2",
	"go.opentelemetry.io/otel/sdk":                                  "v1.47.0",
	"go.opentelemetry.io/otel/sdk/metric":                           "v1.47.0",
	"golang.org/x/net":                                              "v0.64.0",
	"golang.org/x/text":                                             "v0.44.0",
	"golang.org/x/tools":                                            "v0.53.0",
}

// UsesMinimumVersion identifies ecosystem fixes that must not downgrade a caller-selected newer version.
func UsesMinimumVersion(module string) bool {
	switch module {
	case "github.com/goforj/authz", "github.com/goforj/authz/rbac/ormrbac":
		return true
	case "goforj.dev/mail", "goforj.dev/notification", "goforj.dev/queue", "goforj.dev/storage/storagetest":
		return true
	case "github.com/goforj/auth/authapp", "goforj.dev", "goforj.dev/orm", "google.golang.org/grpc", "github.com/andybalholm/brotli", "github.com/gorilla/websocket":
		return true
	case "go.opentelemetry.io/otel", "go.opentelemetry.io/otel/trace",
		"go.opentelemetry.io/otel/log", "go.opentelemetry.io/otel/sdk/log",
		"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp":
		return true
	case "github.com/klauspost/compress", "github.com/labstack/echo/v5", "github.com/rabbitmq/amqp091-go", "golang.org/x/net", "golang.org/x/text", "golang.org/x/tools", "github.com/rclone/rclone", "go.opentelemetry.io/otel/sdk", "go.opentelemetry.io/otel/sdk/metric":
		return true
	default:
		return false
	}
}

var webRendererSyncModules = []string{
	"goforj.dev/validation",
	"golang.org/x/net",
	"golang.org/x/tools",
}

var rendererSyncModules = []string{
	"goforj.dev",
	"google.golang.org/grpc",
	"github.com/andybalholm/brotli",
	"go.opentelemetry.io/otel/log",
	"go.opentelemetry.io/otel/sdk/log",
	"go.opentelemetry.io/otel",
	"go.opentelemetry.io/otel/trace",
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp",
	"go.opentelemetry.io/otel/sdk",

	"github.com/charmbracelet/x/cellbuf",
	"goforj.dev/command",
	"goforj.dev/console",
	"goforj.dev/metrics",
	"goforj.dev/httpclient",
	"github.com/klauspost/compress",
	"goforj.dev/godump",
	"goforj.dev/web",
	"github.com/labstack/echo/v5",
	"goforj.dev/str/v3",
	"goforj.dev/scheduler/v2",
	"goforj.dev/env/v3",
	"github.com/goforj/null/v6",
	"github.com/goforj/wire",
	"github.com/gorilla/websocket",
}

var cacheRendererSyncModules = []string{
	"golang.org/x/text",
	"goforj.dev/cache",
	"goforj.dev/cache/cachecore",
	"goforj.dev/cache/driver/dynamocache",
	"goforj.dev/cache/driver/memcachedcache",
	"goforj.dev/cache/driver/mysqlcache",
	"goforj.dev/cache/driver/natscache",
	"goforj.dev/cache/driver/postgrescache",
	"goforj.dev/cache/driver/rediscache",
	"goforj.dev/cache/driver/sqlcore",
	"goforj.dev/cache/driver/sqlitecache",
}

var schedulerRendererSyncModules = []string{
	"goforj.dev/cache",
	"goforj.dev/cache/cachecore",
}

var eventsRendererSyncModules = []string{
	"github.com/gomodule/redigo",
	"golang.org/x/net",
	"go.opentelemetry.io/otel/sdk/metric",
	"goforj.dev/events",
	"goforj.dev/events/eventscore",
	"goforj.dev/events/driver/gcppubsubevents",
	"goforj.dev/events/driver/kafkaevents",
	"goforj.dev/events/driver/natsevents",
	"goforj.dev/events/driver/natsjetstreamevents",
	"goforj.dev/events/driver/redisevents",
	"goforj.dev/events/driver/snsevents",
}

var storageRendererSyncModules = []string{
	"golang.org/x/net",
	"go.opentelemetry.io/otel/sdk/metric",
	"github.com/rclone/rclone",
	"goforj.dev/storage",
	"goforj.dev/storage/storagecore",
	"goforj.dev/storage/storagetest",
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

var mailRendererSyncModules = []string{
	"goforj.dev/mail",
	"goforj.dev/mail/mailses",
}

// The database resource imports ORM even when the generated accessors only import SQL drivers.
var databaseRendererSyncModules = []string{
	"goforj.dev/orm",
	"goforj.dev/crypt/v2",
}

var jobsRendererSyncModules = []string{
	"github.com/rabbitmq/amqp091-go",
	"golang.org/x/text",
	"goforj.dev/queue",
	"goforj.dev/queue/driver/mysqlqueue",
	"goforj.dev/queue/driver/natsqueue",
	"goforj.dev/queue/driver/postgresqueue",
	"goforj.dev/queue/driver/rabbitmqqueue",
	"goforj.dev/queue/driver/redisqueue",
	"goforj.dev/queue/driver/sqlitequeue",
	"goforj.dev/queue/driver/sqlqueuecore",
	"goforj.dev/queue/driver/sqsqueue",
}

// VersionFor returns the framework-pinned version for module when it is known.
func VersionFor(path string) (string, bool) {
	pinned, ok := pinnedModuleVersions[path]
	if path == "goforj.dev" && !version.Dirty && semver.Canonical(version.Version) == version.Version && semver.Compare(version.Version, FrameworkModuleMinimum) >= 0 {
		if module.IsPseudoVersion(version.Version) {
			info, _ := debug.ReadBuildInfo()
			if !isDownloadedFramework(info, version.Version) {
				return pinned, true
			}
		}
		return version.Version, true
	}
	return pinned, ok
}

// isDownloadedFramework distinguishes an installed module from an unpublished checkout with a VCS-derived pseudo-version.
func isDownloadedFramework(info *debug.BuildInfo, target string) bool {
	if info == nil {
		return false
	}
	if info.Main.Path == "goforj.dev/forj" {
		for _, dep := range info.Deps {
			if dep.Path == "goforj.dev" {
				return dep.Version == target && dep.Sum != "" && dep.Replace == nil
			}
		}
		return false
	}
	return info.Main.Path == "goforj.dev" && info.Main.Version == target && info.Main.Sum != "" && info.Main.Replace == nil
}

// MustVersionFor returns the framework-pinned version for module and panics when it is unknown.
func MustVersionFor(module string) string {
	version, ok := VersionFor(module)
	if !ok {
		panic("missing pinned version for " + module)
	}
	return version
}

// SyncCoreLibraries returns the pinned renderer dependencies required by the selected project capabilities.
func SyncCoreLibraries(components project.Components) []string {
	modules := append([]string(nil), rendererSyncModules...)
	if components.WebAPI || components.WebUI {
		modules = append(modules, webRendererSyncModules...)
	}
	if components.Authorization || components.RBAC {
		modules = append(modules, "github.com/goforj/authz")
	}
	if components.RBAC {
		modules = append(modules, "github.com/goforj/authz/rbac/ormrbac", "goforj.dev/cache")
	}
	if components.Feature {
		modules = append(modules, "goforj.dev/feature", "github.com/fsnotify/fsnotify")
	}
	if components.Cache {
		modules = append(modules, cacheRendererSyncModules...)
	}
	if components.Scheduler {
		modules = append(modules, schedulerRendererSyncModules...)
	}
	if components.Events {
		modules = append(modules, eventsRendererSyncModules...)
	}
	if components.Search {
		modules = append(modules, "goforj.dev/search", "goforj.dev/search/driver/blevesearch")
	}
	if components.Storage {
		modules = append(modules, storageRendererSyncModules...)
	}
	if components.Notification {
		modules = append(modules, "goforj.dev/notification")
	}
	if components.Mail {
		modules = append(modules, mailRendererSyncModules...)
	}
	if components.Auth && components.HasDatabase() {
		modules = append(modules, "github.com/goforj/auth/authapp")
	}
	if components.HasDatabase() || components.DemoApp {
		modules = append(modules, databaseRendererSyncModules...)
	}
	if components.DemoApp && components.Jobs && components.HasDatabase() {
		modules = append(modules, "github.com/imroc/req/v3")
	}
	if components.Jobs {
		modules = append(modules, jobsRendererSyncModules...)
	}
	out := make([]string, 0, len(modules))
	seen := make(map[string]struct{}, len(modules))
	for _, module := range modules {
		if _, ok := seen[module]; ok {
			continue
		}
		seen[module] = struct{}{}
		selected := MustVersionFor(module)
		if minimum := FrameworkMinimumFor(components); module == "goforj.dev" && semver.Compare(selected, minimum) < 0 {
			selected = minimum
		}
		out = append(out, module+"@"+selected)
	}
	return out
}

// AllPinnedModules returns a copy of the complete framework module version catalog.
func AllPinnedModules() map[string]string {
	out := make(map[string]string, len(pinnedModuleVersions))
	for module := range pinnedModuleVersions {
		out[module] = MustVersionFor(module)
	}
	return out
}

// KnownModules returns all framework-pinned module paths in lexical order.
func KnownModules() []string {
	out := make([]string, 0, len(pinnedModuleVersions))
	for module := range pinnedModuleVersions {
		out = append(out, module)
	}
	sort.Strings(out)
	return out
}

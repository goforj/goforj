//go:build integration_generator

package integration_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"database/sql"
	"fmt"
	"goforj.dev/internal/testkit"
	"io"
	"log"
	"net"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/fsouza/fake-gcs-server/fakestorage"
	mysqlDriver "github.com/go-sql-driver/mysql"
	"github.com/goftp/server"
	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"
	"github.com/pkg/sftp"
	testcontainers "github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
	"goforj.dev/internal/coredeps"
	"goforj.dev/internal/generate"
	"golang.org/x/crypto/ssh"
)

var (
	sharedContainersMu sync.Mutex
	sharedContainers   = map[string]startedContainer{}
)

const cacheGeneratorIntegrationGoMod = `module example.com/cachegeneratorintegration

go 1.26.0

require (
	goforj.dev ` + coredeps.FrameworkModuleMinimum + `
	github.com/klauspost/compress v1.20.5
	golang.org/x/text v0.44.0
	goforj.dev/cache v0.10.2
	goforj.dev/cache/cachecore v0.10.2
	goforj.dev/cache/cachetest v0.10.2
	goforj.dev/cache/driver/dynamocache v0.10.2
	goforj.dev/cache/driver/memcachedcache v0.10.2
	goforj.dev/cache/driver/mysqlcache v0.10.2
	goforj.dev/cache/driver/natscache v0.10.2
	goforj.dev/cache/driver/postgrescache v0.10.2
	goforj.dev/cache/driver/rediscache v0.10.2
	goforj.dev/cache/driver/sqlcore v0.10.2
	goforj.dev/cache/driver/sqlitecache v0.10.2
	goforj.dev/env/v3 v3.0.0
	goforj.dev/str/v3 v3.1.0
)
`

const storageGeneratorIntegrationGoMod = `module example.com/storagegeneratorintegration

go 1.26.0

require (
	goforj.dev ` + coredeps.FrameworkModuleMinimum + `
	github.com/klauspost/compress v1.20.5
	goforj.dev/env/v3 v3.0.0
	golang.org/x/net v0.62.0
	go.opentelemetry.io/otel/sdk v1.47.0
	go.opentelemetry.io/otel/sdk/metric v1.47.0
	goforj.dev/storage v0.21.0
	goforj.dev/storage/driver/ftpstorage v0.21.0
	goforj.dev/storage/driver/gcsstorage v0.21.0
	goforj.dev/storage/driver/localstorage v0.21.0
	goforj.dev/storage/driver/memorystorage v0.21.0
	goforj.dev/storage/driver/redisstorage v0.21.0
	goforj.dev/storage/driver/s3storage v0.21.0
	goforj.dev/storage/driver/sftpstorage v0.21.0
	goforj.dev/storage/storagecore v0.21.0
	goforj.dev/str/v3 v3.1.0
)
`

const cacheGeneratorSmokeTestSource = `package caches

import "testing"

func TestGeneratedCacheSmoke(t *testing.T) {
	mgr, err := NewManager()
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}

	cases := []struct {
		name    string
		wantHit bool
	}{
		{name: "default", wantHit: true},
		{name: "file", wantHit: true},
		{name: "null", wantHit: false},
		{name: "redis", wantHit: true},
		{name: "memcached", wantHit: true},
		{name: "dynamo", wantHit: true},
		{name: "sqlite", wantHit: true},
		{name: "postgres", wantHit: true},
		{name: "mysql", wantHit: true},
		{name: "nats", wantHit: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var store = mgr.Default()
			switch tc.name {
			case "file":
				store = mgr.file
			case "null":
				store = mgr.null
			case "redis":
				store = mgr.redis
			case "memcached":
				store = mgr.memcached
			case "dynamo":
				store = mgr.dynamo
			case "sqlite":
				store = mgr.sqlite
			case "postgres":
				store = mgr.postgres
			case "mysql":
				store = mgr.mysql
			case "nats":
				store = mgr.nats
			}

			ctx := t.Context()
			if err := store.Ready(ctx); err != nil {
				t.Fatalf("Ready: %v", err)
			}

			key := "smoke/" + tc.name
			want := "value-" + tc.name
			if err := store.SetString(ctx, key, want, 0); err != nil {
				t.Fatalf("SetString: %v", err)
			}

			got, ok, err := store.GetString(ctx, key)
			if err != nil {
				t.Fatalf("GetString: %v", err)
			}
			if tc.wantHit {
				if !ok {
					t.Fatal("expected cache hit")
				}
				if got != want {
					t.Fatalf("GetString = %q, want %q", got, want)
				}
				t.Logf("driver %s passed", tc.name)
				return
			}
			if ok {
				t.Fatalf("expected cache miss, got %q", got)
			}
			t.Logf("driver %s passed", tc.name)
		})
	}
}
`

const storageGeneratorSmokeTestSource = `package storages

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"goforj.dev/storage"
	"goforj.dev/storage/storagecore"
)

// TestGeneratedStorageSmoke exercises the generated manager against running backends.
func TestGeneratedStorageSmoke(t *testing.T) {
	mgr, err := NewManager()
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}

	t.Cleanup(func() {
		if err := mgr.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		if _, err := mgr.redis.Get(context.Background(), "smoke/redis.txt"); err == nil {
			t.Error("Redis disk still accepts reads after manager shutdown")
		}
	})

	mgr.WithObserver(ObserverFunc(func(context.Context, StorageOpEvent) {}))
	t.Run("observed S3 streaming", func(t *testing.T) {
		if _, ok := mgr.s3.(storage.CursorStorage); !ok {
			t.Fatal("observed S3 disk lost cursor pagination")
		}
		objects, err := storage.Objects(mgr.s3)
		if err != nil {
			t.Fatal(err)
		}
		const key = "objects/receipt.txt"
		const body = "receipt"
		if _, err := objects.PutObject(t.Context(), key, strings.NewReader(body), storagecore.PutObjectOptions{Size: int64(len(body))}); err != nil {
			t.Fatal(err)
		}
		var keys []string
		err = objects.WalkObjects(t.Context(), "objects/", func(info storagecore.ObjectInfo) error {
			keys = append(keys, info.Key)
			return nil
		})
		if err != nil || len(keys) != 1 || keys[0] != key {
			t.Fatalf("walk = %v, %v", keys, err)
		}
		reader, err := objects.OpenObject(t.Context(), key, storagecore.OpenObjectOptions{})
		if err != nil {
			t.Fatal(err)
		}
		data, readErr := io.ReadAll(reader)
		if err := errors.Join(readErr, reader.Close()); err != nil || string(data) != body {
			t.Fatalf("open = %q, %v", data, err)
		}
	})

	names := []string{
		"default",
		"memory",
		"redis",
		"ftp",
		"sftp",
		"s3",
		"gcs",
	}

	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			disk := mgr.Default()
			switch name {
			case "memory":
				disk = mgr.memory
			case "redis":
				disk = mgr.redis
			case "ftp":
				disk = mgr.ftp
			case "sftp":
				disk = mgr.sftp
			case "s3":
				disk = mgr.s3
			case "gcs":
				disk = mgr.gcs
			}

			path := "smoke/" + name + ".txt"
			want := []byte("value-" + name)
			if err := disk.Put(t.Context(), path, want); err != nil {
				t.Fatalf("Put: %v", err)
			}
			got, err := disk.Get(t.Context(), path)
			if err != nil {
				t.Fatalf("Get: %v", err)
			}
			if string(got) != string(want) {
				t.Fatalf("Get = %q, want %q", got, want)
			}
			exists, err := disk.Exists(t.Context(), path)
			if err != nil {
				t.Fatalf("Exists: %v", err)
			}
			if !exists {
				t.Fatal("expected stored object to exist")
			}
			t.Logf("driver %s passed", name)
		})
	}
}
`

func TestMain(m *testing.M) {
	code := m.Run()
	terminateSharedContainers()
	os.Exit(code)
}

func TestGenerateCacheFilesIntegrationSmoke(t *testing.T) {
	ctx := context.Background()
	redis := startRedisContainer(t, ctx)
	services := startContainerGroup(t, ctx, cacheContainerStartSpecs())
	memcached := services["memcached"]
	dynamo := services["dynamo"]
	dynamo.endpoint = "http://" + dynamo.addr
	postgres := services["postgres"]
	postgres.dsn = fmt.Sprintf("postgres://app:secret@%s/app?sslmode=disable&timezone=UTC", postgres.addr)
	mysql := services["mysql"]
	mysql.dsn = fmt.Sprintf("app:secret@tcp(%s)/app?parseTime=true&loc=UTC&time_zone=%%27%%2B00%%3A00%%27", mysql.addr)
	waitForMySQLReady(t, mysql.dsn)
	nats := services["nats"]
	nats.url = "nats://" + nats.addr

	fileDir := filepath.Join(t.TempDir(), "cache-file")
	sqlitePath := filepath.Join(t.TempDir(), "cache.sqlite3")

	envs := map[string]string{
		"CACHE_DRIVER":                  "memory",
		"CACHE_DEFAULT_TTL_SECONDS":     "60",
		"CACHE_FILE_DRIVER":             "file",
		"CACHE_FILE_FILE_DIR":           fileDir,
		"CACHE_NULL_DRIVER":             "null",
		"CACHE_REDIS_DRIVER":            "redis",
		"CACHE_REDIS_ADDR":              redis.addr,
		"CACHE_MEMCACHED_DRIVER":        "memcached",
		"CACHE_MEMCACHED_ADDRESSES":     memcached.addr,
		"CACHE_DYNAMO_DRIVER":           "dynamodb",
		"CACHE_DYNAMO_REGION":           "us-east-1",
		"CACHE_DYNAMO_ENDPOINT":         dynamo.endpoint,
		"CACHE_DYNAMO_TABLE":            "cache_entries",
		"CACHE_SQLITE_DRIVER":           "sqlite",
		"CACHE_SQLITE_DSN":              sqlitePath,
		"CACHE_SQLITE_TABLE":            "cache_entries",
		"CACHE_POSTGRES_DRIVER":         "postgres",
		"CACHE_POSTGRES_DSN":            postgres.dsn,
		"CACHE_POSTGRES_TABLE":          "cache_entries",
		"CACHE_MYSQL_DRIVER":            "mysql",
		"CACHE_MYSQL_DSN":               mysql.dsn,
		"CACHE_MYSQL_TABLE":             "cache_entries",
		"CACHE_NATS_DRIVER":             "nats",
		"CACHE_NATS_URL":                nats.url,
		"CACHE_NATS_BUCKET":             "CACHE_GENERATOR_SMOKE",
		"CACHE_NATS_STORAGE":            "memory",
		"CACHE_NATS_HISTORY":            "1",
		"CACHE_NATS_REPLICAS":           "1",
		"CACHE_NATS_MAX_BYTES":          "1048576",
		"CACHE_NATS_MAX_VALUE_SIZE":     "4096",
		"CACHE_NATS_BUCKET_TTL":         "false",
		"CACHE_NATS_BUCKET_TTL_SECONDS": "0",
		"CACHE_NATS_DESCRIPTION":        "generator smoke bucket",
		"CACHE_NATS_COMPRESSED":         "false",
	}
	setEnv(t, envs)

	root := newTempModule(t, ".tmp-cache-generator-integration-*")
	mkdirAll(t, filepath.Join(root, "internal", "resources", "caches"))
	writeFile(t, filepath.Join(root, "go.mod"), cacheGeneratorIntegrationGoMod)
	testkit.UseFrameworkCheckout(t, root)
	writeFile(t, filepath.Join(root, "internal", "resources", "caches", "manager.go"), string(loadCacheManagerFixture(t)))

	if written, err := generate.GenerateCacheFiles(root); err != nil {
		t.Fatalf("GenerateCacheFiles: %v", err)
	} else if written == 0 {
		t.Fatal("expected generated cache files to be written")
	}
	writeFile(t, filepath.Join(root, "internal", "resources", "caches", "generator_smoke_test.go"), cacheGeneratorSmokeTestSource)

	t.Log("running cache generated smoke test")
	runGoCommand(t, root, envs, "test", "-mod=mod", "./internal/resources/caches", "-run", "TestGeneratedCacheSmoke", "-count=1", "-v")
}

// cacheContainerStartSpecs defines independent cache services so the smoke test can start them as one concurrent group.
func cacheContainerStartSpecs() []containerStartSpec {
	return []containerStartSpec{
		{
			name: "memcached",
			request: testcontainers.ContainerRequest{
				Image:        "memcached:1.6.44-alpine",
				ExposedPorts: []string{"11211/tcp"},
				WaitingFor:   wait.ForListeningPort("11211/tcp").WithStartupTimeout(30 * time.Second),
			},
			port: "11211/tcp",
		},
		{
			name: "dynamo",
			request: testcontainers.ContainerRequest{
				Image:        "amazon/dynamodb-local:3.3.0",
				ExposedPorts: []string{"8000/tcp"},
				WaitingFor:   wait.ForListeningPort("8000/tcp").WithStartupTimeout(30 * time.Second),
			},
			port: "8000/tcp",
		},
		{
			name: "postgres",
			request: testcontainers.ContainerRequest{
				Image:        "postgres:16-alpine",
				ExposedPorts: []string{"5432/tcp"},
				Env: map[string]string{
					"POSTGRES_DB":       "app",
					"POSTGRES_USER":     "app",
					"POSTGRES_PASSWORD": "secret",
					"TZ":                "America/Los_Angeles",
				},
				WaitingFor: wait.ForLog("database system is ready to accept connections").WithStartupTimeout(60 * time.Second),
			},
			port: "5432/tcp",
		},
		{
			name: "mysql",
			request: testcontainers.ContainerRequest{
				Image:        "mysql:8.4",
				ExposedPorts: []string{"3306/tcp"},
				Env: map[string]string{
					"MYSQL_DATABASE":      "app",
					"MYSQL_USER":          "app",
					"MYSQL_PASSWORD":      "secret",
					"MYSQL_ROOT_PASSWORD": "rootsecret",
					"TZ":                  "America/Los_Angeles",
				},
				WaitingFor: wait.ForLog("ready for connections").WithStartupTimeout(90 * time.Second),
			},
			port: "3306/tcp",
		},
		{
			name: "nats",
			request: testcontainers.ContainerRequest{
				Image:        "nats:2.14.3-alpine",
				Cmd:          []string{"-js"},
				ExposedPorts: []string{"4222/tcp"},
				WaitingFor:   wait.ForListeningPort("4222/tcp").WithStartupTimeout(30 * time.Second),
			},
			port: "4222/tcp",
		},
	}
}

func TestGenerateStorageFilesIntegrationSmoke(t *testing.T) {
	ctx := context.Background()
	redis := startRedisContainer(t, ctx)
	ftpServer := startEmbeddedFTPServer(t)
	sftpServer := startEmbeddedSFTPServer(t)
	s3Server := startFakeS3Server(t)
	gcsServer := startFakeGCSServer(t)
	defaultRoot := filepath.Join(t.TempDir(), "default-storage")
	envs := map[string]string{
		"STORAGE_DRIVER":                        "local",
		"STORAGE_ROOT":                          defaultRoot,
		"STORAGE_MEMORY_DRIVER":                 "memory",
		"STORAGE_REDIS_DRIVER":                  "redis",
		"STORAGE_REDIS_ADDR":                    redis.addr,
		"STORAGE_FTP_DRIVER":                    "ftp",
		"STORAGE_FTP_HOST":                      ftpServer.host,
		"STORAGE_FTP_PORT":                      ftpServer.port,
		"STORAGE_FTP_USER":                      ftpServer.user,
		"STORAGE_FTP_PASSWORD":                  ftpServer.password,
		"STORAGE_SFTP_DRIVER":                   "sftp",
		"STORAGE_SFTP_HOST":                     sftpServer.host,
		"STORAGE_SFTP_PORT":                     sftpServer.port,
		"STORAGE_SFTP_USER":                     sftpServer.user,
		"STORAGE_SFTP_PASSWORD":                 sftpServer.password,
		"STORAGE_SFTP_INSECURE_IGNORE_HOST_KEY": "true",
		"STORAGE_S3_DRIVER":                     "s3",
		"STORAGE_S3_BUCKET":                     s3Server.bucket,
		"STORAGE_S3_ENDPOINT":                   s3Server.endpoint,
		"STORAGE_S3_REGION":                     "us-east-1",
		"STORAGE_S3_ACCESS_KEY_ID":              "access",
		"STORAGE_S3_SECRET_ACCESS_KEY":          "secret",
		"STORAGE_S3_USE_PATH_STYLE":             "true",
		"STORAGE_GCS_DRIVER":                    "gcs",
		"STORAGE_GCS_BUCKET":                    gcsServer.bucket,
		"STORAGE_GCS_ENDPOINT":                  gcsServer.endpoint,
	}
	setEnv(t, envs)

	root := newTempModule(t, ".tmp-storage-generator-integration-*")
	mkdirAll(t, filepath.Join(root, "internal", "resources", "storages"))
	writeFile(t, filepath.Join(root, "go.mod"), storageGeneratorIntegrationGoMod)
	testkit.UseFrameworkCheckout(t, root)
	writeFile(t, filepath.Join(root, "internal", "resources", "storages", "manager.go"), string(loadStorageManagerFixture(t)))

	if written, err := generate.GenerateStorageFiles(root); err != nil {
		t.Fatalf("GenerateStorageFiles: %v", err)
	} else if written == 0 {
		t.Fatal("expected generated storage files to be written")
	}
	writeFile(t, filepath.Join(root, "internal", "resources", "storages", "generator_smoke_test.go"), storageGeneratorSmokeTestSource)

	t.Log("running storage generated smoke test")
	runGoCommand(t, root, envs, "test", "-mod=mod", "./internal/resources/storages", "-run", "TestGeneratedStorageSmoke", "-count=1", "-v")
}

type startedContainer struct {
	container testcontainers.Container
	image     string
	host      string
	port      string
	addr      string
	endpoint  string
	url       string
	dsn       string
}

// containerStartSpec names one service so concurrent completion order cannot change environment wiring.
type containerStartSpec struct {
	name    string
	request testcontainers.ContainerRequest
	port    string
}

// containerStartResult carries one concurrent startup outcome back to the owning test goroutine.
type containerStartResult struct {
	name    string
	started startedContainer
	err     error
}

type startedFTPServer struct {
	server   *server.Server
	host     string
	port     string
	user     string
	password string
}

type startedSFTPServer struct {
	listener net.Listener
	host     string
	port     string
	user     string
	password string
}

type startedS3Server struct {
	server   *httptest.Server
	endpoint string
	bucket   string
}

type startedGCSServer struct {
	server   *fakestorage.Server
	endpoint string
	bucket   string
}

// startRedisContainer centralizes start redis container behavior so callers follow the same contract.
func startRedisContainer(t *testing.T, ctx context.Context) startedContainer {
	t.Helper()
	return startSharedContainer(t, ctx, "redis", testcontainers.ContainerRequest{
		Image:        "redis:7-alpine",
		ExposedPorts: []string{"6379/tcp"},
		WaitingFor:   wait.ForListeningPort("6379/tcp").WithStartupTimeout(30 * time.Second),
	}, "6379/tcp")
}

// waitForMySQLReady centralizes wait for my sqlready behavior so callers follow the same contract.
func waitForMySQLReady(t *testing.T, dsn string) {
	t.Helper()

	_ = mysqlDriver.SetLogger(&mysqlDriver.NopLogger{})
	defer func() {
		_ = mysqlDriver.SetLogger(log.New(os.Stderr, "[mysql] ", log.Ldate|log.Ltime))
	}()

	deadline := time.Now().Add(30 * time.Second)
	for {
		db, err := sql.Open("mysql", dsn)
		if err == nil {
			err = db.Ping()
			_ = db.Close()
		}
		if err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("wait for mysql ready: %v", err)
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// startContainerGroup overlaps independent Docker startup and teardown while keeping failures attached to the parent test.
func startContainerGroup(t *testing.T, ctx context.Context, specs []containerStartSpec) map[string]startedContainer {
	t.Helper()
	groupContext, cancel := context.WithCancel(ctx)
	defer cancel()
	results := make(chan containerStartResult, len(specs))
	for _, spec := range specs {
		spec := spec
		go func() {
			started, err := startGenericContainerResult(groupContext, spec.request, spec.port)
			results <- containerStartResult{name: spec.name, started: started, err: err}
		}()
	}

	startedByName := make(map[string]startedContainer, len(specs))
	startedContainers := make([]startedContainer, 0, len(specs))
	failures := make([]string, 0)
	for range specs {
		result := <-results
		if result.err != nil {
			failures = append(failures, fmt.Sprintf("%s: %v", result.name, result.err))
			cancel()
			continue
		}
		startedByName[result.name] = result.started
		startedContainers = append(startedContainers, result.started)
	}
	if len(failures) > 0 {
		sort.Strings(failures)
		_ = terminateContainerGroup(startedContainers)
		t.Fatalf("start container group: %s", strings.Join(failures, "; "))
	}
	t.Cleanup(func() {
		if failures := terminateContainerGroup(startedContainers); len(failures) > 0 {
			t.Errorf("terminate container group: %s", strings.Join(failures, "; "))
		}
	})
	return startedByName
}

// startGenericContainerResult starts one container without calling testing methods from a worker goroutine.
func startGenericContainerResult(ctx context.Context, req testcontainers.ContainerRequest, port string) (startedContainer, error) {
	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: req,
		Started:          true,
	})
	if err != nil {
		return startedContainer{}, err
	}

	host, err := container.Host(ctx)
	if err != nil {
		_ = container.Terminate(context.Background())
		return startedContainer{}, fmt.Errorf("container host %s: %w", req.Image, err)
	}
	mapped, err := container.MappedPort(ctx, port)
	if err != nil {
		_ = container.Terminate(context.Background())
		return startedContainer{}, fmt.Errorf("container mapped port %s: %w", req.Image, err)
	}
	return startedContainer{
		container: container,
		image:     req.Image,
		host:      host,
		port:      mapped.Port(),
		addr:      net.JoinHostPort(host, mapped.Port()),
	}, nil
}

// terminateContainerGroup removes independent services concurrently so Docker stop grace periods do not accumulate.
func terminateContainerGroup(containers []startedContainer) []string {
	results := make(chan string, len(containers))
	for _, started := range containers {
		started := started
		go func() {
			if err := started.container.Terminate(context.Background()); err != nil {
				results <- fmt.Sprintf("%s: %v", started.image, err)
				return
			}
			results <- ""
		}()
	}
	failures := make([]string, 0)
	for range containers {
		if failure := <-results; failure != "" {
			failures = append(failures, failure)
		}
	}
	sort.Strings(failures)
	return failures
}

// startSharedContainer centralizes start shared container behavior so callers follow the same contract.
func startSharedContainer(t *testing.T, ctx context.Context, key string, req testcontainers.ContainerRequest, port string) startedContainer {
	t.Helper()

	sharedContainersMu.Lock()
	started, ok := sharedContainers[key]
	sharedContainersMu.Unlock()
	if ok {
		return started
	}

	started = startGenericContainerWithoutCleanup(t, ctx, req, port)

	sharedContainersMu.Lock()
	defer sharedContainersMu.Unlock()
	if existing, ok := sharedContainers[key]; ok {
		_ = started.container.Terminate(context.Background())
		return existing
	}
	sharedContainers[key] = started
	return started
}

// startGenericContainerWithoutCleanup centralizes start generic container without cleanup behavior so callers follow the same contract.
func startGenericContainerWithoutCleanup(t *testing.T, ctx context.Context, req testcontainers.ContainerRequest, port string) startedContainer {
	t.Helper()
	started, err := startGenericContainerResult(ctx, req, port)
	if err != nil {
		t.Fatalf("start container %s: %v", req.Image, err)
	}
	return started
}

// terminateSharedContainers centralizes terminate shared containers behavior so callers follow the same contract.
func terminateSharedContainers() {
	sharedContainersMu.Lock()
	defer sharedContainersMu.Unlock()

	for key, started := range sharedContainers {
		if err := started.container.Terminate(context.Background()); err != nil {
			fmt.Fprintf(os.Stderr, "terminate shared container %s: %v\n", key, err)
		}
	}
}

// startEmbeddedFTPServer centralizes start embedded ftpserver behavior so callers follow the same contract.
func startEmbeddedFTPServer(t *testing.T) startedFTPServer {
	t.Helper()
	root := t.TempDir()
	port := pickPort(t)
	serverOpts := &server.ServerOpts{
		Factory:  &ftpDriverFactory{root: root},
		Port:     port,
		Hostname: "127.0.0.1",
		Auth:     &server.SimpleAuth{Name: "anonymous", Password: "anonymous"},
	}
	ftpServer := server.NewServer(serverOpts)
	go func() {
		_ = ftpServer.ListenAndServe()
	}()
	t.Cleanup(func() {
		_ = ftpServer.Shutdown()
	})
	time.Sleep(200 * time.Millisecond)
	return startedFTPServer{
		server:   ftpServer,
		host:     "127.0.0.1",
		port:     fmt.Sprintf("%d", port),
		user:     "anonymous",
		password: "anonymous",
	}
}

// startEmbeddedSFTPServer centralizes start embedded sftpserver behavior so callers follow the same contract.
func startEmbeddedSFTPServer(t *testing.T) startedSFTPServer {
	t.Helper()
	root := t.TempDir()
	signer, err := generateSigner()
	if err != nil {
		t.Fatalf("generate signer: %v", err)
	}
	serverConfig := &ssh.ServerConfig{
		PasswordCallback: func(c ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
			if c.User() == "test" && string(pass) == "test" {
				return nil, nil
			}
			return nil, fmt.Errorf("permission denied")
		},
	}
	serverConfig.AddHostKey(signer)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen sftp: %v", err)
	}
	t.Cleanup(func() {
		_ = listener.Close()
	})
	go acceptSFTPConnections(t, listener, serverConfig, root)
	time.Sleep(100 * time.Millisecond)
	return startedSFTPServer{
		listener: listener,
		host:     "127.0.0.1",
		port:     fmt.Sprintf("%d", listener.Addr().(*net.TCPAddr).Port),
		user:     "test",
		password: "test",
	}
}

// startFakeS3Server centralizes start fake s3server behavior so callers follow the same contract.
func startFakeS3Server(t *testing.T) startedS3Server {
	t.Helper()
	fake := gofakes3.New(s3mem.New())
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen fake s3: %v", err)
	}
	server := httptest.NewUnstartedServer(fake.Server())
	server.Listener = listener
	server.Start()
	t.Cleanup(server.Close)

	const bucket = "generator-smoke"
	ensureS3Bucket(t, server.URL, bucket)
	return startedS3Server{
		server:   server,
		endpoint: server.URL,
		bucket:   bucket,
	}
}

// startFakeGCSServer centralizes start fake gcsserver behavior so callers follow the same contract.
func startFakeGCSServer(t *testing.T) startedGCSServer {
	t.Helper()
	host := "127.0.0.1"
	port := uint16(pickPort(t))
	server, err := fakestorage.NewServerWithOptions(fakestorage.Options{
		Scheme:     "http",
		Host:       host,
		Port:       port,
		PublicHost: fmt.Sprintf("%s:%d", host, port),
	})
	if err != nil {
		t.Fatalf("start fake gcs server: %v", err)
	}
	t.Cleanup(server.Stop)

	const bucket = "generator-smoke"
	server.CreateBucketWithOpts(fakestorage.CreateBucketOpts{Name: bucket})
	return startedGCSServer{
		server:   server,
		endpoint: server.URL(),
		bucket:   bucket,
	}
}

// ensureS3Bucket centralizes ensure s3bucket behavior so callers follow the same contract.
func ensureS3Bucket(t *testing.T, endpoint, bucket string) {
	t.Helper()
	cfg, err := awsconfig.LoadDefaultConfig(context.Background(),
		awsconfig.WithRegion("us-east-1"),
		awsconfig.WithEndpointResolverWithOptions(aws.EndpointResolverWithOptionsFunc(
			func(service, region string, options ...interface{}) (aws.Endpoint, error) {
				return aws.Endpoint{URL: endpoint, HostnameImmutable: true}, nil
			},
		)),
		awsconfig.WithCredentialsProvider(credentials.NewStaticCredentialsProvider("access", "secret", "")),
	)
	if err != nil {
		t.Fatalf("load fake s3 config: %v", err)
	}
	client := awss3.NewFromConfig(cfg, func(o *awss3.Options) { o.UsePathStyle = true })
	if _, err := client.CreateBucket(context.Background(), &awss3.CreateBucketInput{Bucket: aws.String(bucket)}); err != nil {
		t.Fatalf("create fake s3 bucket: %v", err)
	}
}

// acceptSFTPConnections centralizes accept sftpconnections behavior so callers follow the same contract.
func acceptSFTPConnections(t *testing.T, listener net.Listener, cfg *ssh.ServerConfig, root string) {
	t.Helper()
	for {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		go func(c net.Conn) {
			_, chans, reqs, err := ssh.NewServerConn(c, cfg)
			if err != nil {
				_ = c.Close()
				return
			}
			go ssh.DiscardRequests(reqs)
			handleSFTPChannels(t, chans, root)
		}(conn)
	}
}

// handleSFTPChannels centralizes handle sftpchannels behavior so callers follow the same contract.
func handleSFTPChannels(t *testing.T, chans <-chan ssh.NewChannel, root string) {
	t.Helper()
	for newChannel := range chans {
		if newChannel.ChannelType() != "session" {
			_ = newChannel.Reject(ssh.UnknownChannelType, "unknown channel type")
			continue
		}
		channel, requests, err := newChannel.Accept()
		if err != nil {
			continue
		}
		go func(in <-chan *ssh.Request) {
			for req := range in {
				if req.Type != "subsystem" {
					req.Reply(false, nil)
					continue
				}
				var payload struct {
					Name string
				}
				if err := ssh.Unmarshal(req.Payload, &payload); err != nil || payload.Name != "sftp" {
					req.Reply(false, nil)
					continue
				}
				req.Reply(true, nil)
				sftpServer, err := sftp.NewServer(channel, sftp.WithServerWorkingDirectory(root))
				if err != nil {
					return
				}
				if err := sftpServer.Serve(); err == io.EOF {
					_ = sftpServer.Close()
				}
				return
			}
		}(requests)
	}
}

// generateSigner centralizes generate signer behavior so callers follow the same contract.
func generateSigner() (ssh.Signer, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	return ssh.NewSignerFromKey(key)
}

type ftpDriverFactory struct {
	root string
}

// NewDriver constructs the driver with its required dependencies.
func (f *ftpDriverFactory) NewDriver() (server.Driver, error) {
	return &ftpMemDriver{root: f.root, perm: server.NewSimplePerm("user", "group")}, nil
}

type ftpMemDriver struct {
	root string
	perm server.Perm
}

// Init prepares the receiver for use by its caller.
func (d *ftpMemDriver) Init(*server.Conn) {}

// Stat centralizes stat behavior so callers follow the same contract.
func (d *ftpMemDriver) Stat(p string) (server.FileInfo, error) {
	info, err := os.Stat(d.abs(p))
	if err != nil {
		return nil, err
	}
	return ftpFileInfo{FileInfo: info}, nil
}

// ChangeDir centralizes change dir behavior so callers follow the same contract.
func (d *ftpMemDriver) ChangeDir(p string) error {
	info, err := os.Stat(d.abs(p))
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return os.ErrInvalid
	}
	return nil
}

// ListDir centralizes list dir behavior so callers follow the same contract.
func (d *ftpMemDriver) ListDir(p string, cb func(server.FileInfo) error) error {
	entries, err := os.ReadDir(d.abs(p))
	if err != nil {
		return err
	}
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if err := cb(ftpFileInfo{FileInfo: info}); err != nil {
			return err
		}
	}
	return nil
}

// DeleteDir centralizes delete dir behavior so callers follow the same contract.
func (d *ftpMemDriver) DeleteDir(p string) error {
	return os.RemoveAll(d.abs(p))
}

// DeleteFile centralizes delete file behavior so callers follow the same contract.
func (d *ftpMemDriver) DeleteFile(p string) error {
	return os.Remove(d.abs(p))
}

// Rename centralizes rename behavior so callers follow the same contract.
func (d *ftpMemDriver) Rename(from, to string) error {
	return os.Rename(d.abs(from), d.abs(to))
}

// MakeDir centralizes make dir behavior so callers follow the same contract.
func (d *ftpMemDriver) MakeDir(p string) error {
	return os.MkdirAll(d.abs(p), 0o755)
}

// GetFile centralizes get file behavior so callers follow the same contract.
func (d *ftpMemDriver) GetFile(p string, _ int64) (int64, io.ReadCloser, error) {
	file, err := os.Open(d.abs(p))
	if err != nil {
		return 0, nil, err
	}
	info, _ := file.Stat()
	return info.Size(), file, nil
}

// PutFile centralizes put file behavior so callers follow the same contract.
func (d *ftpMemDriver) PutFile(p string, r io.Reader, _ bool) (int64, error) {
	full := d.abs(p)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return 0, err
	}
	file, err := os.Create(full)
	if err != nil {
		return 0, err
	}
	defer file.Close()
	return io.Copy(file, r)
}

// abs centralizes abs behavior so callers follow the same contract.
func (d *ftpMemDriver) abs(p string) string {
	if p == "" || p == "." {
		return d.root
	}
	return filepath.Join(d.root, p)
}

type ftpFileInfo struct {
	os.FileInfo
}

// Owner centralizes owner behavior so callers follow the same contract.
func (f ftpFileInfo) Owner() string { return "user" }

// Group centralizes group behavior so callers follow the same contract.
func (f ftpFileInfo) Group() string { return "group" }

// pickPort centralizes pick port behavior so callers follow the same contract.
func pickPort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("pick port: %v", err)
	}
	defer listener.Close()
	return listener.Addr().(*net.TCPAddr).Port
}

// setEnv centralizes set env behavior so callers follow the same contract.
func setEnv(t *testing.T, envs map[string]string) {
	t.Helper()
	for key, value := range envs {
		t.Setenv(key, value)
	}
}

// newTempModule centralizes new temp module behavior so callers follow the same contract.
func newTempModule(t *testing.T, pattern string) string {
	t.Helper()
	root, err := os.MkdirTemp("", pattern)
	if err != nil {
		t.Fatalf("mkdir temp module: %v", err)
	}
	t.Cleanup(func() {
		_ = os.RemoveAll(root)
	})
	return root
}

// mkdirAll centralizes mkdir all behavior so callers follow the same contract.
func mkdirAll(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
}

// writeFile centralizes write file persistence for the surrounding workflow.
func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// runGoCommand centralizes run go command behavior so callers follow the same contract.
func runGoCommand(t *testing.T, dir string, envs map[string]string, args ...string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GOCACHE="+cacheEnvOrDefault("GOCACHE", "/tmp/gocache"),
		"GOMODCACHE="+cacheEnvOrDefault("GOMODCACHE", "/tmp/gomodcache"),
		"GOWORK=off",
	)
	for key, value := range envs {
		cmd.Env = append(cmd.Env, key+"="+value)
	}

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("stdout pipe for go %s: %v", strings.Join(args, " "), err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		t.Fatalf("stderr pipe for go %s: %v", strings.Join(args, " "), err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start go %s: %v", strings.Join(args, " "), err)
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, _ = io.Copy(os.Stdout, stdout)
	}()
	go func() {
		defer wg.Done()
		_, _ = io.Copy(os.Stderr, stderr)
	}()

	err = cmd.Wait()
	wg.Wait()
	if ctx.Err() == context.DeadlineExceeded {
		t.Fatalf("go %s timed out after 5m", strings.Join(args, " "))
	}
	if err != nil {
		t.Fatalf("go %s failed: %v", strings.Join(args, " "), err)
	}
}

// cacheEnvOrDefault centralizes cache env or default behavior so callers follow the same contract.
func cacheEnvOrDefault(key, fallback string) string {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	return value
}

// loadCacheManagerFixture centralizes load cache manager fixture lookup for the surrounding workflow.
func loadCacheManagerFixture(t *testing.T) []byte {
	t.Helper()
	_, currentFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("unable to resolve test file path")
	}
	fixturePath := filepath.Join(filepath.Dir(currentFile), "..", "internal", "forj", "internal", "caches", "manager_gen.go")
	content, err := os.ReadFile(fixturePath)
	if err != nil {
		t.Fatalf("read cache manager fixture: %v", err)
	}
	return content
}

// loadStorageManagerFixture centralizes load storage manager fixture lookup for the surrounding workflow.
func loadStorageManagerFixture(t *testing.T) []byte {
	t.Helper()
	_, currentFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("unable to resolve test file path")
	}
	fixturePath := filepath.Join(filepath.Dir(currentFile), "..", "internal", "forj", "internal", "storages", "manager_gen.go")
	content, err := os.ReadFile(fixturePath)
	if err != nil {
		t.Fatalf("read storage manager fixture: %v", err)
	}
	return content
}

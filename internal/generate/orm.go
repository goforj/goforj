package generate

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"goforj.dev/internal/companion"
	"goforj.dev/internal/dbscaffold"
	"goforj.dev/internal/ormtool"
	"goforj.dev/project"
	"goforj.dev/str/v3"
)

// syncDevReports joins the resource generation phase before Wire and compilation.
// ormgen owns statement discovery, schema checks and removal of stale methods.
func syncDevReports(input generationInput, app string) (int, error) {
	tool, err := ormtool.ForProject(input.projectDir)
	if err != nil {
		return 0, err
	}
	dirs, err := reportDirectories(input.projectDir, tool.Library)
	if err != nil || len(dirs) == 0 {
		return 0, err
	}
	dialect, source, err := reportDatabase(input.environment, app)
	if err != nil {
		return 0, err
	}
	session := os.Getenv(ormtool.SessionEnv)
	cache, err := reportCacheFor(tool, session, input.projectDir, app, dialect, source)
	if err != nil {
		return 0, err
	}
	// Avoid resolving tools or even preparing subprocesses on a cache hit.
	runner := sync.OnceValues(func() (func(string) error, error) {
		env := generationSubprocessEnvironment(input.projectDir)
		bin, err := companion.ORMGen(context.Background(), tool, env)
		return func(stage string) error {
			return ormtool.Sync(bin, input.projectDir, dialect, source, stage, env)
		}, err
	})
	return cache.generateReports(input.projectDir, dirs, func(dir string) error {
		run, err := runner()
		if err != nil {
			return err
		}
		return run(dir)
	})
}

type reportCache struct {
	dir    string
	schema [32]byte
}

// reportCacheFor invalidates the session on connection, migration or SQLite file changes.
func reportCacheFor(tool ormtool.Generator, session, root, app, dialect, source string) (reportCache, error) {
	if session == "" {
		return reportCache{}, nil
	}
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%s\x00%s\x00%s\x00", tool.Module(), root, app, dialect)
	// Generation reads project configuration from these files. Their metadata
	// invalidates a changed connection without storing or hashing credentials.
	for _, name := range []string{".env", ".env.example"} {
		info, err := os.Stat(filepath.Join(root, name))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return reportCache{}, err
		}
		fmt.Fprintf(h, "%s:%d:%d;", name, info.Size(), info.ModTime().UnixNano())
	}
	if dialect == "sqlite" {
		path := source
		if !filepath.IsAbs(path) {
			path = filepath.Join(root, path)
		}
		for _, file := range []string{path, path + "-wal"} {
			info, err := os.Stat(file)
			if os.IsNotExist(err) && file != path {
				continue
			}
			if err != nil {
				return reportCache{}, err
			}
			fmt.Fprintf(h, "%d:%d;", info.Size(), info.ModTime().UnixNano())
		}
	}
	base := filepath.Join(root, "migrations")
	err := filepath.WalkDir(base, func(path string, file fs.DirEntry, err error) error {
		if path == base && os.IsNotExist(err) {
			return nil
		}
		if err != nil || !file.Type().IsRegular() {
			return err
		}
		info, err := file.Info()
		if err != nil {
			return err
		}
		fmt.Fprintf(h, "%s:%d:%d;", path, info.Size(), info.ModTime().UnixNano())
		return nil
	})
	return reportCache{dir: session, schema: [32]byte(h.Sum(nil))}, err
}

// generateReports isolates recursive schema sync from unrelated descendants and
// editable models. A failed query in any package leaves every binding intact.
func (cache reportCache) generateReports(root string, dirs []string, syncPackage func(string) error) (int, error) {
	var changes []reportChange
	for _, dir := range dirs {
		change, err := cache.stageReport(filepath.Join(root, dir), syncPackage)
		if err != nil {
			return 0, fmt.Errorf("sync ORM reports in %s: %w", dir, err)
		}
		if change.path != "" {
			changes = append(changes, change)
		}
	}
	written := 0
	for _, change := range changes {
		if !bytes.Equal(change.before, change.after) {
			if err := change.publish(); err != nil {
				return written, err
			}
			written++
		}
		if change.stamp != "" {
			// A missing or interrupted stamp costs only another sync.
			_ = os.WriteFile(change.stamp, change.sum, 0600)
		}
	}
	return written, nil
}

type reportChange struct {
	path, stamp        string
	before, after, sum []byte
}

// stageReport checks the exact source snapshot passed to ormgen, so a concurrent
// edit cannot accidentally be marked current when the subprocess finishes.
func (cache reportCache) stageReport(dir string, syncPackage func(string) error) (reportChange, error) {
	change := reportChange{path: filepath.Join(dir, "queries_gen.go")}
	files, err := os.ReadDir(dir)
	if err != nil {
		return change, err
	}
	inputs := make(map[string][]byte)
	h := sha256.New()
	h.Write(cache.schema[:])
	for _, file := range files {
		name := file.Name()
		if file.IsDir() || !(strings.HasSuffix(name, ".go") || strings.HasSuffix(name, ".sql")) {
			continue
		}
		if !file.Type().IsRegular() {
			return change, fmt.Errorf("expected regular file %s", name)
		}
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return change, err
		}
		inputs[name] = data
		if name == "queries_gen.go" {
			change.before = data
			continue
		}
		fmt.Fprintf(h, "%s\x00%d:", name, len(data))
		h.Write(data)
	}
	if cache.dir != "" {
		change.stamp = ormtool.StampPath(cache.dir, dir)
		if old, err := os.ReadFile(change.stamp); err == nil && change.before != nil {
			output := sha256.Sum256(change.before)
			if bytes.Equal(old, append(h.Sum(nil), output[:]...)) {
				return reportChange{}, nil
			}
		}
	}
	tmp, err := os.MkdirTemp("", "forj-reports-*")
	if err != nil {
		return change, err
	}
	defer os.RemoveAll(tmp)
	stage := filepath.Join(tmp, filepath.Base(dir))
	if err := os.Mkdir(stage, 0700); err != nil {
		return change, err
	}
	for name, data := range inputs {
		if err := os.WriteFile(filepath.Join(stage, name), data, 0600); err != nil {
			return change, err
		}
	}
	if err := syncPackage(stage); err != nil {
		return change, err
	}
	change.after, err = os.ReadFile(filepath.Join(stage, "queries_gen.go"))
	if os.IsNotExist(err) {
		err = nil
	}
	output := sha256.Sum256(change.after)
	change.sum = append(h.Sum(nil), output[:]...)
	return change, err
}

// publish avoids partial Go files and protects edits made while sqlc was running.
func (c reportChange) publish() error {
	current, err := os.ReadFile(c.path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if (err == nil) != (c.before != nil) || !bytes.Equal(current, c.before) {
		return fmt.Errorf("%s changed during generation", c.path)
	}
	if c.after == nil {
		return os.Remove(c.path)
	}
	f, err := os.CreateTemp(filepath.Dir(c.path), ".forj-sql-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, writeErr := f.Write(c.after)
	if err := errors.Join(writeErr, f.Chmod(0644), f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), c.path)
}

// reportDirectories scans each directory once. A previous binding keeps the
// package eligible after its final SQL source is removed.
func reportDirectories(root string, library dbscaffold.Library) ([]string, error) {
	info, err := os.Lstat(filepath.Join(root, "internal"))
	if os.IsNotExist(err) || (err == nil && !info.IsDir()) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var dirs []string
	var visit func(string) error
	visit = func(dir string) error {
		path := filepath.Join(root, dir)
		entries, err := os.ReadDir(path)
		if err != nil {
			return err
		}
		var goFiles []string
		hasSQL := false
		for _, file := range entries {
			if strings.HasSuffix(file.Name(), ".go") && !strings.HasSuffix(file.Name(), "_test.go") && file.Type().IsRegular() {
				goFiles = append(goFiles, file.Name())
			}
			hasSQL = hasSQL || filepath.Ext(file.Name()) == ".sql"
			if file.Name() == "go.mod" {
				return nil
			}
		}
		// A standalone sqlc package may have both Go files and -- name:
		// comments. Only ORM models give those comments meaning here.
		models := false
		if hasSQL {
			for _, name := range goFiles {
				if name == "queries_gen.go" || name == "store_gen.go" {
					continue
				}
				data, err := os.ReadFile(filepath.Join(path, name))
				if err != nil {
					return err
				}
				if bytes.Contains(data, []byte("TableName")) {
					models = true
					break
				}
			}
		}
		selected := false
		for _, file := range entries {
			name := file.Name()
			if file.IsDir() {
				if name != "vendor" && name != "testdata" && !strings.HasPrefix(name, ".") && !strings.HasPrefix(name, "_") {
					if err := visit(filepath.Join(dir, name)); err != nil {
						return err
					}
				}
				continue
			}
			if selected || !file.Type().IsRegular() || (name != "queries_gen.go" && filepath.Ext(name) != ".sql") {
				continue
			}
			data, err := reportInput(filepath.Join(path, name), models || name == "queries_gen.go")
			if err != nil {
				return err
			}
			if name == "queries_gen.go" {
				statement := bytes.Contains(data, []byte("orm.SQLStatement{")) ||
					(library.Unified() && bytes.Contains(data, []byte("query.SQLStatement{")))
				selected = statement && bytes.HasPrefix(data, []byte("// Code generated by ormgen."))
			} else {
				first, _, _ := bytes.Cut(data, []byte("\n"))
				directive := string(bytes.TrimSpace(first))
				selected = directive == "-- orm:queries" ||
					(library.Unified() && directive == "-- query:group") ||
					(models && bytes.Contains(data, []byte("-- name:")))
			}
			if selected {
				dirs = append(dirs, dir)
			}
		}
		return nil
	}
	err = visit("internal")
	return dirs, err
}

// reportInput limits reads of unrelated SQL dumps to ormgen's standalone directive window.
func reportInput(path string, full bool) ([]byte, error) {
	if full {
		return os.ReadFile(path)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, 256))
}

// reportDatabase follows the App's default connection and driver-specific SQLite path.
func reportDatabase(env generationEnvironment, app string) (string, string, error) {
	get := func(key string) string {
		if app != "" && app != project.DefaultAppName {
			if value := env.Get(project.AppEnvironmentPrefix(app)+"_"+key, ""); value != "" {
				return value
			}
		}
		return env.Get(key, "")
	}
	name := strings.ToLower(strings.TrimSpace(get("DB_DEFAULT")))
	value := func(key string) string {
		if name != "" && name != "default" {
			if v := get("DB_" + str.Of(name).Snake().ToUpper().String() + "_" + key); v != "" {
				return v
			}
		}
		return get("DB_" + key)
	}
	driver := strings.ToLower(strings.TrimSpace(value("DRIVER")))
	dsn := strings.TrimSpace(value("DSN"))
	database := value("DATABASE")
	switch driver {
	case "", "sqlite", "sqlite3":
		if dsn == "" {
			dsn = value("SQLITE_DATABASE")
		}
		if dsn == "" {
			dsn = database
		}
		if dsn == "" {
			if name == "" || name == "default" {
				name = "app"
			}
			dsn = filepath.Join("_data", "sqlite", name+".db")
		}
		if strings.HasPrefix(dsn, "file:") {
			u, err := url.Parse(dsn)
			if err != nil || u.Host != "" || u.Query().Get("mode") == "memory" {
				return "", "", fmt.Errorf("ormgen requires a local file-backed SQLite database")
			}
			dsn = u.Path
			if len(dsn) > 2 && dsn[0] == '/' && filepath.VolumeName(dsn[1:]) != "" {
				dsn = dsn[1:]
			}
			if dsn == "" {
				dsn, err = url.PathUnescape(u.Opaque)
				if err != nil {
					return "", "", fmt.Errorf("invalid SQLite file path")
				}
			}
		} else {
			// The SQLite driver strips options from plain paths before opening them.
			dsn, _, _ = strings.Cut(dsn, "?")
		}
		if dsn == "" || dsn == ":memory:" {
			return "", "", fmt.Errorf("ormgen requires a file-backed SQLite database")
		}
		return "sqlite", dsn, nil
	case "mysql", "mariadb":
		driver = "mysql"
	case "postgres", "postgresql":
		driver = "postgres"
	default:
		return "", "", fmt.Errorf("unsupported ORM driver %q", driver)
	}
	if dsn != "" {
		return driver, dsn, nil
	}
	host, port, user, pass := value("HOST"), value("PORT"), value("USERNAME"), value("PASSWORD")
	if host == "" || port == "" || user == "" || database == "" {
		return "", "", fmt.Errorf("missing default %s connection settings for ormgen", driver)
	}
	if driver == "mysql" {
		return driver, fmt.Sprintf("%s:%s@tcp(%s:%s)/%s?charset=utf8mb4&parseTime=True&loc=UTC&time_zone=%%27%%2B00%%3A00%%27", user, pass, host, port, database), nil
	}
	return driver, fmt.Sprintf("host=%s user=%s password=%s dbname=%s port=%s sslmode=disable TimeZone=UTC", host, user, pass, database, port), nil
}

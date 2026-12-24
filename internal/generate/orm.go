package generate

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"goforj.dev/internal/ormtool"
	"goforj.dev/project"
	"goforj.dev/str/v3"
)

// syncDevReports joins the resource generation phase before Wire and compilation.
// ormgen owns statement discovery, schema checks and removal of stale methods.
func syncDevReports(input generationInput, app string) (int, error) {
	dirs, err := reportDirectories(input.projectDir)
	if err != nil || len(dirs) == 0 {
		return 0, err
	}
	dialect, source, err := reportDatabase(input.environment, app)
	if err != nil {
		return 0, err
	}
	env := generationSubprocessEnvironment(input.projectDir)
	if err := ormtool.Download(env); err != nil {
		return 0, err
	}
	return generateReports(input.projectDir, dirs, func(dir string) error {
		return ormtool.Run(input.projectDir, dialect, source, env, "sync", "-native", "-driver", dialect, "-dir", dir)
	})
}

// generateReports isolates recursive schema sync from unrelated descendants and
// editable models. A failed query in any package leaves every binding intact.
func generateReports(root string, dirs []string, syncPackage func(string) error) (int, error) {
	tmp, err := os.MkdirTemp("", "forj-reports-*")
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(tmp)
	var changes []reportChange
	for i, dir := range dirs {
		stage := filepath.Join(tmp, fmt.Sprint(i), filepath.Base(dir))
		change, err := stageReport(filepath.Join(root, dir), stage, syncPackage)
		if err != nil {
			return 0, fmt.Errorf("sync ORM reports in %s: %w", dir, err)
		}
		if !bytes.Equal(change.before, change.after) {
			changes = append(changes, change)
		}
	}
	for i, change := range changes {
		if err := change.publish(); err != nil {
			return i, err
		}
	}
	return len(changes), nil
}

type reportChange struct {
	path          string
	before, after []byte
}

// stageReport keeps the package basename for SQL-only packages with no Go declaration.
func stageReport(dir, stage string, syncPackage func(string) error) (reportChange, error) {
	change := reportChange{path: filepath.Join(dir, "queries_gen.go")}
	if err := os.MkdirAll(stage, 0700); err != nil {
		return change, err
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		return change, err
	}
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
		if name == "queries_gen.go" {
			change.before = data
		}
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
func reportDirectories(root string) ([]string, error) {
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
				selected = bytes.HasPrefix(data, []byte("// Code generated by ormgen.")) && bytes.Contains(data, []byte("orm.SQLStatement{"))
			} else {
				first, _, _ := bytes.Cut(data, []byte("\n"))
				selected = string(bytes.TrimSpace(first)) == "-- orm:queries" || (models && bytes.Contains(data, []byte("-- name:")))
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

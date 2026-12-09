// Package migrationfile maintains the Go catalog compiled into a generated App.
package migrationfile

import (
	"bytes"
	"errors"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/goforj/str/v2"
	"github.com/rogpeppe/go-internal/lockedfile"
)

// basename describes the timestamped identity persisted in the history table.
var basename = regexp.MustCompile(`^[0-9]{4}_[0-9]{2}_[0-9]{2}_[0-9]{6}_[a-z0-9][a-z0-9_]*$`)

// segment permits stream names that can form a Go import path.
var segment = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)

// ID returns the timestamped history name of a Go migration source.
func ID(filename string) (string, bool) {
	id, ok := strings.CutSuffix(filename, ".go")
	if !ok || strings.HasSuffix(id, "_test") {
		return "", false
	}
	if !basename.MatchString(id) {
		return "", false
	}
	if original, escaped := strings.CutSuffix(id, "_"); escaped && reservedSuffix(original) {
		return original, true
	}
	return id, true
}

// reservedSuffix identifies names that Go would exclude from ordinary builds.
func reservedSuffix(id string) bool {
	suffix := id[strings.LastIndexByte(id, '_')+1:]
	switch suffix {
	case "test",
		"aix", "android", "darwin", "dragonfly", "freebsd", "hurd", "illumos", "ios", "js", "linux", "nacl", "netbsd", "openbsd", "plan9", "solaris", "wasip1", "windows", "zos",
		"386", "amd64", "amd64p32", "arm", "armbe", "arm64", "arm64be", "loong64", "mips", "mipsle", "mips64", "mips64le", "mips64p32", "mips64p32le", "ppc", "ppc64", "ppc64le", "riscv", "riscv64", "s390", "s390x", "sparc", "sparc64", "wasm":
		return true
	}
	return false
}

// filename keeps reserved Go suffixes portable while preserving the recorded migration name.
func filename(id string) string {
	if reservedSuffix(id) {
		return id + "_.go"
	}
	return id + ".go"
}

// Create scaffolds one user-owned migration and publishes its catalog entry.
func Create(root, module, app, connection, id, typeName string) (string, error) {
	if !basename.MatchString(id) || !token.IsExported(typeName) || !token.IsIdentifier(typeName) || !segment.MatchString(app) || !segment.MatchString(connection) {
		return "", fmt.Errorf("invalid migration name or stream: %q %q %q", id, app, connection)
	}
	if strings.HasSuffix(id, "_") {
		return "", fmt.Errorf("migration name cannot end with an underscore")
	}
	dir := filepath.Join(root, app, connection)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", err
	}
	unlock, err := lockCatalog(root)
	if err != nil {
		return "", err
	}
	defer unlock()
	path := filepath.Join(dir, filename(id))
	src := fmt.Sprintf(`package migrations

import "github.com/goforj/goforj/schema"

// %[1]s owns the %[2]s migration.
type %[1]s struct{}

// Up applies %[2]s.
func (%[1]s) Up(s *schema.Editor) {
	// Add the schema changes to apply when this migration runs.
	// s.CreateTable("widgets", schema.ID("id"))
}

// Down reverses %[2]s.
func (%[1]s) Down(s *schema.Editor) {
	// Undo the changes from Up in reverse order.
	// s.DropTable("widgets")
}
`, typeName, id)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return "", err
	}
	_, err = f.WriteString(src)
	closeErr := f.Close()
	if err == nil {
		err = closeErr
	}
	if err == nil {
		err = syncCatalog(root, module)
	}
	if err != nil {
		os.Remove(path)
		return "", err
	}
	return path, nil
}

// Sync regenerates the catalog after creation, removal, or App stream relocation.
func Sync(root, module string) error {
	if _, err := os.Stat(root); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	unlock, err := lockCatalog(root)
	if err != nil {
		return err
	}
	defer unlock()
	return syncCatalog(root, module)
}

// lockCatalog serializes source creation and catalog publication across concurrent maker commands.
func lockCatalog(root string) (func(), error) {
	dir := filepath.Join(filepath.Dir(root), "_data", "forj")
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, err
	}
	return lockedfile.MutexAt(filepath.Join(dir, "migration_catalog.lock")).Lock()
}

// syncCatalog publishes the index after its caller has acquired the project lock.
func syncCatalog(root, module string) error {
	// CLI-only Projects can author migrations before adding the database component.
	if _, err := os.Stat(filepath.Join(root, "migrations.go")); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	var entries []string
	imports := map[string]string{}
	usedAliases := map[string]bool{"registerTyped": true, "migrationPlan": true}
	types := map[string]bool{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		id, ok := ID(d.Name())
		if d.IsDir() || !ok {
			return nil
		}
		if d.Name() != filename(id) {
			return fmt.Errorf("rename %s to %s so Go compiles the migration on every platform", path, filename(id))
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		parts := strings.Split(rel, "/")
		if len(parts) != 3 || !segment.MatchString(parts[0]) || !segment.MatchString(parts[1]) {
			return fmt.Errorf("invalid migration path %s: place the file under migrations/<app>/<connection>/", rel)
		}
		app, conn := parts[0], parts[1]
		typeName, err := migrationType(path)
		if err != nil {
			return err
		}
		dir := filepath.ToSlash(filepath.Dir(rel))
		if types[dir+"/"+typeName] {
			return fmt.Errorf("duplicate migration type %s in %s", typeName, dir)
		}
		types[dir+"/"+typeName] = true
		alias := imports[dir]
		if alias == "" {
			alias = streamAlias(app, conn, usedAliases)
			usedAliases[alias] = true
			imports[dir] = alias
		}
		typeName = alias + "." + typeName
		entries = append(entries, fmt.Sprintf("registerTyped(%q,%q,%q,%q,&%s{})", app, conn, id, rel, typeName))
		return nil
	})
	if err != nil {
		return err
	}
	path := filepath.Join(root, "migration_catalog_gen.go")
	if len(entries) == 0 {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	var buf bytes.Buffer
	buf.WriteString("// Code generated by GoForj. DO NOT EDIT.\npackage migrations\n")
	buf.WriteString("import (\n")
	var lines []string
	for dir, alias := range imports {
		lines = append(lines, fmt.Sprintf("%s %q\n", alias, module+"/migrations/"+dir))
	}
	sort.Strings(lines)
	buf.WriteString(strings.Join(lines, ""))
	buf.WriteString(")\n")
	fmt.Fprintf(&buf, "// init registers the migrations compiled into this App.\nfunc init(){\n%s\n}\n", strings.Join(entries, "\n"))
	data, err := format.Source(buf.Bytes())
	if err != nil {
		return err
	}
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, data) {
		return nil
	}
	f, err := os.CreateTemp(root, ".catalog-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = f.Chmod(0644); err == nil {
		_, err = f.Write(data)
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}

// streamAlias names the App and connection at each call site. Streams are visited in lexical path order.
func streamAlias(app, connection string, used map[string]bool) string {
	base := str.Of(app).Camel().String() + str.Of(connection).Pascal().String()
	if !token.IsIdentifier(base) {
		base = "stream" + base
	}
	alias := base
	for n := 2; used[alias]; n++ {
		alias = fmt.Sprintf("%s_%d", base, n)
	}
	return alias
}

// migrationType uses the Up receiver so authors can rename a type without maintaining generator metadata.
func migrationType(path string) (string, error) {
	file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
	if err != nil {
		return "", err
	}
	typeName := ""
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "Up" || fn.Recv == nil {
			continue
		}
		receiver := fn.Recv.List[0].Type
		if ptr, ok := receiver.(*ast.StarExpr); ok {
			receiver = ptr.X
		}
		name, ok := receiver.(*ast.Ident)
		if !ok || !name.IsExported() || typeName != "" {
			return "", fmt.Errorf("%s needs one exported migration type with Up", path)
		}
		typeName = name.Name
	}
	if typeName == "" {
		return "", fmt.Errorf("%s has no migration with Up", path)
	}
	return typeName, nil
}

// Remove deletes matching Go migrations and republishes the catalog.
func Remove(root, module, dir, name string, preview bool) ([]string, error) {
	rel, err := filepath.Rel(root, dir)
	if err != nil || !filepath.IsLocal(rel) || !segment.MatchString(name) {
		return nil, fmt.Errorf("invalid migration removal: %s/%s", dir, name)
	}
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	unlock, err := lockCatalog(root)
	if err != nil {
		return nil, err
	}
	defer unlock()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, entry := range entries {
		file := entry.Name()
		id, typed := ID(file)
		match := typed && id[len("2006_01_02_150405_"):] == name
		if entry.Type().IsRegular() && match {
			paths = append(paths, filepath.Join(dir, file))
		}
	}
	if preview || len(paths) == 0 {
		return paths, nil
	}
	trash, err := os.MkdirTemp(dir, ".remove-migration-")
	if err != nil {
		return nil, err
	}
	// Moving aside first keeps the original files and modes available if catalog regeneration fails.
	var moved []string
	for _, path := range paths {
		if err = os.Rename(path, filepath.Join(trash, filepath.Base(path)+".bak")); err != nil {
			break
		}
		moved = append(moved, path)
	}
	if err == nil {
		err = syncCatalog(root, module)
	}
	if err != nil {
		for _, path := range moved {
			err = errors.Join(err, os.Rename(filepath.Join(trash, filepath.Base(path)+".bak"), path))
		}
		return nil, errors.Join(err, os.Remove(trash))
	}
	return paths, os.RemoveAll(trash)
}

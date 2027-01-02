// Package migrationfile maintains the Go catalog compiled into a generated App.
package migrationfile

import (
	"bytes"
	"errors"
	"fmt"
	"go/ast"
	"go/build/constraint"
	"go/format"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/rogpeppe/go-internal/lockedfile"
	"goforj.dev/internal/dbscaffold"
	"goforj.dev/internal/migrationpath"
	"goforj.dev/str/v3"
)

// segment permits stream names that can form a Go import path.
var segment = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)

// ID returns the timestamped history name of a Go migration source.
func ID(filename string) (string, bool) { return migrationpath.ID(filename) }

// Create scaffolds a self-registering migration and links its connection stream.
func Create(root, module, app, connection, id, typeName string) (string, error) {
	if _, ok := ID(migrationpath.Filename(id)); !ok || !token.IsExported(typeName) || !token.IsIdentifier(typeName) || !segment.MatchString(app) || !segment.MatchString(connection) {
		return "", fmt.Errorf("invalid migration name or stream: %q %q %q", id, app, connection)
	}
	if typeName == "Migrations" {
		return "", fmt.Errorf("Migrations is reserved for the connection stream; choose another migration name")
	}
	if strings.HasSuffix(id, "_") {
		return "", fmt.Errorf("migration name cannot end with an underscore")
	}
	dir := filepath.Join(root, filepath.FromSlash(migrationpath.Directory(app, connection)))
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", err
	}
	unlock, err := lockCatalog(root)
	if err != nil {
		return "", err
	}
	defer unlock()
	library, err := dbscaffold.Detect(filepath.Dir(root), dbscaffold.Standalone)
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, migrationpath.Filename(id))
	src := fmt.Sprintf(`package migrations

import %[3]q

// init includes this migration in its connection stream.
func init() { Migrations.Add(%[1]s{}) }

// %[1]s owns the %[2]s migration.
type %[1]s struct{}

// Up applies %[2]s.
func (%[1]s) Up(s *schema.Editor) {
	// New table
	// s.CreateTable("widgets",
	//     schema.ID("id"),
	//     schema.Text("name"),
	// )

	// Existing table: s.AddColumn("widgets", schema.Text("label").Nullable())
}

// Down reverses %[2]s.
func (%[1]s) Down(s *schema.Editor) {
	// New table: s.DropTable("widgets")
	// Existing table: s.DropColumn("widgets", "label")
}
`, typeName, id, library.Schema())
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
		err = syncCatalog(root, module, dir)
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
	return syncCatalog(root, module, "")
}

// lockCatalog serializes source creation and catalog publication across concurrent maker commands.
func lockCatalog(root string) (func(), error) {
	dir := filepath.Join(filepath.Dir(root), "_data", "forj")
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, err
	}
	return lockedfile.MutexAt(filepath.Join(dir, "migration_catalog.lock")).Lock()
}

// syncCatalog publishes stream declarations and the App catalog under the project lock.
// Before database commands exist, the maker still validates the package it is creating.
func syncCatalog(root, module, createdDir string) error {
	_, err := os.Stat(filepath.Join(root, "migrations.go"))
	withCommands := err == nil
	scanDir := root
	if !withCommands {
		if !os.IsNotExist(err) {
			return err
		}
		if createdDir == "" {
			return nil
		}
		scanDir = createdDir
	}
	library, err := dbscaffold.Detect(filepath.Dir(root), dbscaffold.Standalone)
	if err != nil {
		return err
	}
	var entries []string
	imports := map[string]string{}
	usedAliases := map[string]bool{"registry": true, "migrate": true, "migrationPlan": true}
	types := map[string]bool{}
	err = filepath.WalkDir(scanDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		id, ok := ID(d.Name())
		if d.IsDir() || (!ok && d.Name() != streamFile) {
			return nil
		}
		if ok && d.Name() != migrationpath.Filename(id) {
			return fmt.Errorf("rename %s to %s so Go compiles the migration on every platform", path, migrationpath.Filename(id))
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		parts := strings.Split(rel, "/")
		if len(parts) != 3 {
			return fmt.Errorf("invalid migration path %s: place the file under migrations/<app>/<connection>/", rel)
		}
		app, conn := migrationpath.Stream(parts[0], parts[1])
		if !segment.MatchString(app) || !segment.MatchString(conn) {
			return fmt.Errorf("invalid migration stream directory %s", rel)
		}
		dir := parts[0] + "/" + parts[1]
		if want := migrationpath.Directory(app, conn); dir != want {
			return fmt.Errorf("move migrations/%s to migrations/%s so the catalog can import the stream", dir, want)
		}
		if ok {
			typeName, err := migrationType(path, library)
			if err != nil {
				return err
			}
			if types[dir+"/"+typeName] {
				return fmt.Errorf("duplicate migration type %s in %s", typeName, dir)
			}
			types[dir+"/"+typeName] = true
		} else {
			file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
			if err != nil {
				return err
			}
			if err := checkMigrationImports(path, file, library); err != nil {
				return err
			}
		}
		if _, exists := imports[dir]; !exists {
			alias := streamAlias(app, conn, usedAliases)
			usedAliases[alias] = true
			imports[dir] = alias
			entries = append(entries, fmt.Sprintf("%q: &%s.Migrations,", app+"/"+conn, alias))
		}
		return nil
	})
	if err != nil {
		return err
	}
	for dir := range imports {
		if err := writeGenerated(filepath.Join(root, dir, streamFile), []byte(fmt.Sprintf(streamSource, library.Migrate()))); err != nil {
			return err
		}
	}
	if !withCommands {
		return nil
	}
	path := filepath.Join(root, "migration_catalog_gen.go")
	var buf bytes.Buffer
	buf.WriteString("// Code generated by GoForj. DO NOT EDIT.\npackage migrations\n")
	buf.WriteString("import (\n")
	lines := []string{strconv.Quote(library.Migrate()) + "\n"}
	for dir, alias := range imports {
		lines = append(lines, fmt.Sprintf("%s %q\n", alias, module+"/migrations/"+dir))
	}
	sort.Strings(lines)
	buf.WriteString(strings.Join(lines, ""))
	buf.WriteString(")\n")
	fmt.Fprintf(&buf, "// registry links each App and connection to its compiled migration package.\nvar registry = migrate.Catalog{\n%s\n}\n", strings.Join(entries, "\n"))
	data, err := format.Source(buf.Bytes())
	if err != nil {
		return err
	}
	return writeGenerated(path, data)
}

// streamFile keeps the package importable even after its last migration is removed.
const streamFile = "migration_stream_gen.go"

// streamSource declares the set referenced by every migration in the package.
const streamSource = `// Code generated by GoForj. DO NOT EDIT.
package migrations

import %q

// Migrations holds the migrations compiled into this connection stream.
var Migrations migrate.Set
`

// writeGenerated preserves unchanged files and publishes replacements atomically.
func writeGenerated(path string, data []byte) error {
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, data) {
		return nil
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".catalog-*")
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

// checkMigrationImports prevents a partially moved stream from losing its compatible Set or Editor.
func checkMigrationImports(path string, file *ast.File, library dbscaffold.Library) error {
	for _, imp := range file.Imports {
		if imp.Name != nil && imp.Name.Name == "_" {
			continue
		}
		name, _ := strconv.Unquote(imp.Path.Value)
		var want string
		switch name {
		case dbscaffold.Standalone.Schema(), dbscaffold.Database.Schema():
			want = library.Schema()
		case dbscaffold.Standalone.Migrate(), dbscaffold.Database.Migrate():
			want = library.Migrate()
		default:
			continue
		}
		if name != want {
			return fmt.Errorf("%s imports %s but the Project expects %s, align the migration imports before regenerating", path, name, want)
		}
	}
	return nil
}

// migrationType catches duplicate receivers and unregistered files during render or creation.
func migrationType(path string, library dbscaffold.Library) (string, error) {
	file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution|parser.ParseComments)
	if err != nil {
		return "", err
	}
	if err := checkMigrationImports(path, file, library); err != nil {
		return "", err
	}
	// All builds of the App must see the same migration history.
	for _, group := range file.Comments {
		if group.Pos() >= file.Package {
			break
		}
		for _, comment := range group.List {
			if constraint.IsGoBuild(comment.Text) || constraint.IsPlusBuild(comment.Text) {
				return "", fmt.Errorf("%s: move build constraints to a helper; the migration must be included in every build", path)
			}
		}
	}
	for _, imp := range file.Imports {
		if name, _ := strconv.Unquote(imp.Path.Value); name == "C" {
			return "", fmt.Errorf("%s: move the cgo import to a helper; the migration must be included in every build", path)
		}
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
	registered := false
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "init" || fn.Recv != nil || fn.Body == nil {
			continue
		}
		for _, stmt := range fn.Body.List {
			expr, ok := stmt.(*ast.ExprStmt)
			if !ok {
				continue
			}
			call, ok := expr.X.(*ast.CallExpr)
			if !ok || len(call.Args) != 1 || !isSetAdd(call.Fun) {
				continue
			}
			if registered {
				return "", fmt.Errorf("%s: call Migrations.Add only once", path)
			}
			registered = true
		}
	}
	if registered {
		return typeName, nil
	}
	return "", fmt.Errorf("%s: register %s by calling Migrations.Add directly in init", path, typeName)
}

// isSetAdd recognizes the stream registration supplied by the migration maker.
func isSetAdd(expr ast.Expr) bool {
	sel, ok := expr.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Add" {
		return false
	}
	set, ok := sel.X.(*ast.Ident)
	return ok && set.Name == "Migrations"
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
	// Preview is a point-in-time directory listing. Taking the writer lock would create Project files.
	if !preview {
		unlock, err := lockCatalog(root)
		if err != nil {
			return nil, err
		}
		defer unlock()
	}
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
		err = syncCatalog(root, module, "")
	}
	if err != nil {
		for _, path := range moved {
			err = errors.Join(err, os.Rename(filepath.Join(trash, filepath.Base(path)+".bak"), path))
		}
		return nil, errors.Join(err, os.Remove(trash))
	}
	return paths, os.RemoveAll(trash)
}

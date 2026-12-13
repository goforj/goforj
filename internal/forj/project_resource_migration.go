package forj

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/pmezard/go-difflib/difflib"
	"goforj.dev/command"
	"goforj.dev/internal/generate"
	"goforj.dev/internal/logger"
	"goforj.dev/internal/projectlayout"
	"goforj.dev/internal/projectupgrade"
	"goforj.dev/project"
	"golang.org/x/mod/modfile"
)

// ResourceMigrationCmd plans and applies a validated Project resource layout migration.
type ResourceMigrationCmd struct {
	Apply   bool
	Diff    bool
	Recover bool
}

// Define registers migration as a native command so it can repair a Project with stale App binaries.
func (c *ResourceMigrationCmd) Define(cmd *command.Command) {
	cmd.Name("resources:migrate")
	cmd.Summary("Migrate a Project to the internal resource namespace")
	cmd.Flag(&c.Apply).Help("Apply the validated migration. Without this flag, print the plan only.")
	cmd.Flag(&c.Diff).Help("Show the source diff for the validated migration.")
	cmd.Flag(&c.Recover).Help("Roll back an interrupted resource layout migration.")
}

// Run keeps dry runs read-only and requires an explicit option before publication.
func (cmd *ResourceMigrationCmd) Run() error {
	if cmd.Recover && (cmd.Apply || cmd.Diff) {
		return fmt.Errorf("--recover cannot be combined with --apply or --diff")
	}
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	if cmd.Recover {
		return recoverResourceMigration(root)
	}
	return migrateResourceLayout(root, cmd.Apply, cmd.Diff, os.Stdout)
}

// migrateResourceLayout verifies the whole candidate before publishing source changes.
func migrateResourceLayout(root string, apply, diff bool, output io.Writer) error {
	config, err := project.LoadProjectConfigAt(root)
	if err != nil {
		return err
	}
	needsMoves, err := generate.ResourceMigrationNeeded(root, config.ResourceLayout)
	if err != nil {
		return err
	}
	configOnly := config.ResourceLayout.Namespaced()
	if !needsMoves {
		if err := validateResourceMigrationWiring(root, config); err != nil {
			return err
		}
	}
	if !needsMoves && !configOnly {
		updates, err := resourceMigrationMakerUpdates(root, *config, false)
		if err != nil {
			return err
		}
		if len(updates) == 0 {
			_, err := fmt.Fprintln(output, "Project already uses internal/resources.")
			return err
		}
	}

	staging, err := os.MkdirTemp("", "goforj-resource-migration-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	initial, err := copyResourceMigrationInputs(root, staging, configOnly)
	if err != nil {
		return err
	}
	stagedConfig, err := project.LoadProjectConfigAt(staging)
	if err != nil {
		return err
	}
	if stagedConfig.ResourceLayout != config.ResourceLayout {
		return fmt.Errorf("Project layout changed while staging the migration; rerun the plan")
	}
	changed, err := stageResourceMigration(staging, *stagedConfig)
	if err != nil {
		return err
	}
	if len(changed) == 0 {
		_, err := fmt.Fprintln(output, "Project already uses internal/resources.")
		return err
	}
	validation := "Staged configuration checked."
	verify := func(live *os.Root) error {
		if err := generate.ValidateResourceLayout(live.Name(), config.ResourceLayout); err != nil {
			return err
		}
		return validateResourceMigrationWiring(live.Name(), config)
	}
	if !configOnly {
		if err := validateStagedResources(root, staging, changed); err != nil {
			return err
		}
		validation = "Staged build and test compilation passed."
		verify = func(live *os.Root) error {
			return verifyResourceMigrationInputs(live, initial)
		}
	}

	changes, err := resourceMigrationChanges(staging, initial, changed)
	if err != nil {
		return err
	}
	if diff {
		if err := writeResourceMigrationDiff(output, root, staging, changes); err != nil {
			return err
		}
	}
	for _, change := range changes {
		operation := "Update"
		if !change.Before.Exists {
			operation = "Add"
		} else if !change.After.Exists {
			operation = "Remove"
		}
		if _, err := fmt.Fprintf(output, "%s %s\n", operation, change.Path); err != nil {
			return err
		}
	}
	if !apply {
		_, err := fmt.Fprintf(output, "%s Run forj resources:migrate --apply to publish these changes.\n", validation)
		return err
	}
	if err := publishResourceMigration(root, staging, changes, verify); err != nil {
		return err
	}
	_, err = fmt.Fprintln(output, "Project now uses internal/resources.")
	return err
}

// writeResourceMigrationDiff shows the exact validated source changes before publication.
func writeResourceMigrationDiff(output io.Writer, root, stage string, changes []resourceMigrationChange) error {
	beforeRoot, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer beforeRoot.Close()
	afterRoot, err := os.OpenRoot(stage)
	if err != nil {
		return err
	}
	defer afterRoot.Close()
	for _, change := range changes {
		var before, after bytes.Buffer
		previous, err := captureResourceMigrationFile(beforeRoot, change.Path, &before)
		if err != nil {
			return err
		}
		candidate, err := captureResourceMigrationFile(afterRoot, change.Path, &after)
		if err != nil {
			return err
		}
		if previous != change.Before || candidate.Exists != change.After.Exists || candidate.Digest != change.After.Digest {
			return fmt.Errorf("%s changed while preparing the migration diff; rerun the plan", change.Path)
		}
		from, to := "/dev/null", "/dev/null"
		if previous.Exists {
			from = "a/" + filepath.ToSlash(change.Path)
		}
		if candidate.Exists {
			to = "b/" + filepath.ToSlash(change.Path)
		}
		if err := difflib.WriteUnifiedDiff(output, difflib.UnifiedDiff{
			A: slices.Collect(strings.Lines(before.String())), B: slices.Collect(strings.Lines(after.String())),
			FromFile: from, ToFile: to, Context: 3,
		}); err != nil {
			return err
		}
	}
	return nil
}

// copyResourceMigrationInputs limits marker cleanup to its only publication input.
func copyResourceMigrationInputs(root, stage string, configOnly bool) (map[string]resourceMigrationFile, error) {
	if !configOnly {
		return copyResourceMigrationProject(root, stage)
	}
	source, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer source.Close()
	const name = ".goforj.yml"
	state, err := copyResourceMigrationFile(source, name, filepath.Join(stage, name))
	if err != nil {
		return nil, err
	}
	return map[string]resourceMigrationFile{name: state}, nil
}

// copyResourceMigrationProject isolates staged tooling and records original bytes without retaining a second in-memory tree.
func copyResourceMigrationProject(root, stage string) (map[string]resourceMigrationFile, error) {
	source, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer source.Close()
	initial := map[string]resourceMigrationFile{}
	err = walkResourceMigrationProject(source, func(name string, entry fs.DirEntry) error {
		local := filepath.FromSlash(name)
		destination := filepath.Join(stage, local)
		if entry.IsDir() {
			return os.MkdirAll(destination, 0o700)
		}
		state, err := copyResourceMigrationFile(source, local, destination)
		if err != nil {
			return fmt.Errorf("stage %s: %w", name, err)
		}
		initial[local] = state
		return nil
	})
	return initial, err
}

// walkResourceMigrationProject applies the same input boundary to staging and prepublication verification.
func walkResourceMigrationProject(root *os.Root, visit func(string, fs.DirEntry) error) error {
	files := projectupgrade.InspectionFS(root)
	return fs.WalkDir(files, ".", func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			if name == "storage" || name == "_data" || name == "bin" {
				if err := validateMigrationDataDirectory(files, name); err != nil {
					return err
				}
				return fs.SkipDir
			}
			if entry.Name() == ".git" || entry.Name() == "node_modules" || name == project.ResourceMigrationJournal || strings.HasPrefix(name, resourceReservationPrefix) {
				return fs.SkipDir
			}
			return visit(name, entry)
		}
		if entry.Type()&os.ModeSymlink != 0 && strings.HasSuffix(name, ".go") {
			return fmt.Errorf("cannot migrate symlinked Go source %s; replace the link with a regular file before migrating", name)
		}
		if !entry.Type().IsRegular() {
			// Never dereference a Project symlink in staging.
			return nil
		}
		return visit(name, entry)
	})
}

// validateMigrationDataDirectory excludes runtime data and binaries without hiding Go packages from validation.
func validateMigrationDataDirectory(files fs.FS, directory string) error {
	return fs.WalkDir(files, directory, func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !entry.IsDir() && (entry.Name() == "go.mod" || strings.HasSuffix(entry.Name(), ".go")) {
			return fmt.Errorf("cannot migrate while %s is in %s/; move Go source and modules outside the build output or application data directory", name, directory)
		}
		return nil
	})
}

// stageResourceMigration moves exact resource artifacts and reconciles imports in preserved source.
func stageResourceMigration(stage string, config project.Config) (map[string]bool, error) {
	changed := map[string]bool{}
	needsMoves, err := generate.ResourceMigrationNeeded(stage, config.ResourceLayout)
	if err != nil {
		return nil, err
	}
	if config.ResourceLayout != "" {
		if err := removeResourceLayoutMarker(stage); err != nil {
			return nil, err
		}
		changed[".goforj.yml"] = true
		if !needsMoves {
			return changed, nil
		}
	}
	movedDeclarations := map[string]map[string]string{}
	var artifacts []generate.ResourceArtifact
	if needsMoves {
		artifacts = generate.ResourceArtifacts()
	}
	databaseScaffoldMoved := false
	for _, artifact := range artifacts {
		old := filepath.FromSlash(artifact.Flat)
		next := filepath.FromSlash(artifact.Namespaced)
		before := filepath.Join(stage, old)
		content, err := os.ReadFile(before)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !generate.IsLegacyResourceArtifact(artifact.Flat, content) {
			continue
		}
		family := filepath.Base(filepath.Dir(old))
		if filepath.Ext(old) == ".go" && !strings.HasSuffix(old, "_test.go") {
			if movedDeclarations[family] == nil {
				movedDeclarations[family] = map[string]string{}
			}
			if family == "database" && artifact.Template != "" {
				databaseScaffoldMoved = true
			}
			destination := config.GoModuleName + "/" + project.ResourcePackagePath(family)
			if err := collectResourceDeclarations(old, content, destination, movedDeclarations[family]); err != nil {
				return nil, err
			}
		}
		if err := stageResourceMove(stage, old, next); err != nil {
			return nil, err
		}
		if family == "events" && filepath.Base(next) == "README.md" {
			if err := refreshMigratedEventReadme(filepath.Join(stage, next), artifact.Template, config); err != nil {
				return nil, err
			}
		}
		changed[old], changed[next] = true, true
	}

	if movedDeclarations["mail"] != nil && project.ProjectComponents(&config).Auth {
		if err := stageAuthResourceMove(stage, config, changed); err != nil {
			return nil, err
		}
		if changed[filepath.Join("internal", "mail", "auth_delivery.go")] {
			for _, name := range []string{"AuthDelivery", "NewAuthDelivery"} {
				movedDeclarations["mail"][name] = config.GoModuleName + "/internal/auth"
			}
		}
	}
	moves, err := resourceImportMoves(stage, config.GoModuleName, movedDeclarations)
	if err != nil {
		return nil, err
	}
	databaseMoved := changed[filepath.Join("internal", "database", "connections.go")]
	eventBusPath := project.ResourcePackagePath("events")
	if err := filepath.WalkDir(stage, func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			if name != stage && migrationIgnoresGoDirectory(entry.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".go") {
			return nil
		}
		relative, err := filepath.Rel(stage, name)
		if err != nil {
			return err
		}
		source, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		dir := filepath.ToSlash(filepath.Dir(relative))
		var samePackageNames map[string]string
		if family, legacy := strings.CutPrefix(dir, "internal/"); legacy {
			samePackageNames = movedDeclarations[family]
		}
		updated := source
		if dir == eventBusPath && changed[relative] {
			updated, err = renameMigratedEventPackage(relative, source)
			if err != nil {
				return err
			}
		}
		if len(moves) > 0 {
			updated, err = rewriteResourceImports(relative, updated, moves, samePackageNames)
			if err != nil {
				return err
			}
		}
		if databaseMoved {
			updated = migrateMakerDatabaseStub(filepath.ToSlash(relative), updated)
		}
		if !bytes.Equal(source, updated) {
			if err := os.WriteFile(name, updated, 0o600); err != nil {
				return err
			}
			changed[relative] = true
		}
		return nil
	}); err != nil {
		return nil, err
	}

	if err := validateResourceMigrationWiring(stage, &config); err != nil {
		return nil, err
	}
	if err := refreshResourceMigrationMakers(stage, config, changed, needsMoves); err != nil {
		return nil, err
	}
	if databaseMoved && databaseScaffoldMoved {
		if err := restoreMigratedDatabaseAccessors(stage, changed); err != nil {
			return nil, err
		}
	}
	return changed, nil
}

// validateResourceMigrationWiring stops publication when framework providers still depend on an unresolved flat package.
func validateResourceMigrationWiring(root string, config *project.Config) error {
	filesystem, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer filesystem.Close()
	files := projectupgrade.InspectionFS(filesystem)
	dirs := slices.Clone(config.Dev.WirePaths)
	for _, app := range projectlayout.RuntimeApps(root, config) {
		dir, err := filepath.Rel(root, projectlayout.WireDir(root, app))
		if err != nil {
			return err
		}
		dirs = append(dirs, dir)
	}
	sort.Strings(dirs)
	flat := make(map[string]bool)
	for _, artifact := range generate.ResourceArtifacts() {
		flat[config.GoModuleName+"/"+filepath.ToSlash(filepath.Dir(artifact.Flat))] = true
	}
	for _, dir := range slices.Compact(dirs) {
		if !filepath.IsLocal(dir) || dir == "." {
			return fmt.Errorf("Wire path must stay inside the Project: %q", dir)
		}
		for _, provider := range []string{"inject_db.go", "inject_managers.go"} {
			name := filepath.ToSlash(filepath.Join(dir, provider))
			source, err := fs.ReadFile(files, name)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return err
			}
			if !generate.IsLegacyResourceArtifact(name, source) {
				continue
			}
			file, err := parser.ParseFile(token.NewFileSet(), name, source, parser.ImportsOnly)
			if err != nil {
				return err
			}
			for _, spec := range file.Imports {
				importPath, err := strconv.Unquote(spec.Path.Value)
				if err != nil {
					return err
				}
				if flat[importPath] {
					return fmt.Errorf("cannot migrate %s: framework wiring imports unresolved flat resource %s", name, importPath)
				}
			}
		}
	}
	return nil
}

// migrationIgnoresGoDirectory preserves vendor and fixture contents excluded from Go package discovery.
func migrationIgnoresGoDirectory(name string) bool {
	return name == "testdata" || name == "vendor" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")
}

// resourceImportMoves routes selectors by the source files that remain or move to a new package.
func resourceImportMoves(stage, module string, declarations map[string]map[string]string) (map[string]resourceImportMove, error) {
	moves := make(map[string]resourceImportMove, len(declarations))
	for _, family := range slices.Sorted(maps.Keys(declarations)) {
		moved := declarations[family]
		legacyDir := legacyResourcePackagePath(family)
		legacy := module + "/" + legacyDir
		target := module + "/" + project.ResourcePackagePath(family)
		move := resourceImportMove{splitNames: map[string]string{}}
		entries, err := os.ReadDir(filepath.Join(stage, filepath.FromSlash(legacyDir)))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		for _, entry := range entries {
			if !entry.Type().IsRegular() || !strings.HasSuffix(entry.Name(), ".go") || strings.HasSuffix(entry.Name(), "_test.go") {
				continue
			}
			target = legacy
			name := filepath.Join(filepath.FromSlash(legacyDir), entry.Name())
			source, err := os.ReadFile(filepath.Join(stage, name))
			if err != nil {
				return nil, err
			}
			file, err := parser.ParseFile(token.NewFileSet(), name, source, 0)
			if err != nil {
				return nil, err
			}
			for _, declaration := range slices.Sorted(maps.Keys(file.Scope.Objects)) {
				if moved[declaration] != "" {
					return nil, fmt.Errorf("%s: %s is also declared in a moved file; separate the declarations before migrating", name, declaration)
				}
			}
			if hasResourcePackageInitialization(file) {
				return nil, fmt.Errorf("cannot split %s while %s declares package initialization. Move the initialization to its owning package before migrating", legacy, name)
			}
			move.keepLegacyImport = move.keepLegacyImport || len(file.Imports) > 0
		}
		// The event bus has a different package name, so its selectors need new qualifiers.
		if family == "events" {
			target = legacy
		}
		move.resource = target
		for name, destination := range moved {
			if destination != target {
				move.splitNames[name] = destination
			}
		}
		moves[legacy] = move
	}
	return moves, nil
}

// hasResourcePackageInitialization identifies initialization whose ordering may change when a package is split.
func hasResourcePackageInitialization(file *ast.File) bool {
	for _, declaration := range file.Decls {
		switch node := declaration.(type) {
		case *ast.FuncDecl:
			if node.Recv == nil && node.Name.Name == "init" {
				return true
			}
		case *ast.GenDecl:
			if node.Tok != token.VAR {
				continue
			}
			for _, spec := range node.Specs {
				for _, value := range spec.(*ast.ValueSpec).Values {
					switch expression := value.(type) {
					case *ast.BasicLit:
						continue
					case *ast.Ident:
						switch expression.Name {
						case "true", "false", "nil":
							continue
						}
					}
					return true
				}
			}
		}
	}
	return false
}

// migrateMakerDatabaseStub updates only the known model test fixture path and preserves owner changes.
func migrateMakerDatabaseStub(name string, source []byte) []byte {
	switch name {
	case "internal/makecmd/make_model_mysql_integration_test.go",
		"internal/makecmd/make_model_postgres_integration_test.go",
		"internal/makecmd/make_model_sqlite_integration_test.go":
		return bytes.Replace(source,
			[]byte(`filepath.Join(dir, "internal", "database", "connections.go")`),
			[]byte(`filepath.Join(dir, "internal", "resources", "database", "connections.go")`), 1)
	default:
		return source
	}
}

// renameMigratedEventPackage updates the bus's package clause while preserving owner edits.
func renameMigratedEventPackage(name string, source []byte) ([]byte, error) {
	set := token.NewFileSet()
	file, err := parser.ParseFile(set, name, source, parser.PackageClauseOnly)
	if err != nil {
		return nil, err
	}
	legacy := "events"
	current := project.ResourcePackageName("events")
	switch file.Name.Name {
	case legacy:
	case legacy + "_test":
		current += "_test"
	default:
		return nil, fmt.Errorf("cannot migrate %s: unexpected package %q", name, file.Name.Name)
	}
	start := set.Position(file.Name.Pos()).Offset
	end := set.Position(file.Name.End()).Offset
	return bytes.Join([][]byte{source[:start], []byte(current), source[end:]}, nil), nil
}

// refreshMigratedEventReadme updates package examples while preserving customized READMEs.
func refreshMigratedEventReadme(destination, template string, config project.Config) error {
	content, err := os.ReadFile(destination)
	if err != nil {
		return err
	}
	if !matchesReleasedResourceFile(content, config.GoModuleName, "b97f9897fb544b6a9db1526686067bc7d473e04e7f0a826c18c11dd666ff4f84") {
		return nil
	}
	updated, err := renderResourceMigrationTemplate(template, &config)
	if err != nil {
		return err
	}
	return os.WriteFile(destination, updated, 0o600)
}

// stageResourceMove avoids replacing an existing destination when the Project already owns that path.
func stageResourceMove(stage, old, next string) error {
	target := filepath.Join(stage, next)
	if _, err := os.Lstat(target); err == nil {
		return fmt.Errorf("cannot move %s: %s already exists", old, next)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return err
	}
	return os.Rename(filepath.Join(stage, old), target)
}

// stageAuthResourceMove changes the framework adapter's ownership while preserving an edited legacy adapter on conflict.
func stageAuthResourceMove(stage string, config project.Config, changed map[string]bool) error {
	old := filepath.FromSlash("internal/mail/auth_delivery.go")
	next := filepath.FromSlash("internal/auth/mail_delivery.go")
	content, err := os.ReadFile(filepath.Join(stage, old))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	template := "internal/auth/mail_delivery.go.tmpl"
	if !matchesReleasedResourceFile(content, config.GoModuleName, "5812ab488bead45a96a900cafb46f38661db1d3651a75c78375f04d4c4197153") {
		return fmt.Errorf("cannot move customized %s automatically; reconcile its auth adapter before migrating", old)
	}
	updated, err := renderResourceMigrationTemplate(template, &config)
	if err != nil {
		return err
	}
	if err := stageResourceMove(stage, old, next); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(stage, next), updated, 0o600); err != nil {
		return err
	}
	changed[old], changed[next] = true, true
	return nil
}

// renderResourceMigrationTemplate executes a single layout-sensitive template without applying unrelated renderer defaults.
func renderResourceMigrationTemplate(name string, config *project.Config) ([]byte, error) {
	source, err := templatesFS.ReadFile(name)
	if err != nil {
		return nil, err
	}
	parsed, err := parseProjectTemplate(name, source)
	if err != nil {
		return nil, err
	}
	var content bytes.Buffer
	if err := parsed.Execute(&content, config); err != nil {
		return nil, err
	}
	return maybeFormatGoSource(strings.TrimSuffix(name, ".tmpl"), content.Bytes())
}

// refreshResourceMigrationMakers updates the maker contracts that cannot be expressed as Go import changes.
func refreshResourceMigrationMakers(stage string, config project.Config, changed map[string]bool, needsMoves bool) error {
	updates, err := resourceMigrationMakerUpdates(stage, config, needsMoves)
	if err != nil {
		return err
	}
	for name, content := range updates {
		if err := os.WriteFile(filepath.Join(stage, name), content, 0o600); err != nil {
			return err
		}
		changed[name] = true
	}
	return nil
}

// resourceMigrationMakerUpdates checks known flat-layout makers without scanning unrelated Project files.
func resourceMigrationMakerUpdates(root string, config project.Config, needsMoves bool) (map[string][]byte, error) {
	// Match the last flat-layout release before replacing renderer-owned code.
	makers := []struct{ name, digest string }{
		{"generator_helpers.go", "f22661a54c35a0ed2c395a38ac88a0521d015775f834610a4f6e49ccf3fa0c33"},
		{"make_command_cmd.go", "8fb2a4140aa102c113545192122655f6a6aad220052958d7589da83bf0441377"},
		{"make_controller_cmd.go", "12530b090155276f73b7a6369d4ca5f2bab27997f285ca699bb91986142fabd9"},
		{"make_event_cmd.go", "f25c2899e59146c9e5441cf4ab8ff254cac8f1a4bff6bc2aa48cc5524ae8411a"},
		{"make_job_cmd.go", "d0a359a2a7327df0e5901770155afe99115395d47b03bc602d0b7563e42ad247"},
		{"make_model_cmd.go", "b5a73dde721ef9352b89d3d25aa2935f3024f8c10049d8af775371a098395396"},
		{"make_schedule_cmd.go", "966ef8f4cc5087adf3f8c97350717d450ae8182db802dcd3b29e4633e42a01f8"},
		{"make_subscriber_cmd.go", "85432e7d40b26f94aa0120a714d0c9956369d76a96655079f8965f4baa2563ec"},
		{"job.tmpl", "6757d10536c992310ca405de34453cdef706b5901dfde2e07de43e1c1812cf63"},
	}
	source, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer source.Close()
	dir := filepath.Join("internal", "makecmd")
	info, err := source.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, nil
	}
	files := projectupgrade.InspectionFS(source)
	updates := make(map[string][]byte)
	for _, maker := range makers {
		relative := filepath.Join(dir, maker.name)
		info, err := source.Lstat(relative)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			continue
		}
		old, err := fs.ReadFile(files, filepath.ToSlash(relative))
		if err != nil {
			return nil, err
		}
		historical := matchesReleasedResourceFile(old, config.GoModuleName, maker.digest)
		if !historical && !needsMoves {
			continue
		}
		// Flat-layout migrations must produce the historical project-local package before a full render retires it.
		template := "legacy/makecmd/" + maker.name
		var expected []byte
		if maker.name == "job.tmpl" {
			expected, err = templatesFS.ReadFile(template)
		} else {
			expected, err = renderResourceMigrationTemplate(template+".tmpl", &config)
		}
		if err != nil {
			return nil, err
		}
		if bytes.Equal(old, expected) {
			continue
		}
		if !historical {
			if maker.name == "job.tmpl" {
				return nil, fmt.Errorf("cannot migrate customized %s; reconcile the maker template first", relative)
			}
			return nil, fmt.Errorf("cannot reconcile %s; rerender with GoForj v0.44.1 and review the file before migrating", relative)
		}
		updates[relative] = expected
	}
	return updates, nil
}

// matchesReleasedResourceFile checks known GoForj v0.44.1 output independently of the Project module name.
func matchesReleasedResourceFile(source []byte, moduleName, digest string) bool {
	source = bytes.ReplaceAll(source, []byte("\r\n"), []byte("\n"))
	for _, suffix := range []string{"/internal/resources/database", "/internal/database", "/internal/auth"} {
		target := suffix
		if suffix == "/internal/resources/database" {
			target = "/internal/database"
		}
		source = bytes.ReplaceAll(source, []byte(moduleName+suffix), []byte("example.invalid/project"+target))
	}
	// The real module path can sort in a different position than the reference import.
	if formatted, err := format.Source(source); err == nil {
		source = formatted
	}
	return fmt.Sprintf("%x", sha256.Sum256(source)) == digest
}

// removeResourceLayoutMarker retires a historical marker within the staged migration.
func removeResourceLayoutMarker(stage string) error {
	name := filepath.Join(stage, ".goforj.yml")
	source, err := os.ReadFile(name)
	if err != nil {
		return err
	}
	updated, err := removeResourceLayoutYAML(source)
	if err != nil {
		return err
	}
	if err := os.WriteFile(name, updated, 0o600); err != nil {
		return err
	}
	_, err = project.LoadProjectConfigAt(stage)
	return err
}

// validateStagedResources builds the migrated tree with the Project's own module declarations.
func validateStagedResources(root, stage string, changed map[string]bool) error {
	// Go compares workspace paths against the physical command directory.
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		return err
	}
	stage, err = filepath.EvalSymlinks(stage)
	if err != nil {
		return err
	}
	modules, err := stagedResourceModules(stage)
	if err != nil {
		return err
	}
	for _, module := range modules {
		if err := stageRelativeModuleReplacements(root, stage, module); err != nil {
			return err
		}
	}
	workspace, err := stageResourceWorkspace(root, stage)
	if err != nil {
		return err
	}
	config, err := project.LoadProjectConfigAt(stage)
	if err != nil {
		return err
	}
	if err := generate.ValidateResourceLayout(stage, config.ResourceLayout); err != nil {
		return err
	}
	renderer := NewProjectRenderer(logger.NewSilentLogger())
	if err := renderer.beginRenderInvocation(stage); err != nil {
		return err
	}
	for _, dir := range config.Dev.WirePaths {
		if !filepath.IsLocal(dir) || dir == "." {
			return fmt.Errorf("Wire path must stay inside the Project: %q", dir)
		}
	}
	renderer.config = config
	if err := renderer.ensureFrontendDistPlaceholder(); err != nil {
		return fmt.Errorf("prepare staged frontend embeds: %w", err)
	}
	// Source imports were rewritten in existing derived outputs. Rebuild the
	// graph before compilation so preserved owner providers are type-checked.
	wireDirs := renderer.wireGenerateDirs()
	if len(wireDirs) != 0 {
		renderer.wire.env = resourceMigrationGoEnvironment(workspace[stage])
		if err := renderer.runWireGenerate(); err != nil {
			return fmt.Errorf("validate staged Wire graph: %w", err)
		}
		for _, dir := range wireDirs {
			changed[filepath.Join(dir, "wire_gen.go")] = true
		}
	}
	directories := make(map[string]bool, len(modules)+len(workspace))
	for _, module := range modules {
		directories[filepath.Join(stage, module)] = true
	}
	for directory := range workspace {
		directories[directory] = true
	}
	for _, directory := range slices.Sorted(maps.Keys(directories)) {
		workspaceFile := workspace[directory]
		// The null output keeps single-main workspace modules from emitting executables in their checkouts.
		commands := [][]string{{"build", "-mod=readonly", "-o", os.DevNull, "./..."}, {"test", "-mod=readonly", "-c", "-o", os.DevNull, "./..."}}
		if workspaceFile == "" {
			// A standalone tidy cannot resolve dependencies supplied only by go.work.
			commands = append([][]string{{"mod", "tidy", "-diff"}}, commands...)
		}
		label := directory
		if relative, err := filepath.Rel(stage, directory); err == nil && filepath.IsLocal(relative) {
			label = relative
		}
		for _, arguments := range commands {
			command := exec.Command("go", arguments...)
			command.Dir = directory
			command.Env = resourceMigrationGoEnvironment(workspaceFile)
			if output, err := command.CombinedOutput(); err != nil {
				return fmt.Errorf("validate migrated module %s with go %s: %w\n%s", label, strings.Join(arguments, " "), err, output)
			}
		}
	}
	return nil
}

// restoreMigratedDatabaseAccessors completes a released scaffold that was checked out without its derived source.
func restoreMigratedDatabaseAccessors(stage string, changed map[string]bool) error {
	name := filepath.FromSlash(generate.DatabaseConnectionsPath)
	if _, err := os.Lstat(filepath.Join(stage, name)); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := generate.RestoreDatabaseAccessors(stage); err != nil {
		return fmt.Errorf("restore missing database accessors: %w", err)
	}
	changed[name] = true
	return nil
}

// resourceMigrationGoEnvironment selects the staged Project workspace and ignores ambient overlays.
func resourceMigrationGoEnvironment(workspaceFile string) []string {
	if workspaceFile == "" {
		workspaceFile = "off"
	}
	return append(os.Environ(), "GOWORK="+workspaceFile)
}

// stageResourceWorkspace keeps Go's workspace writes inside staging and preserves its dependency resolution.
func stageResourceWorkspace(root, stage string) (map[string]string, error) {
	if os.Getenv("GOWORK") == "off" {
		return nil, nil
	}
	name := filepath.Join(stage, "go.work")
	source, err := os.ReadFile(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	work, err := modfile.ParseWork("go.work", source, nil)
	if err != nil {
		return nil, err
	}
	members := make(map[string]string, len(work.Use))
	for _, use := range append([]*modfile.Use(nil), work.Use...) {
		target := stagedResourceDependency(root, stage, root, use.Path)
		members[target] = name
		if filepath.ToSlash(target) != use.Path {
			modulePath := use.ModulePath
			if err := work.DropUse(use.Path); err != nil {
				return nil, err
			}
			if err := work.AddUse(filepath.ToSlash(target), modulePath); err != nil {
				return nil, err
			}
		}
	}
	for _, replace := range append([]*modfile.Replace(nil), work.Replace...) {
		if replace.New.Version != "" {
			continue
		}
		target := stagedResourceDependency(root, stage, root, replace.New.Path)
		if err := work.AddReplace(replace.Old.Path, replace.Old.Version, filepath.ToSlash(target), ""); err != nil {
			return nil, err
		}
	}
	work.Cleanup()
	return members, os.WriteFile(name, modfile.Format(work.Syntax), 0o600)
}

// stagedResourceDependency keeps local dependencies on the staged tree while retaining external dependencies.
func stagedResourceDependency(root, stage, directory, name string) string {
	target := filepath.FromSlash(name)
	if !filepath.IsAbs(target) {
		target = filepath.Join(directory, target)
	}
	if physical, err := filepath.EvalSymlinks(target); err == nil {
		target = physical
	}
	if relative, err := filepath.Rel(root, target); err == nil && filepath.IsLocal(relative) {
		return filepath.Join(stage, relative)
	}
	return target
}

// stagedResourceModules finds Go modules whose source must compile before publication.
func stagedResourceModules(stage string) ([]string, error) {
	var modules []string
	err := filepath.WalkDir(stage, func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() && name != stage && migrationIgnoresGoDirectory(entry.Name()) {
			return filepath.SkipDir
		}
		if entry.Type().IsRegular() && entry.Name() == "go.mod" {
			relative, err := filepath.Rel(stage, filepath.Dir(name))
			if err != nil {
				return err
			}
			modules = append(modules, relative)
		}
		return nil
	})
	sort.Strings(modules)
	if err == nil && (len(modules) == 0 || modules[0] != ".") {
		return nil, fmt.Errorf("resource migration requires a Project go.mod")
	}
	return modules, err
}

// stageRelativeModuleReplacements prepares module metadata for Go tooling without changing the live Project.
func stageRelativeModuleReplacements(root, stage, moduleDir string) error {
	directory := filepath.Join(stage, moduleDir)
	checksums := filepath.Join(directory, "go.sum")
	if source, err := os.ReadFile(checksums); err == nil {
		normalized := bytes.ReplaceAll(source, []byte("\r\n"), []byte("\n"))
		if !bytes.Equal(source, normalized) {
			if err := os.WriteFile(checksums, normalized, 0o600); err != nil {
				return err
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	name := filepath.Join(directory, "go.mod")
	source, err := os.ReadFile(name)
	if err != nil {
		return err
	}
	module, err := modfile.Parse("go.mod", source, nil)
	if err != nil {
		return err
	}
	changed := bytes.Contains(source, []byte("\r\n"))
	for _, replacement := range append([]*modfile.Replace(nil), module.Replace...) {
		if replacement.New.Version != "" {
			continue
		}
		target := stagedResourceDependency(root, stage, filepath.Join(root, moduleDir), replacement.New.Path)
		if filepath.ToSlash(target) == replacement.New.Path {
			continue
		}
		if err := module.AddReplace(replacement.Old.Path, replacement.Old.Version, filepath.ToSlash(target), ""); err != nil {
			return err
		}
		changed = true
	}
	if !changed {
		return nil
	}
	source, err = module.Format()
	if err != nil {
		return err
	}
	return os.WriteFile(name, source, 0o600)
}

// resourceMigrationOrder publishes the identity after all source operations.
func resourceMigrationOrder(paths map[string]bool) []string {
	names := make([]string, 0, len(paths))
	for name := range paths {
		if name != ".goforj.yml" {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return append(names, ".goforj.yml")
}

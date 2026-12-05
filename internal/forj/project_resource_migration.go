package forj

import (
	"bytes"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/goforj/goforj/internal/generate"
	"github.com/goforj/goforj/internal/logger"
	"github.com/goforj/goforj/internal/projectupgrade"
	"github.com/goforj/goforj/project"
	"golang.org/x/mod/modfile"
)

// ResourceMigrationCmd plans and applies a validated Project resource layout migration.
type ResourceMigrationCmd struct {
	Apply   bool `help:"Apply the validated migration. Without this flag, print the plan only."`
	Recover bool `help:"Roll back an interrupted resource layout migration."`
}

// Signature registers migration as a native command so it can repair a Project with stale App binaries.
func (*ResourceMigrationCmd) Signature() string {
	return `name:"resources:migrate" help:"Migrate a Project to the internal resource namespace"`
}

// Run keeps dry runs read-only and requires an explicit option before publication.
func (cmd *ResourceMigrationCmd) Run() error {
	if cmd.Apply && cmd.Recover {
		return fmt.Errorf("--apply and --recover are mutually exclusive")
	}
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	if cmd.Recover {
		return recoverResourceMigration(root)
	}
	return migrateResourceLayout(root, cmd.Apply, os.Stdout)
}

// migrateResourceLayout verifies the whole candidate before advancing the recorded layout.
func migrateResourceLayout(root string, apply bool, output io.Writer) error {
	config, err := project.LoadProjectConfigAt(root)
	if err != nil {
		return err
	}
	if err := generate.ValidateResourceLayout(root, config.ResourceLayout); err != nil {
		return err
	}
	if config.ResourceLayout.Namespaced() {
		_, err := fmt.Fprintln(output, "Project already uses internal/resources.")
		return err
	}
	staging, err := os.MkdirTemp("", "goforj-resource-migration-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	initial, err := copyResourceMigrationProject(root, staging)
	if err != nil {
		return err
	}
	changed, err := stageResourceMigration(staging, *config)
	if err != nil {
		return err
	}
	if err := validateStagedResources(root, staging, changed); err != nil {
		return err
	}

	changes, err := resourceMigrationChanges(staging, initial, changed)
	if err != nil {
		return err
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
		_, err := fmt.Fprintln(output, "Staged build passed. Run forj resources:migrate --apply to publish these changes.")
		return err
	}
	if err := publishResourceMigration(root, staging, changes); err != nil {
		return err
	}
	_, err = fmt.Fprintln(output, "Project now uses internal/resources.")
	return err
}

// copyResourceMigrationProject isolates staged tooling and records original bytes without retaining a second in-memory tree.
func copyResourceMigrationProject(root, stage string) (map[string]resourceMigrationFile, error) {
	source, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer source.Close()
	initial := map[string]resourceMigrationFile{}
	err = fs.WalkDir(projectupgrade.InspectionFS(source), ".", func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			if entry.Name() == ".git" || entry.Name() == "node_modules" || name == project.ResourceMigrationJournal || name == "storage" {
				return fs.SkipDir
			}
			return os.MkdirAll(filepath.Join(stage, filepath.FromSlash(name)), 0o700)
		}
		if !entry.Type().IsRegular() {
			// Never dereference a Project symlink in staging.
			return nil
		}
		local := filepath.FromSlash(name)
		state, err := copyResourceMigrationFile(source, local, filepath.Join(stage, local))
		if err != nil {
			return fmt.Errorf("stage %s: %w", name, err)
		}
		initial[local] = state
		return nil
	})
	return initial, err
}

// stageResourceMigration moves exact resource artifacts and reconciles imports in preserved source.
func stageResourceMigration(stage string, config project.Config) (map[string]bool, error) {
	changed := map[string]bool{}
	movedFamilies := map[string]bool{}
	eventNames := map[string]bool{}
	selected := generate.GenerationSelectionFromComponents(project.ProjectComponents(&config))
	enabled := map[string]bool{}
	for _, output := range generate.OutputPaths(selected, project.FlatResourceLayout) {
		enabled[filepath.ToSlash(filepath.Dir(output))] = true
	}
	for _, artifact := range generate.ResourceArtifacts() {
		if !enabled[filepath.ToSlash(filepath.Dir(artifact.Flat))] {
			continue
		}
		old := filepath.FromSlash(artifact.Flat)
		next := filepath.FromSlash(artifact.Namespaced)
		before := filepath.Join(stage, old)
		info, err := os.Stat(before)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("cannot migrate %s: expected a regular file", old)
		}
		family := filepath.Base(filepath.Dir(old))
		movedFamilies[family] = true
		if family == "events" && filepath.Ext(old) == ".go" && !strings.HasSuffix(old, "_test.go") {
			content, err := os.ReadFile(before)
			if err != nil {
				return nil, err
			}
			if err := collectResourceDeclarations(old, content, eventNames); err != nil {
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

	families := make([]string, 0, len(movedFamilies))
	for family := range movedFamilies {
		families = append(families, family)
	}
	moves := resourceImportMoves(config.GoModuleName, families, eventNames)
	if movedFamilies["mail"] && project.ProjectComponents(&config).Auth {
		if err := stageAuthResourceMove(stage, config, changed); err != nil {
			return nil, err
		}
	}
	legacyEventPath := project.FlatResourceLayout.PackagePath("events")
	eventBusPath := project.NamespacedResourceLayout.PackagePath("events")
	if err := filepath.WalkDir(stage, func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() || !strings.HasSuffix(name, ".go") {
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
		fallback := ""
		if dir == legacyEventPath {
			fallback = config.GoModuleName + "/" + eventBusPath
		}
		updated := source
		if dir == eventBusPath && changed[relative] {
			updated, err = renameMigratedEventPackage(relative, source)
			if err != nil {
				return err
			}
		}
		updated, err = rewriteResourceImports(relative, updated, moves, fallback, eventNames)
		if err != nil {
			return err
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

	if err := refreshResourceMigrationMakers(stage, config, changed); err != nil {
		return nil, err
	}
	if err := writeResourceLayoutMarker(stage); err != nil {
		return nil, err
	}
	changed[".goforj.yml"] = true
	return changed, nil
}

// renameMigratedEventPackage updates the bus's package clause while preserving owner edits.
func renameMigratedEventPackage(name string, source []byte) ([]byte, error) {
	set := token.NewFileSet()
	file, err := parser.ParseFile(set, name, source, parser.PackageClauseOnly)
	if err != nil {
		return nil, err
	}
	legacy := project.FlatResourceLayout.PackageName("events")
	current := project.NamespacedResourceLayout.PackageName("events")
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
	expected, err := renderResourceMigrationTemplate(template, &config)
	if err != nil || !bytes.Equal(content, expected) {
		return err
	}
	config.ResourceLayout = project.NamespacedResourceLayout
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
	expected, err := renderResourceMigrationTemplate(template, &config)
	if err != nil {
		return err
	}
	if !bytes.Equal(content, expected) {
		return fmt.Errorf("cannot move customized %s automatically; reconcile its auth adapter before migrating", old)
	}
	config.ResourceLayout = project.NamespacedResourceLayout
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
func refreshResourceMigrationMakers(stage string, config project.Config, changed map[string]bool) error {
	makers := []string{
		"generator_helpers.go", "make_command_cmd.go", "make_controller_cmd.go", "make_event_cmd.go",
		"make_job_cmd.go", "make_model_cmd.go", "make_schedule_cmd.go", "make_subscriber_cmd.go",
	}
	for _, name := range makers {
		relative := filepath.Join("internal", "makecmd", name)
		target := filepath.Join(stage, relative)
		info, err := os.Stat(target)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		old, err := os.ReadFile(target)
		if err != nil {
			return err
		}
		// The maker templates are renderer-owned. Compare the exact target layout
		// baseline before replacing anything that may be an owner customization.
		wantConfig := config
		wantConfig.ResourceLayout = project.NamespacedResourceLayout
		template := filepath.ToSlash(relative) + ".tmpl"
		expected, err := renderResourceMigrationTemplate(template, &wantConfig)
		if err != nil {
			return err
		}
		if bytes.Equal(old, expected) {
			continue
		}
		baseline, err := renderResourceMigrationTemplate(template, &config)
		if err != nil {
			return err
		}
		moves := resourceImportMoves(config.GoModuleName, []string{"database"}, nil)
		rewritten, err := rewriteResourceImports(relative, baseline, moves, "", nil)
		if err != nil {
			return err
		}
		if !bytes.Equal(old, baseline) && !bytes.Equal(old, rewritten) {
			return fmt.Errorf("cannot reconcile %s with the resource layout; run forj render with the flat layout and review the file before migrating", relative)
		}
		if err := os.WriteFile(target, expected, info.Mode().Perm()); err != nil {
			return err
		}
		changed[relative] = true
	}
	return refreshResourceMigrationJobTemplate(stage, changed)
}

// refreshResourceMigrationJobTemplate keeps the maker and its embedded template on the same contract.
func refreshResourceMigrationJobTemplate(stage string, changed map[string]bool) error {
	name := filepath.Join("internal", "makecmd", "job.tmpl")
	current, err := os.ReadFile(filepath.Join(stage, name))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	template, err := templatesFS.ReadFile(filepath.ToSlash(name))
	if err != nil {
		return err
	}
	if bytes.Equal(current, template) {
		return nil
	}
	baseline := bytes.Replace(template, []byte(`{{if .QueueImportPath}}{{.QueueImportPath}}{{else}}{{.ModulePath}}/internal/queues{{end}}`), []byte(`{{.ModulePath}}/internal/queues`), 1)
	if !bytes.Equal(current, baseline) {
		return fmt.Errorf("cannot migrate customized %s; reconcile the maker template first", name)
	}
	if err := os.WriteFile(filepath.Join(stage, name), template, 0o600); err != nil {
		return err
	}
	changed[name] = true
	return nil
}

// writeResourceLayoutMarker edits just the supported top-level identity field.
func writeResourceLayoutMarker(stage string) error {
	name := filepath.Join(stage, ".goforj.yml")
	source, err := os.ReadFile(name)
	if err != nil {
		return err
	}
	updated, err := replaceResourceLayoutYAML(source)
	if err != nil {
		return err
	}
	return os.WriteFile(name, updated, 0o600)
}

// validateStagedResources builds the migrated tree with the Project's own module declarations.
func validateStagedResources(root, stage string, changed map[string]bool) error {
	modules, err := stagedResourceModules(stage)
	if err != nil {
		return err
	}
	for _, module := range modules {
		if err := stageRelativeModuleReplacements(root, stage, module); err != nil {
			return err
		}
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
	renderer.workspace.resourceLayout = config.ResourceLayout
	// Source imports were rewritten in existing derived outputs. Rebuild the
	// graph before compilation so preserved owner providers are type-checked.
	wireDirs := renderer.wireGenerateDirs()
	if len(wireDirs) != 0 {
		renderer.wire.env = migrationGoEnvironment()
		if err := renderer.runWireGenerate(); err != nil {
			return fmt.Errorf("validate staged Wire graph: %w", err)
		}
		for _, dir := range wireDirs {
			changed[filepath.Join(dir, "wire_gen.go")] = true
		}
	}
	for _, module := range modules {
		for _, arguments := range [][]string{{"mod", "tidy", "-diff"}, {"build", "-mod=readonly", "./..."}} {
			command := exec.Command("go", arguments...)
			command.Dir = filepath.Join(stage, module)
			command.Env = migrationGoEnvironment()
			if output, err := command.CombinedOutput(); err != nil {
				return fmt.Errorf("validate migrated module %s with go %s: %w\n%s", module, strings.Join(arguments, " "), err, output)
			}
		}
	}
	return nil
}

// migrationGoEnvironment disables ambient workspace overlays during migration validation.
func migrationGoEnvironment() []string {
	return append(os.Environ(), "GOWORK=off")
}

// stagedResourceModules finds Go modules whose source must compile before publication.
func stagedResourceModules(stage string) ([]string, error) {
	var modules []string
	err := filepath.WalkDir(stage, func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() && entry.Name() == "vendor" {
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

// stageRelativeModuleReplacements resolves local replacements against the real module and maps in-Project paths to staging.
func stageRelativeModuleReplacements(root, stage, moduleDir string) error {
	name := filepath.Join(stage, moduleDir, "go.mod")
	source, err := os.ReadFile(name)
	if err != nil {
		return err
	}
	module, err := modfile.Parse("go.mod", source, nil)
	if err != nil {
		return err
	}
	changed := false
	for _, replacement := range append([]*modfile.Replace(nil), module.Replace...) {
		if replacement.New.Version != "" {
			continue
		}
		target := filepath.FromSlash(replacement.New.Path)
		if !filepath.IsAbs(target) {
			target = filepath.Join(root, moduleDir, target)
		}
		if relative, err := filepath.Rel(root, target); err == nil && filepath.IsLocal(relative) {
			target = filepath.Join(stage, relative)
		}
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

package forj

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/goforj/str/v2"

	"github.com/goforj/goforj/internal/projectlayout"
	"github.com/goforj/goforj/project"
)

// cacheOwnerExcludedPath describes whether an App-owned directory excludes only its package or its complete subtree.
type cacheOwnerExcludedPath struct {
	path        string
	descendants bool
}

// cacheOwnerSource pairs a parsed owner file with its project-relative path.
type cacheOwnerSource struct {
	path string
	file *ast.File
}

// cacheOwnerDependencySearch follows only project packages reachable from one App ownership root.
type cacheOwnerDependencySearch struct {
	workspace         projectRenderWorkspace
	modulePath        string
	excludedPaths     []cacheOwnerExcludedPath
	frameworkPaths    map[string]bool
	checkIngressCache bool
	packageStates     map[string]bool
	pendingPackages   []string
}

// cacheOwnerDependencySearch builds a project-local import search without invoking the Go toolchain.
func (p *ProjectRenderer) cacheOwnerDependencySearch(excludedApps []project.App, frameworkPaths map[string]bool) *cacheOwnerDependencySearch {
	return &cacheOwnerDependencySearch{
		workspace:      p.workspace,
		modulePath:     str.Of(p.config.GoModuleName).Trim().TrimSuffix("/").String(),
		excludedPaths:  cacheOwnerExcludedPaths(excludedApps),
		frameworkPaths: frameworkPaths,
		packageStates:  map[string]bool{},
	}
}

// cacheOwnerExcludedPaths keeps sibling apps outside an additional-app search without hiding additional apps beneath the default app directory.
func cacheOwnerExcludedPaths(apps []project.App) []cacheOwnerExcludedPath {
	paths := make([]cacheOwnerExcludedPath, 0, len(apps)*3)
	for _, app := range apps {
		app = projectlayout.NormalizeApp(app)
		paths = append(paths,
			cacheOwnerExcludedPath{path: filepath.Clean(projectlayout.CommandDir(".", app)), descendants: true},
			cacheOwnerExcludedPath{path: filepath.Clean(projectlayout.WireDir(".", app)), descendants: true},
		)
		paths = append(paths, cacheOwnerExcludedPath{
			path:        filepath.Clean(projectlayout.AppDir(".", app)),
			descendants: app.Name != project.DefaultAppName,
		})
	}
	return paths
}

// find walks one ownership root and the project-local packages imported by its owner source.
func (s *cacheOwnerDependencySearch) find(root string) (string, error) {
	dependency, err := s.scanTree(root)
	if err != nil || dependency != "" {
		return dependency, err
	}
	for len(s.pendingPackages) > 0 {
		logicalDirectory := s.pendingPackages[0]
		s.pendingPackages = s.pendingPackages[1:]
		if visited, tracked := s.packageStates[logicalDirectory]; tracked && visited {
			continue
		}
		s.packageStates[logicalDirectory] = true
		dependency, err = s.scanPackage(logicalDirectory, s.frameworkSourceExcluded)
		if err != nil || dependency != "" {
			return dependency, err
		}
	}
	return "", nil
}

// scanTree checks existing owner source recursively while seeding its project-local import graph.
func (s *cacheOwnerDependencySearch) scanTree(root string) (string, error) {
	physicalRoot := s.workspace.path(root)
	if _, err := os.Stat(physicalRoot); os.IsNotExist(err) {
		return "", nil
	} else if err != nil {
		return "", s.workspace.logicalError(err)
	}
	dependency := ""
	err := filepath.WalkDir(physicalRoot, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !entry.IsDir() {
			return nil
		}
		logical := filepath.Clean(s.workspace.logicalLabel(path))
		if (logical != "." && cacheTransitionSkippedDirectory(entry.Name())) || s.directoryExcluded(logical) {
			return filepath.SkipDir
		}
		s.packageStates[logical] = true
		found, err := s.scanPackage(logical, s.ownerSourceExcluded)
		if err != nil {
			return err
		}
		if found != "" {
			dependency = found
			return fs.SkipAll
		}
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("inspect Cache owner source: %w", s.workspace.logicalError(err))
	}
	return dependency, nil
}

// scanPackage checks owner files together so ingress calls can resolve wrappers declared in another file.
func (s *cacheOwnerDependencySearch) scanPackage(logicalDirectory string, excluded func(string) bool) (string, error) {
	entries, err := os.ReadDir(s.workspace.path(logicalDirectory))
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("inspect Cache owner package %s: %w", logicalDirectory, s.workspace.logicalError(err))
	}
	var files []cacheOwnerSource
	pendingBefore := len(s.pendingPackages)
	for _, entry := range entries {
		logical := filepath.Join(logicalDirectory, entry.Name())
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".go" || excluded(logical) {
			continue
		}
		file, err := s.parseOwnerSource(logical)
		if err != nil {
			return "", err
		}
		if file == nil {
			continue
		}
		if cacheGoFileDependsOnGeneratedAPI(logical, file) {
			return logical, nil
		}
		if s.checkIngressCache {
			files = append(files, cacheOwnerSource{path: logical, file: file})
		}
		for _, imported := range file.Imports {
			importPath, ok := cacheImportPath(imported.Path.Value)
			if !ok {
				continue
			}
			if directory, ok := s.localImportDirectory(importPath); ok {
				s.enqueuePackage(directory)
			}
		}
	}
	if len(s.pendingPackages) > pendingBefore {
		sort.Strings(s.pendingPackages)
	}
	return cacheIngressDependency(files, s.modulePath), nil
}

// parseOwnerSource skips source the framework will regenerate before the next build.
func (s *cacheOwnerDependencySearch) parseOwnerSource(logical string) (*ast.File, error) {
	source, err := os.ReadFile(s.workspace.path(logical))
	if err != nil {
		return nil, fmt.Errorf("read Cache owner source %s: %w", logical, s.workspace.logicalError(err))
	}
	if cacheTransitionGeneratedGoSource(source) {
		return nil, nil
	}
	file, err := parser.ParseFile(token.NewFileSet(), logical, source, 0)
	if err != nil {
		return nil, fmt.Errorf("parse Cache owner source %s: %w", logical, err)
	}
	return file, nil
}

// cacheImportPath decodes both quoted and raw Go import literals after syntax parsing has validated the file.
func cacheImportPath(literal string) (string, bool) {
	importPath, err := strconv.Unquote(literal)
	return importPath, err == nil
}

// localImportDirectory maps imports from the configured module back to safe project-relative directories.
func (s *cacheOwnerDependencySearch) localImportDirectory(importPath string) (string, bool) {
	if s.modulePath == "" {
		return "", false
	}
	if importPath == s.modulePath {
		return ".", true
	}
	prefix := s.modulePath + "/"
	if !strings.HasPrefix(importPath, prefix) {
		return "", false
	}
	directory := filepath.Clean(filepath.FromSlash(strings.TrimPrefix(importPath, prefix)))
	if directory == "." || filepath.IsAbs(directory) || directory == ".." || strings.HasPrefix(directory, ".."+string(filepath.Separator)) {
		return "", false
	}
	return directory, true
}

// enqueuePackage adds a newly reached package once.
func (s *cacheOwnerDependencySearch) enqueuePackage(directory string) {
	if _, tracked := s.packageStates[directory]; tracked {
		return
	}
	s.packageStates[directory] = false
	s.pendingPackages = append(s.pendingPackages, directory)
}

// directoryExcluded identifies recursive App exclusions that can prune a filesystem walk safely.
func (s *cacheOwnerDependencySearch) directoryExcluded(path string) bool {
	for _, excluded := range s.excludedPaths {
		if excluded.descendants && cacheTransitionPathContains(excluded.path, path) {
			return true
		}
	}
	return false
}

// ownerSourceExcluded ignores prospective framework output and source reached only because App ownership directories overlap.
func (s *cacheOwnerDependencySearch) ownerSourceExcluded(path string) bool {
	path = filepath.Clean(path)
	if s.frameworkSourceExcluded(path) {
		return true
	}
	for _, excluded := range s.excludedPaths {
		if !excluded.descendants && filepath.Dir(path) == excluded.path {
			return true
		}
	}
	return false
}

// frameworkSourceExcluded ignores source the prospective renderer replaces before compilation.
func (s *cacheOwnerDependencySearch) frameworkSourceExcluded(path string) bool {
	return s.frameworkPaths[filepath.Clean(path)]
}

// cacheTransitionPathContains reports whether candidate is root or a descendant without string-prefix path ambiguity.
func cacheTransitionPathContains(root string, candidate string) bool {
	relative, err := filepath.Rel(filepath.Clean(root), filepath.Clean(candidate))
	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}

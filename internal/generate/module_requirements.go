package generate

import (
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"goforj.dev/internal/coredeps"
	"golang.org/x/mod/modfile"
	"golang.org/x/mod/semver"
)

// pgxAdapter is the generated import whose requirements can affect an existing fork.
const pgxAdapter = "goforj.dev/orm/plugins/pgx"

// generationModule keeps driver selection and version pinning on the same replacement rules.
type generationModule struct {
	*modfile.File
	required map[string]string
}

// readGenerationModule allows generation in a new Project before its go.mod exists.
func readGenerationModule(projectDir string) (*generationModule, error) {
	path := filepath.Join(projectDir, "go.mod")
	content, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read generated module requirements: %w", err)
	}
	manifest, err := modfile.Parse(path, content, nil)
	if err != nil {
		return nil, fmt.Errorf("parse generated module requirements: %w", err)
	}
	if manifest.Module == nil {
		return nil, fmt.Errorf("parse generated module requirements: module directive is missing")
	}
	required := make(map[string]string, len(manifest.Require))
	for _, requirement := range manifest.Require {
		required[requirement.Mod.Path] = requirement.Mod.Version
	}
	m := &generationModule{File: manifest, required: required}
	if err := m.checkPGXReplacements(); err != nil {
		return nil, err
	}
	return m, nil
}

// replacement leaves unresolved requirements to tidy so Go can apply the owner's version and exclusion rules.
func (m *generationModule) replacement(module string) *modfile.Replace {
	current := m.required[module]
	var fallback *modfile.Replace
	for _, replacement := range m.Replace {
		if replacement.Old.Path != module {
			continue
		}
		if replacement.Old.Version == current || current == "" {
			return replacement
		}
		if replacement.Old.Version == "" {
			fallback = replacement
		}
	}
	return fallback
}

// checkPGXReplacements protects a selected fork even when a Project drops PostgreSQL.
// Tidy can apply the adapter's minimum versions before pruning its unused requirement.
func (m *generationModule) checkPGXReplacements() error {
	if m.required[pgxAdapter] == "" || m.replacement(pgxAdapter) != nil {
		return nil
	}
	// These are the adapter's minimums, independent of later framework upgrades.
	for _, dep := range []struct{ path, minimum string }{
		{"goforj.dev/orm", "v0.14.0"},
		{"github.com/jackc/pgx/v5", "v5.14.1"},
	} {
		fork := m.replacement(dep.path)
		if fork == nil || fork.Old.Version == "" || m.required[dep.path] == "" {
			continue
		}
		if semver.Compare(fork.Old.Version, dep.minimum) < 0 {
			return fmt.Errorf("%s can override the replacement for %s %s. Update the replacement to cover the selected version or run go mod edit -droprequire=%s if the adapter is unused", pgxAdapter, dep.path, fork.Old.Version, pgxAdapter)
		}
	}
	return nil
}

// syncGeneratedModuleRequirements seeds validated imported modules before tidy can resolve an optional driver to its latest release.
func syncGeneratedModuleRequirements(projectDir string, selection GenerationSelection) (bool, error) {
	manifest, err := readGenerationModule(projectDir)
	if err != nil || manifest == nil {
		return false, err
	}
	desired, err := generatedModuleRequirements(projectDir, selection)
	if err != nil {
		return false, err
	}
	changed := false
	for _, module := range desired {
		current := manifest.required[module]
		version := coredeps.MustVersionFor(module)
		if current != "" && semver.Compare(current, version) >= 0 {
			continue
		}
		if manifest.replacement(module) != nil {
			continue
		}
		if err := manifest.AddRequire(module, version); err != nil {
			return false, fmt.Errorf("pin generated module %s: %w", module, err)
		}
		changed = true
	}
	if !changed {
		return false, nil
	}
	formatted, err := manifest.Format()
	if err != nil {
		return false, fmt.Errorf("format generated module requirements: %w", err)
	}
	if _, err := writeGeneratedSource(filepath.Join(projectDir, "go.mod"), formatted); err != nil {
		return false, fmt.Errorf("write generated module requirements: %w", err)
	}
	return true, nil
}

// generatedModuleRequirements limits pins to catalog modules actually imported by the selected generated artifacts.
func generatedModuleRequirements(projectDir string, selection GenerationSelection) ([]string, error) {
	catalog := coredeps.AllPinnedModules()
	modules := make(map[string]bool)
	for _, output := range OutputPaths(selection) {
		if filepath.Ext(output) != ".go" {
			continue
		}
		path := filepath.Join(projectDir, filepath.FromSlash(output))
		content, err := os.ReadFile(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("read generated imports: %w", err)
		}
		source, err := parser.ParseFile(token.NewFileSet(), path, content, parser.ImportsOnly)
		if err != nil {
			return nil, fmt.Errorf("parse generated imports: %w", err)
		}
		for _, spec := range source.Imports {
			importPath, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return nil, fmt.Errorf("parse generated import path: %w", err)
			}
			module := ""
			for candidate := range catalog {
				if len(candidate) > len(module) && (importPath == candidate || strings.HasPrefix(importPath, candidate+"/")) {
					module = candidate
				}
			}
			if module != "" {
				modules[module] = true
			}
		}
	}
	out := make([]string, 0, len(modules))
	for module := range modules {
		out = append(out, module)
	}
	sort.Strings(out)
	return out, nil
}

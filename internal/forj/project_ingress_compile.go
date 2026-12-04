package forj

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// ingressCompilerPosition identifies the source position on a Go compiler diagnostic line.
var ingressCompilerPosition = regexp.MustCompile(`^(.+\.go):[0-9]+(?::[0-9]+)?:\s`)

// compileIngressRemoval checks the active module graph against proposed carrier methods before files are changed.
func (s *cacheOwnerDependencySearch) compileIngressRemoval() (string, error) {
	if _, err := os.Stat(s.workspace.path("go.mod")); os.IsNotExist(err) {
		return "", nil
	} else if err != nil {
		return "", s.workspace.logicalError(err)
	}

	replacements, err := s.ingressWithoutCacheMethods()
	if err != nil || len(replacements) == 0 {
		return "", err
	}
	stage, err := os.MkdirTemp("", "forj-ingress-check-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(stage)

	overlay := struct{ Replace map[string]string }{Replace: make(map[string]string)}
	for path, source := range replacements {
		copyPath := filepath.Join(stage, filepath.Dir(path), filepath.Base(path))
		if err := os.MkdirAll(filepath.Dir(copyPath), 0o700); err != nil {
			return "", err
		}
		if err := os.WriteFile(copyPath, source, 0o600); err != nil {
			return "", err
		}
		overlay.Replace[s.workspace.path(path)] = copyPath
	}
	data, err := json.Marshal(overlay)
	if err != nil {
		return "", err
	}
	overlayPath := filepath.Join(stage, "overlay.json")
	if err := os.WriteFile(overlayPath, data, 0o600); err != nil {
		return "", err
	}
	proposed, err := s.ingressCompileDiagnostics("-overlay=" + overlayPath)
	if err != nil || len(proposed) == 0 {
		return "", err
	}
	current, err := s.ingressCompileDiagnostics()
	if err != nil {
		return "", err
	}
	paths := make([]string, 0, len(proposed))
	for path := range proposed {
		paths = append(paths, path)
	}
	slices.Sort(paths)
	for _, path := range paths {
		if s.directoryExcluded(filepath.Dir(path)) || s.ownerSourceExcluded(path) {
			continue
		}
		source, err := s.workspace.readFile(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return "", err
		}
		if cacheTransitionGeneratedGoSource(source) {
			continue
		}
		for line := range proposed[path] {
			if !current[path][line] {
				return path, nil
			}
		}
	}
	return "", nil
}

// ingressWithoutCacheMethods hides carrier methods while retaining fields that the current Wire output still uses.
func (s *cacheOwnerDependencySearch) ingressWithoutCacheMethods() (map[string][]byte, error) {
	replacements := make(map[string][]byte)
	for _, template := range []string{ingressCommandTemplate, ingressHTTPTemplate, ingressJobTemplate} {
		path := strings.TrimSuffix(template, ".tmpl")
		source, err := s.workspace.readFile(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !bytes.HasPrefix(source, []byte(ingressGeneratedMarker+"\n")) {
			continue
		}
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, path, source, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		changed := false
		for _, declaration := range file.Decls {
			method, ok := declaration.(*ast.FuncDecl)
			if ok && method.Recv != nil && (method.Name.Name == "Cache" || method.Name.Name == "Caches") {
				// Keep the body and imports valid without exposing the original method name.
				method.Name.Name = "forjRemoved" + method.Name.Name
				changed = true
			}
		}
		if changed {
			var replacement bytes.Buffer
			if err := format.Node(&replacement, fset, file); err != nil {
				return nil, err
			}
			replacements[path] = replacement.Bytes()
		}
	}
	return replacements, nil
}

// ingressCompileDiagnostics compiles packages and test packages for export data without running their code.
func (s *cacheOwnerDependencySearch) ingressCompileDiagnostics(flags ...string) (map[string]map[string]bool, error) {
	args := append([]string{"list", "-mod=readonly", "-test", "-export", "-e", "-json=Dir,Error"}, flags...)
	command := exec.Command("go", append(args, "./...")...)
	command.Dir = s.workspace.path()
	output, err := command.Output()
	if err != nil {
		return nil, fmt.Errorf("compile Cache removal preflight: %w", err)
	}
	decoder := json.NewDecoder(bytes.NewReader(output))
	diagnostics := make(map[string]map[string]bool)
	for decoder.More() {
		var entry struct {
			Dir   string
			Error *struct{ Err string }
		}
		if err := decoder.Decode(&entry); err != nil {
			return nil, fmt.Errorf("decode Cache removal compiler diagnostics: %w", err)
		}
		if entry.Error == nil {
			continue
		}
		for _, line := range strings.Split(entry.Error.Err, "\n") {
			location := ingressCompilerPosition.FindStringSubmatchIndex(line)
			if location == nil {
				continue
			}
			name := line[location[2]:location[3]]
			switch {
			case filepath.IsAbs(name):
				name = s.workspace.logicalLabel(name)
			case strings.HasPrefix(name, "./"):
				name = s.workspace.logicalLabel(filepath.Join(entry.Dir, name))
			}
			name = filepath.Clean(name)
			if !cacheTransitionPathContains(".", name) {
				continue
			}
			if diagnostics[name] == nil {
				diagnostics[name] = make(map[string]bool)
			}
			diagnostics[name][line[location[3]:]] = true
		}
	}
	return diagnostics, nil
}

package build

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"goforj.dev/internal/apiindex"
	"goforj.dev/project"
)

// runManifest binds a single App's dependency inventory to the checked executable.
// The digest includes the paths, so a partial inventory cannot produce a hit.
type runManifest struct {
	Paths      []string
	Digest     string
	Executable string
	API        string
}

// apiOutputStamp records the final files only after the pipeline publishes the candidate.
func apiOutputStamp(root, pkg string) string {
	var stamps strings.Builder
	for _, name := range apiindex.OutputPaths(project.AppForName(filepath.Base(pkg))) {
		path := filepath.Join(root, name)
		stamp := executableStamp(path)
		if stamp == "" {
			if _, err := os.Lstat(path); !os.IsNotExist(err) {
				return ""
			}
		}
		stamps.WriteString(stamp)
		stamps.WriteByte('|')
	}
	return stamps.String()
}

// readManifest treats older formats and interrupted writes as misses.
func readManifest(cache string) runManifest {
	var m runManifest
	if cache == "" {
		return m
	}
	path := cache + ".receipt"
	if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() {
		return m
	}
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &m) != nil {
		return runManifest{}
	}
	return m
}

// discoverManifest runs after generation so Go sees the same packages as the compiler.
// Inputs changed during discovery cannot certify the graph Go just reported.
func (c *RunCmd) discoverManifest(root, pkg, context string) runManifest {
	if context == "" {
		return runManifest{}
	}
	started := time.Now().UnixNano()
	const format = `{{if and .Module .Module.Main}}{{printf "%q" .Dir}}{{range .EmbedPatterns}}{{printf "\t%q" .}}{{end}}{{end}}`
	cmd := exec.Command("go", "list", "-deps", "-f", format, pkg)
	cmd.Dir = root
	cmd.Env = c.Env
	output, err := cmd.Output()
	if err != nil || len(output) == 0 {
		return runManifest{}
	}
	files := runInventory{}
	for line := range strings.Lines(string(output)) {
		fields := strings.Split(strings.TrimSuffix(line, "\n"), "\t")
		dir, err := strconv.Unquote(fields[0])
		if err != nil || !files.addPackage(root, dir) {
			return runManifest{}
		}
		for _, field := range fields[1:] {
			pattern, err := strconv.Unquote(field)
			if err != nil || !files.addEmbed(root, dir, strings.TrimPrefix(pattern, "all:")) {
				return runManifest{}
			}
		}
	}
	for _, dir := range loadWirePaths(root) {
		if _, err := os.Lstat(dir); os.IsNotExist(err) {
			continue
		}
		if !files.addPackage(root, dir) {
			return runManifest{}
		}
	}
	assets, err := configuredAppAssets(root)
	if err != nil {
		return runManifest{}
	}
	for _, asset := range assets {
		dir := asset.Root
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(root, dir)
		}
		if !files.addTree(root, dir, true) {
			return runManifest{}
		}
		if asset.Templ && !files.addTree(root, filepath.Join(root, "internal", "starterui"), true) {
			return runManifest{}
		}
	}
	paths := make([]string, 0, len(files))
	for path := range files {
		paths = append(paths, path)
	}
	slices.Sort(paths)
	return runManifest{Paths: paths, Digest: runInputs(root, context, paths, started)}
}

// runInventory deduplicates inputs shared by Wire, frontend builds and Go embeds.
type runInventory map[string]bool

// localRunPath refuses external roots and symlinked ancestors before enumerating files.
func localRunPath(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil || !filepath.IsLocal(rel) {
		return false
	}
	path = root
	for part := range strings.SplitSeq(rel, string(filepath.Separator)) {
		path = filepath.Join(path, part)
		info, err := os.Lstat(path)
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			return false
		}
	}
	return true
}

// addPackage tracks direct compiler inputs and the directory entry list.
// New files change the directory stamp even when no existing file changes.
func (files runInventory) addPackage(root, dir string) bool {
	if !localRunPath(root, dir) {
		return false
	}
	rel, _ := filepath.Rel(root, dir)

	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	files[rel] = true
	// A new go.mod above a package removes it from the main module without
	// touching the package directory or the Project's go.mod.
	for parent := filepath.Dir(rel); parent != "."; parent = filepath.Dir(parent) {
		files[filepath.Join(parent, "go.mod")] = true
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		switch strings.ToLower(filepath.Ext(entry.Name())) {
		case ".go", ".c", ".cc", ".cpp", ".cxx", ".m", ".h", ".hh", ".hpp", ".hxx",
			".f", ".for", ".f90", ".s", ".sx", ".swig", ".swigcxx", ".syso", ".templ":
			files[filepath.Join(rel, entry.Name())] = true
		}
	}
	return true
}

// addEmbed watches the parent of a glob for new matches. A wildcard in an
// intermediate directory requires Go to resolve the search space again.
func (files runInventory) addEmbed(root, dir, pattern string) bool {
	if !filepath.IsLocal(pattern) || strings.ContainsAny(filepath.Dir(pattern), "*?[\\") {
		return false
	}
	parent := filepath.Join(dir, filepath.Dir(pattern))
	if !localRunPath(root, parent) {
		return false
	}
	rel, _ := filepath.Rel(root, parent)
	files[rel] = true
	if !strings.ContainsAny(filepath.Base(pattern), "*?[\\") {
		return files.addTree(root, filepath.Join(dir, pattern), false)
	}
	entries, err := os.ReadDir(parent)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		match, err := filepath.Match(filepath.Base(pattern), entry.Name())
		if err != nil || (match && !files.addTree(root, filepath.Join(parent, entry.Name()), false)) {
			return false
		}
	}
	return true
}

// addTree enumerates only explicitly owned frontend and embed trees on a miss.
// Frontend preparation excludes installed packages. Go embeds may include them.
func (files runInventory) addTree(root, dir string, frontend bool) bool {
	if !localRunPath(root, dir) || filepath.Clean(dir) == root {
		return false
	}
	return filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if frontend && d.IsDir() && d.Name() == "node_modules" {
			return filepath.SkipDir
		}
		if d.Type()&os.ModeSymlink != 0 {
			return os.ErrInvalid
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		files[rel] = true
		return nil
	}) == nil
}

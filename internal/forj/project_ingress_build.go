package forj

import (
	"bytes"
	"encoding/json"
	"go/build"
	"go/build/constraint"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// ingressBuildProfile selects either the Go command's active files or a source-declared build variant.
type ingressBuildProfile struct {
	context build.Context
	active  map[string]map[string]bool
}

// includes reports whether the package's file belongs to this build.
func (p ingressBuildProfile) includes(importPath, directory, name string) bool {
	if p.active != nil {
		return p.active[importPath][name]
	}
	matches, err := p.context.MatchFile(directory, name)
	return err == nil && matches
}

// activeIngressFiles uses Go's effective configuration, including flags set with go env or GOFLAGS.
func activeIngressFiles(workspace projectRenderWorkspace) map[string]map[string]bool {
	if _, err := os.Stat(workspace.path("go.mod")); err != nil {
		return nil
	}
	command := exec.Command("go", "list", "-mod=readonly", "-find", "-e",
		"-json=ImportPath,GoFiles,CgoFiles,TestGoFiles,XTestGoFiles", "./...")
	command.Dir = workspace.path()
	output, err := command.Output()
	if err != nil {
		return nil
	}
	decoder := json.NewDecoder(bytes.NewReader(output))
	active := make(map[string]map[string]bool)
	for decoder.More() {
		var entry struct {
			ImportPath                                   string
			GoFiles, CgoFiles, TestGoFiles, XTestGoFiles []string
		}
		if err := decoder.Decode(&entry); err != nil {
			return nil
		}
		files := make(map[string]bool)
		for _, group := range [][]string{entry.GoFiles, entry.CgoFiles, entry.TestGoFiles, entry.XTestGoFiles} {
			for _, name := range group {
				files[name] = true
			}
		}
		active[entry.ImportPath] = files
	}
	return active
}

// ingressBuildProfiles includes the default build and the tag combinations declared by project source.
func ingressBuildProfiles(workspace projectRenderWorkspace) []ingressBuildProfile {
	var profiles []ingressBuildProfile
	if active := activeIngressFiles(workspace); len(active) != 0 {
		profiles = append(profiles, ingressBuildProfile{active: active})
	}
	profiles = append(profiles, ingressBuildProfile{context: build.Default})
	seen := map[string]bool{"": true}
	expressions := make(map[string]bool)
	_ = filepath.WalkDir(workspace.root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if path != workspace.root && cacheTransitionSkippedDirectory(entry.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if filepath.Ext(entry.Name()) != ".go" {
			return nil
		}
		source, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, line := range strings.Split(string(source), "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), "package ") {
				break
			}
			if !constraint.IsGoBuild(line) && !constraint.IsPlusBuild(line) || expressions[line] {
				continue
			}
			expressions[line] = true
			expr, err := constraint.Parse(line)
			if err != nil {
				continue
			}
			for _, tags := range ingressTagAlternatives(expr, false) {
				slices.Sort(tags)
				tags = slices.Compact(tags)
				key := strings.Join(tags, ",")
				if !seen[key] {
					seen[key] = true
					profile := build.Default
					profile.BuildTags = tags
					profiles = append(profiles, ingressBuildProfile{context: profile})
				}
			}
		}
		return nil
	})
	return profiles
}

// ingressTagAlternatives enables each positive branch of a build expression.
func ingressTagAlternatives(expr constraint.Expr, negated bool) [][]string {
	switch expr := expr.(type) {
	case *constraint.TagExpr:
		if negated {
			return [][]string{{}}
		}
		return [][]string{{expr.Tag}}
	case *constraint.NotExpr:
		return ingressTagAlternatives(expr.X, !negated)
	case *constraint.AndExpr:
		return combineIngressTags(ingressTagAlternatives(expr.X, negated), ingressTagAlternatives(expr.Y, negated), !negated)
	case *constraint.OrExpr:
		return combineIngressTags(ingressTagAlternatives(expr.X, negated), ingressTagAlternatives(expr.Y, negated), negated)
	default:
		return nil
	}
}

// combineIngressTags joins tag choices for a conjunction or retains both choices for a disjunction.
func combineIngressTags(left, right [][]string, together bool) [][]string {
	if !together {
		return append(left, right...)
	}
	var combined [][]string
	for _, a := range left {
		for _, b := range right {
			combined = append(combined, slices.Concat(a, b))
		}
	}
	return combined
}

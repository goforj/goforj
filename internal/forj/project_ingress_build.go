package forj

import (
	"go/build"
	"go/build/constraint"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// ingressBuildProfiles includes the default build and the tag combinations declared by project source.
func ingressBuildProfiles(workspace projectRenderWorkspace) []build.Context {
	profiles := []build.Context{build.Default}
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
					profiles = append(profiles, profile)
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

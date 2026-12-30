package deploy

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestWorkflowBranchFilters exercises Actions syntax rather than Go path glob semantics.
func TestWorkflowBranchFilters(t *testing.T) {
	for _, tc := range []struct {
		filter, branch string
		match, invalid bool
	}{
		{"branches: ['release/*']", "main", false, false},
		{"branches: ['**', '!main']", "main", false, false},
		{"branches-ignore: ['**']", "main", false, false},
		{"branches: ['**', '!main', main]", "main", true, false},
		{"branches: ['main', '!main', 'release/*']", "main", false, false},
		{"branches: ['release/*']", "release/stable", true, false},
		{"branches: ['release/*']", "release/nested/stable", false, false},
		{"branches: ['release/**']", "release/nested/stable", true, false},
		{"branches: ['**/stable']", "stable", true, false},
		{"branches: ['**/stable']", "release/nested/stable", true, false},
		{"branches-ignore: ['release/*']", "release/stable", false, false},
		{"branches-ignore: ['release/*']", "release/nested/stable", true, false},
		{"branches-ignore: ['release/**']", "release/nested/stable", false, false},
		{`branches: ['\!main']`, "!main", true, false},
		{`branches: ['main\+hotfix']`, "main+hotfix", true, false},
		{`branches: ['main\+hotfix']`, "mainnnnhotfix", false, false},
		{"branches: ['v[12].[0-9]+']", "v1.123", true, false},
		{"branches: ['v[12].[0-9]+']", "v1.", false, false},
		{"branches: ['release/stable?']", "release/stabl", true, false},
		{"branches: ['release/stable?']", "release/stable", true, false},
		{"branches: ['release/stable?']", "release/stableX", false, false},
		{"branches: ['main!']", "main!", true, false},
		{"branches: ['main']", "MAIN", false, false},
		{"branches: ['main'], tags: ['v*']", "main", true, false},
		{"branches: main", "main", false, true},
		{"branches: []", "main", false, true},
		{"branches: [true]", "main", false, true},
		{"branches: ['']", "main", false, true},
		{"branches: ['!main']", "main", false, true},
		{"branches: ['!']", "main", false, true},
		{"branches-ignore: ['!main']", "main", false, true},
		{"branches: [main], branches-ignore: [stable]", "main", false, true},
		{`branches: ['main\']`, "main", false, true},
		{"branches: ['?main']", "main", false, true},
		{"branches: ['main*+']", "main", false, true},
		{"branches: ['[!a]']", "main", false, true},
		{"branches: ['[a']", "main", false, true},
		{"branches: ['[]']", "main", false, true},
		{"branches: ['[z-a]']", "main", false, true},
		{"branches: ['@(main|stable)']", "main", false, true},
	} {
		t.Run(tc.filter+"/"+tc.branch, func(t *testing.T) {
			var events map[string]any
			if err := yaml.Unmarshal([]byte("push: {"+tc.filter+"}"), &events); err != nil {
				t.Fatal(err)
			}
			matched, err := workflowPush(events, tc.branch)
			if matched != tc.match || (err != nil) != tc.invalid {
				t.Fatalf("match = %v, error = %v; want match %v, invalid %v", matched, err, tc.match, tc.invalid)
			}
		})
	}
}

// TestDiscoverPushWorkflowUnknownPatterns keeps unrelated advanced filters from blocking a known gate.
func TestDiscoverPushWorkflowUnknownPatterns(t *testing.T) {
	for _, tc := range []struct {
		name, workflow string
		match, invalid bool
	}{
		{"known", "CI", true, false},
		{"unknown", "Advanced", false, true},
		{"missing", "Missing", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			for path, data := range map[string]string{
				"advanced.yml": "name: Advanced\non: {push: {branches: ['@(main|stable)']}}\n",
				"ci.yml":       "name: CI\non: {push: {branches: ['**']}}\n",
			} {
				if err := os.WriteFile(filepath.Join(dir, path), []byte(data), 0600); err != nil {
					t.Fatal(err)
				}
			}
			matched, example, err := discoverPushWorkflow(filepath.Join(dir, "deploy.yml"), "main", tc.workflow)
			if matched != tc.match || (err != nil) != tc.invalid {
				t.Fatalf("match = %v, example = %q, error = %v", matched, example, err)
			}
			if tc.invalid && !strings.Contains(err.Error(), "advanced.yml: cannot inspect branch pattern") {
				t.Fatalf("missing inspection context: %v", err)
			}
			if tc.name == "missing" && example != "'CI'" {
				t.Fatalf("recommended an unverified workflow: %q", example)
			}
		})
	}
}

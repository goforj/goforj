//go:build frameworkci

package forj

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"goforj.dev/internal/testexec"
	"goforj.dev/internal/testkit"
)

// frameworkBundle is outside the checkout so published fixtures cannot include CI binaries.
var frameworkBundle = flag.String("framework-bundle", "", "Directory for the Linux integration jobs")

// frameworkShards is shared with the workflow matrix through the generated plan.
var frameworkShards = flag.Int("framework-shards", 0, "Number of framework jobs")

// TestPrepareFrameworkCI uses the CLI's discovery and partitioner once for the
// entire run. Only compiled programs and test names are shared between runners.
func TestPrepareFrameworkCI(t *testing.T) {
	if *frameworkShards < 1 || !filepath.IsAbs(*frameworkBundle) {
		t.Fatal("expected a positive shard count and an absolute bundle directory")
	}
	mod, cache := testkit.GoCachePaths()
	executor := integrationExecutor{caches: testexec.GoCaches{ModulePath: mod, BuildPath: cache}}
	baseline, err := executor.listFrameworkTests("")
	if err != nil {
		t.Fatal(err)
	}
	tagged, err := executor.listFrameworkTests("integration")
	if err != nil {
		t.Fatal(err)
	}
	names, err := integrationOnlyTestNames(baseline, tagged)
	if err != nil {
		t.Fatal(err)
	}
	seen := make(map[integrationTestName]bool)
	built := make(map[string]bool)
	for i := 1; i <= *frameworkShards; i++ {
		targets, _, err := selectIntegrationTestTargets(names, frameworkShard{number: i, total: *frameworkShards})
		if err != nil {
			t.Fatal(err)
		}
		var plan strings.Builder
		for _, target := range targets {
			pkg := target.packagePath
			dir, ok := strings.CutPrefix(pkg, "goforj.dev/")
			if !ok || !filepath.IsLocal(dir) {
				t.Fatalf("unexpected framework package %q", pkg)
			}
			if !built[pkg] {
				// Retain the package path so equal package basenames cannot collide.
				binary := filepath.Join(*frameworkBundle, dir+".test")
				if err := os.MkdirAll(filepath.Dir(binary), 0755); err != nil {
					t.Fatal(err)
				}
				cmd := exec.CommandContext(t.Context(), "go", "test", "-tags=integration", "-c", "-ldflags=-w", "-o", binary, pkg)
				if output, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("compile %s: %v\n%s", pkg, err, output)
				}
				built[pkg] = true
			}
			for _, name := range target.testNames {
				key := integrationTestName{packagePath: pkg, name: name}
				if seen[key] {
					t.Fatalf("duplicate test %v", key)
				}
				seen[key] = true
				fmt.Fprintf(&plan, "%s\t%s\n", dir, name)
			}
		}
		if err := os.WriteFile(filepath.Join(*frameworkBundle, fmt.Sprintf("shard-%d", i)), []byte(plan.String()), 0644); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range names {
		if !seen[name] {
			t.Fatalf("missing test %v", name)
		}
	}
	t.Logf("assigned %d tests across %d shards from %d packages", len(names), *frameworkShards, len(built))
}

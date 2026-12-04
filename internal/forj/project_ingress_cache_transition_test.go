package forj

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"testing"

	"github.com/goforj/goforj/project"
)

// TestCacheIngressDependency checks the declared method selected by each owner call.
func TestCacheIngressDependency(t *testing.T) {
	const command = "app/command.go"
	cases := []struct {
		name   string
		source string
		want   bool
	}{
		{"command", `import "example.com/app/internal/cmd"; func f(c *cmd.Context) { c.Cache() }`, true},
		{"job alias", `import j "example.com/app/internal/jobs"; func f(c *j.Context) { _ = c.Caches }`, true},
		{"http", `import "example.com/app/internal/http"; func f(r *http.Request) { r.Cache() }`, true},
		{"wrapper", `import "example.com/app/internal/jobs"; type Custom struct { *jobs.Context }; func f(j *Custom) { j.Cache() }`, true},
		{"wrapper literal", `import "example.com/app/internal/jobs"; type Custom struct { *jobs.Context }; func f(j *jobs.Context) { c := &Custom{Context: j}; c.Cache() }`, true},
		{"local alias", `import "example.com/app/internal/jobs"; func f(j *jobs.Context) { x := j; x.Cache() }`, true},
		{"carrier field", `import "example.com/app/internal/cmd"; var _ = cmd.Resources{Caches: nil}`, true},
		{"other carrier field", `import "example.com/app/internal/cmd"; var _ = cmd.Resources{Logger: nil}`, false},
		{"other carrier method", `import "example.com/app/internal/cmd"; func f(c *cmd.Context) { c.Logger() }`, false},
		{"unrelated receiver", `type Custom struct{}; func (*Custom) Cache() {}; func f(c *Custom) { c.Cache() }`, false},
		{"other module", `import "example.com/other/internal/http"; func f(r *http.Request) { r.Cache() }`, false},
		{"same package alias", `func f(c *Local) { c.Cache() }`, true},
		{"cross-package wrapper", `import "example.com/app/internal/reporting"; func f(c *reporting.Context) { c.Cache() }`, true},
		{"cross-package override", `import "example.com/app/internal/reporting"; func f(c *reporting.OwnContext) { c.Cache() }`, false},
		{"same package override", `import "example.com/app/internal/cmd"; type Own struct { *cmd.Context }; func (*Own) Cache() {}; func f(c *Own) { c.Cache() }`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			for name, source := range map[string]string{
				"internal/cmd/ingress_context_gen.go":  ingressGeneratedMarker + "\npackage cmd; type Context struct {}; type Resources struct { Caches any; Logger any }; func (*Context) Cache() {}; func (*Context) Logger() {}",
				"internal/jobs/ingress_context_gen.go": ingressGeneratedMarker + "\npackage jobs; type Context struct {}; func (*Context) Cache() {}; func (*Context) Caches() {}",
				"internal/http/ingress_request_gen.go": ingressGeneratedMarker + "\npackage http; type Request struct {}; func (*Request) Cache() {}",
				"internal/reporting/context.go": `package reporting
import "example.com/app/internal/cmd"
type Context struct { *cmd.Context }
type OwnContext struct { *cmd.Context }
func (*OwnContext) Cache() {}
`,
				"app/alias.go": `package app; import "example.com/app/internal/reporting"; type Local = reporting.Context`,
				command:        "package app; " + tc.source,
			} {
				path := filepath.Join(root, name)
				if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(source), 0600); err != nil {
					t.Fatal(err)
				}
			}
			file, err := parser.ParseFile(token.NewFileSet(), command, "package app; "+tc.source, parser.SkipObjectResolution)
			if err != nil {
				t.Fatal(err)
			}
			search := &cacheOwnerDependencySearch{workspace: projectRenderWorkspace{root: root}, modulePath: "example.com/app"}
			got := newIngressResourceCheck(search, project.ResourceCache).dependency([]ownerGoSource{{path: command, file: file}})
			if (got == command) != tc.want {
				t.Fatalf("cache dependency = %q, want dependency %t", got, tc.want)
			}
		})
	}
}

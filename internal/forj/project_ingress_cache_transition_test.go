package forj

import (
	"go/parser"
	"go/token"
	"testing"

	"github.com/goforj/goforj/project"
)

// TestCacheIngressDependency checks type identity for cache access on ingress carriers.
func TestCacheIngressDependency(t *testing.T) {
	cases := []struct {
		name   string
		source string
		want   bool
	}{
		{"command", "import \"example.com/app/internal/cmd\"; func f(c *cmd.Context) { c.Cache() }", true},
		{"job alias", "import j \"example.com/app/internal/jobs\"; func f(c *j.Context) { _ = c.Caches }", true},
		{"http", "import \"example.com/app/internal/http\"; func f(r *http.Request) { r.Cache() }", true},
		{"wrapper", "import \"example.com/app/internal/jobs\"; type Custom struct { *jobs.Context }; func f(j *Custom) { j.Cache() }", true},
		{"wrapper literal", "import \"example.com/app/internal/jobs\"; type Custom struct { *jobs.Context }; func f(j *jobs.Context) { c := &Custom{Context: j}; c.Cache() }", true},
		{"local alias", "import \"example.com/app/internal/jobs\"; func f(j *jobs.Context) { x := j; x.Cache() }", true},
		{"unrelated receiver", "import \"example.com/app/internal/cmd\"; type Custom struct{}; func f(_ *cmd.Context, c *Custom) { c.Cache() }", false},
		{"other module", "import \"example.com/other/internal/http\"; func f(r *http.Request) { r.Cache() }", false},
		{"other accessor", "import \"example.com/app/internal/cmd\"; func f(c *cmd.Context) { c.Logger() }", false},
		{"no ingress imports", "func f(c any) { c.Cache() }", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			file, err := parser.ParseFile(token.NewFileSet(), "command.go", "package app; "+tc.source, 0)
			if err != nil {
				t.Fatal(err)
			}
			if got := ingressResourceDependency([]ownerGoSource{{path: "command.go", file: file}}, "example.com/app", project.ResourceCache) != ""; got != tc.want {
				t.Fatalf("cache dependency = %t, want %t", got, tc.want)
			}
		})
	}
}

// TestCacheIngressDependencyAcrossFiles verifies that only declarations in the receiver's package are visible.
func TestCacheIngressDependencyAcrossFiles(t *testing.T) {
	for _, tc := range []struct {
		name    string
		wrapper string
		want    string
	}{
		{"same package", `package app; import cli "example.com/app/internal/cmd"; type Wrapper struct { *cli.Context }`, "command.go"},
		{"external test package", `package app_test; import cli "example.com/app/internal/cmd"; type Wrapper struct { *cli.Context }`, ""},
		{"other carrier", `package app; import cli "example.com/other/internal/cmd"; type Wrapper struct { *cli.Context }`, ""},
		{"recursive wrapper", `package app; type Wrapper struct { *Alias }`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var files []ownerGoSource
			for _, input := range []struct{ path, source string }{
				{"command.go", "package app; func run(c *Alias) { c.Cache() }"},
				{"alias.go", "package app; type Alias = Wrapper"},
				{"wrapper.go", tc.wrapper},
			} {
				file, err := parser.ParseFile(token.NewFileSet(), input.path, input.source, 0)
				if err != nil {
					t.Fatal(err)
				}
				files = append(files, ownerGoSource{path: input.path, file: file})
			}
			if got := ingressResourceDependency(files, "example.com/app", project.ResourceCache); got != tc.want {
				t.Fatalf("cache dependency = %q, want %q", got, tc.want)
			}
		})
	}
}

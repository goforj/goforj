package forj

import (
	"go/parser"
	"go/token"
	"testing"
)

// TestCacheGoFileUsesIngressCache checks type identity for cache access on ingress carriers.
func TestCacheGoFileUsesIngressCache(t *testing.T) {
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
			if got := cacheGoFileUsesIngressCache(file, "example.com/app"); got != tc.want {
				t.Fatalf("cache dependency = %t, want %t", got, tc.want)
			}
		})
	}
}

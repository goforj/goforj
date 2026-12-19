package guidelines

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"goforj.dev/internal/atlas/docs"
	"goforj.dev/internal/atlas/project"
	"goforj.dev/internal/atlas/skills"
)

// TestLibraryGuide checks the offline index even when the docs checkout is unavailable.
func TestLibraryGuide(t *testing.T) {
	content := Compose(project.Project{Name: "blog", Components: []string{"web-api", "cli"}})
	for _, lib := range libraryGuide {
		if _, ok := skills.ByName("goforj-" + lib.skill); !ok {
			t.Errorf("unknown skill for %s", lib.name)
		}
		if strings.Count(content, "(https://goforj.dev/"+lib.page+")") != 1 {
			t.Errorf("missing or duplicate %s", lib.page)
		}
		if lib.pkg != "" && !strings.Contains(content, "`"+lib.pkg+"`") {
			t.Errorf("missing import for %s", lib.name)
		}
		for line := range strings.SplitSeq(lib.example, "\n") {
			if !strings.Contains(content, "`"+line+"`") {
				t.Errorf("missing %s example %s", lib.name, line)
			}
		}
	}
	if !strings.Contains(content, "`goforj-add-http-route`") || strings.Contains(content, "`goforj-add-event-workflow`") {
		t.Error("skill recommendations do not match the enabled components")
	}
}

// TestLibraryGuideAgainstCheckout catches catalog additions and changes to public documentation routes.
func TestLibraryGuideAgainstCheckout(t *testing.T) {
	provider, ok := docs.ProviderFromEnv("local")
	if !ok {
		t.Skip("set GOFORJ_DOCS_PATH to check the library catalog")
	}
	documents, err := provider.Documents(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	pages := map[string]string{}
	for _, doc := range documents {
		pages[doc.Path] = doc.Content
	}
	catalog := pages["libraries/index.md"]
	if catalog == "" {
		t.Fatal("missing library catalog")
	}
	links := regexp.MustCompile(`(?m)^### \[[^]]+\]\(/([^)]+)\)`).FindAllStringSubmatch(catalog, -1)
	if len(links) != len(libraryGuide) {
		t.Errorf("public catalog has %d libraries, guide has %d", len(links), len(libraryGuide))
	}
	for _, lib := range libraryGuide {
		if !strings.Contains(catalog, "](/"+lib.page+")") || pages["libraries/"+lib.page+".md"] == "" {
			t.Errorf("missing library page %s", lib.page)
		}
	}
}

// TestLibraryVersions uses real module discovery to distinguish current, legacy and replaced packages.
func TestLibraryVersions(t *testing.T) {
	root := t.TempDir()
	mod := `module example.com/blog
require (
 goforj.dev/web v0.13.0
 goforj.dev/validation v0.5.0 // indirect
 github.com/goforj/env/v2 v2.0.0
 goforj.dev/storage v0.1.0
 goforj.dev/process v0.1.0
 goforj.dev/cache v0.10.2
 goforj.dev/str/v3 v3.0.0
 goforj.dev/queue v0.8.0
)
replace goforj.dev/cache => ../my-private-cache
replace goforj.dev/str/v3 => goforj.dev/str/v3 v3.1.0
replace goforj.dev/queue => example.com/fork v0.8.0
`
	render := func(data string) string {
		if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		p, err := project.Discover(root)
		if err != nil {
			t.Fatal(err)
		}
		var out strings.Builder
		writeLibraryGuide(&out, p)
		return out.String()
	}
	content := render(mod)
	current, other, ok := strings.Cut(content, "### Other libraries")
	if !ok || !strings.Contains(other, "goforj.dev/workflow") || strings.Contains(other, "goforj.dev/validation/input") {
		t.Fatalf("incorrect dependency groups: %s", content)
	}
	for _, part := range []string{"web.BindValid(ctx, createPost)", "goforj.dev/validation/input` v0.5.0", "go doc github.com/goforj/env/v2", "go doc goforj.dev/cache", "go doc goforj.dev/queue", "go doc goforj.dev/storage", "go doc goforj.dev/process", "goforj.dev/str/v3` v3.1.0"} {
		if !strings.Contains(current, part) {
			t.Errorf("missing %q", part)
		}
	}
	for _, part := range []string{"../my-private-cache", "example.com/fork", "cache.Get[", "disk.Put(", "goforj.dev/env/v3", "SendReceiptJob.Enqueue("} {
		if strings.Contains(content, part) {
			t.Errorf("unexpected %q", part)
		}
	}
	if older := render(strings.Replace(mod, "v0.13.0", "v0.1.0", 1)); strings.Contains(older, "web.BindValid(") || !strings.Contains(older, "go doc goforj.dev/web") {
		t.Error("Web version ignored in validation example")
	}
	if got := render(mod); got != content {
		t.Fatal("guidance changed without a module change")
	}
}

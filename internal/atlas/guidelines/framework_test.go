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

// TestFrameworkGuide checks that a minimal Project can discover optional capabilities offline.
func TestFrameworkGuide(t *testing.T) {
	p := project.Project{Name: "demo", Components: []string{"cli"}}
	content := Compose(p)
	installed := map[string]string{}
	for _, s := range skills.Recommended(p) {
		installed[s.Name] = s.Content
	}
	seen := map[string]bool{}
	for _, guide := range skills.FrameworkGuides() {
		if !strings.Contains(content, guide.Name) {
			t.Errorf("missing skill %s", guide.Name)
		}
		for _, topic := range guide.Topics {
			link := "[" + topic.Title + "](https://goforj.dev/" + topic.Path + ")"
			if seen[topic.Path] || !strings.Contains(content, link+" "+topic.Action) || topic.Action == "" || topic.Check == "" {
				t.Errorf("invalid task entry %s", link)
			}
			seen[topic.Path] = true
			for _, text := range []string{link, topic.Action, topic.Check} {
				if !strings.Contains(installed[guide.Name], text) {
					t.Errorf("%s missing %q", guide.Name, text)
				}
			}
		}
	}
}

// TestFrameworkGuideAgainstCheckout uses the published navigation as the coverage contract.
func TestFrameworkGuideAgainstCheckout(t *testing.T) {
	provider, ok := docs.ProviderFromEnv("local")
	if !ok {
		t.Skip("set GOFORJ_DOCS_PATH to audit the framework guide")
	}
	root := os.Getenv(docs.EnvPath)
	if _, err := os.Stat(filepath.Join(root, "docs", ".vitepress")); err == nil {
		root = filepath.Join(root, "docs")
	}
	nav, err := os.ReadFile(filepath.Join(root, ".vitepress", "config.mts"))
	if err != nil {
		t.Fatal(err)
	}
	pages := map[string]string{}
	entry := regexp.MustCompile(`text:\s*['"]([^'"]+)['"],\s*link:\s*['"]/([^'"]+)['"]`)
	for _, section := range []string{"The Basics", "Digging Deeper"} {
		_, rest, ok := strings.Cut(string(nav), "sectionSidebar('"+section+"', [")
		body, _, closed := strings.Cut(rest, "])")
		matches := entry.FindAllStringSubmatch(body, -1)
		if !ok || !closed || len(matches) == 0 || len(matches) != strings.Count(body, "link:") {
			t.Fatalf("cannot read navigation for %s", section)
		}
		for _, m := range matches {
			pages[m[2]] = m[1]
		}
	}
	documents, err := provider.Documents(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	snapshot := docs.StaticProvider{Docs: documents}
	for _, guide := range skills.FrameworkGuides() {
		for _, topic := range guide.Topics {
			if pages[topic.Path] != topic.Title {
				t.Errorf("navigation for %s = %q, want %q", topic.Path, pages[topic.Path], topic.Title)
			}
			delete(pages, topic.Path)
			if _, found, err := docs.ReadSection(t.Context(), snapshot, topic.Path+".md", topic.Heading, 1); err != nil || !found {
				t.Errorf("%s missing %q: %v", topic.Path, topic.Heading, err)
			}
		}
	}
	for path := range pages {
		t.Errorf("missing Atlas guidance for %s", path)
	}
}

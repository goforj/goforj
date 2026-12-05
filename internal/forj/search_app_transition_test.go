package forj

import (
	"slices"
	"strings"
	"testing"

	"github.com/goforj/goforj/internal/forj/makeapp"
	"github.com/goforj/goforj/internal/generate"
	"github.com/goforj/goforj/internal/testkit"
	"github.com/goforj/goforj/project"
)

// TestSearchMakeAppRefreshesOwnership updates the compiled prefix inventory even when the component union is unchanged.
func TestSearchMakeAppRefreshesOwnership(t *testing.T) {
	usePrimitiveRendererRoot(t)
	config := &project.Config{ProjectName: "Search Apps", GoModuleName: "example.com/searchapps", Render: project.RenderConfig{Components: project.Components{CLI: true, Search: true}}}
	if err := writeProjectConfig(".goforj.yml", config); err != nil {
		t.Fatal(err)
	}
	writePrimitiveRendererFile(t, ".env", "SEARCH_DRIVER=bleve\nSEARCH_SUPPORTED_DRIVERS=bleve\n")
	if _, err := generate.GenerateSearchFiles("."); err != nil {
		t.Fatal(err)
	}
	renderer := unitProjectRenderer(t)
	if err := renderer.RenderAppOnly(project.DefaultNamedApp("search"), makeapp.RenderOptions{Components: project.Components{CLI: true, Search: true}, SkipWire: true}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(readPrimitiveRendererFile(t, generate.SearchManagerPath), `[]string{"SEARCH"}`) {
		t.Fatal("new App missing from compiled ownership inventory")
	}
	if strings.Contains(readPrimitiveRendererFile(t, generate.SearchAccessorsPath), "Search()") {
		t.Fatal("App root became a default index")
	}
	if !strings.Contains(strings.Join(renderer.lines, "\n"), "forj generate") {
		t.Fatal("App reconciliation did not report Search generation")
	}
}

// TestSearchRemoveAppRefreshesOwnership removes App prefixes and accessors without changing remaining declared resource composition.
func TestSearchRemoveAppRefreshesOwnership(t *testing.T) {
	usePrimitiveRendererRoot(t)
	app := project.DefaultNamedApp("search")
	config := &project.Config{ProjectName: "Search Removal", GoModuleName: "example.com/searchremoval", Render: project.RenderConfig{Components: project.Components{CLI: true, Search: true}}, Apps: map[string]project.AppConfig{"search": {Components: project.Components{CLI: true, Search: true}}}}
	if err := writeProjectConfig(".goforj.yml", config); err != nil {
		t.Fatal(err)
	}
	testkit.WriteAppLauncher(t, app.Entrypoint)
	writePrimitiveRendererFile(t, ".env", "SEARCH_DRIVER=bleve\nSEARCH_SHARED_PATH=shared\nSEARCH_SEARCH_ONLY_PATH=only\n")
	if _, err := generate.GenerateProjectFiles(".", generate.GenerationSelection{Search: true}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(readPrimitiveRendererFile(t, generate.SearchAccessorsPath), "Only()") {
		t.Fatal("fixture missing App accessor")
	}
	result, err := unitProjectRenderer(t).RemoveApp(app)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(result.Updated, generate.SearchManagerPath) || !slices.Contains(result.Updated, generate.SearchAccessorsPath) {
		t.Fatal("Search ownership updates not reported")
	}
	if strings.Contains(readPrimitiveRendererFile(t, generate.SearchManagerPath), `[]string{"SEARCH"}`) {
		t.Fatal("removed App prefix retained")
	}
	accessors := readPrimitiveRendererFile(t, generate.SearchAccessorsPath)
	if strings.Contains(accessors, "Only()") || strings.Contains(accessors, "SearchOnly()") || !strings.Contains(accessors, "Shared()") {
		t.Fatalf("wrong remaining accessors: %s", accessors)
	}
	if regenerated, err := generate.GenerateProjectFiles(".", generate.GenerationSelection{Search: true}); err != nil || regenerated.ChangedFiles != 0 {
		t.Fatalf("removal left generation drift: %#v %v", regenerated, err)
	}
}

// TestSearchEnvironmentRemovalOwnership exercises the shared removal policy against default, removed, and sibling App settings.
func TestSearchEnvironmentRemovalOwnership(t *testing.T) {
	usePrimitiveRendererRoot(t)
	components := project.Components{CLI: true, Search: true}
	config := &project.Config{ProjectName: "Search Removal", GoModuleName: "example.com/removal", Render: project.RenderConfig{Components: components}, Apps: map[string]project.AppConfig{"search": {Components: components}, "search-worker": {Components: components}, "search-search": {Components: components}}}
	if err := writeProjectConfig(".goforj.yml", config); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"search", "search-worker", "search-search"} {
		testkit.WriteAppLauncher(t, project.DefaultNamedApp(name).Entrypoint)
	}
	contents := "SEARCH_DRIVER=bleve\nSEARCH_SHARED_PATH=shared\nSEARCH_SEARCH_DRIVER=bleve\nSEARCH_SEARCH_ONLY_PATH=only\nSEARCH_WORKER_SEARCH_PATH=worker\nSEARCH_SEARCH_SEARCH_PATH=nested\nSEARCH_WORKER_CUSTOM_VALUE=keep\nSEARCH_CUSTOM_SETTING=remove\nUNRELATED=keep\n"
	for _, path := range []string{".env", ".env.host", ".env.example"} {
		writePrimitiveRendererFile(t, path, contents)
	}
	if _, err := unitProjectRenderer(t).RemoveApp(project.DefaultNamedApp("search")); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{".env", ".env.host", ".env.example"} {
		body := readPrimitiveRendererFile(t, path)
		for _, key := range []string{"SEARCH_DRIVER=bleve", "SEARCH_SHARED_PATH=shared", "SEARCH_WORKER_SEARCH_PATH=worker", "SEARCH_SEARCH_SEARCH_PATH=nested", "SEARCH_WORKER_CUSTOM_VALUE=keep", "UNRELATED=keep"} {
			if !strings.Contains(body, key) {
				t.Fatalf("%s lost %s: %s", path, key, body)
			}
		}
		for _, key := range []string{"SEARCH_SEARCH_DRIVER=", "SEARCH_SEARCH_ONLY_PATH=", "SEARCH_CUSTOM_SETTING="} {
			if strings.Contains(body, key) {
				t.Fatalf("%s retained %s: %s", path, key, body)
			}
		}
	}
}

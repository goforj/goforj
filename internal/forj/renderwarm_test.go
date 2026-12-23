package forj

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"goforj.dev/internal/coredeps"
)

// TestRenderwarmUsesCurrentTemplateDependencies verifies warm builds exclude legacy modules and pin current sibling releases.
func TestRenderwarmUsesCurrentTemplateDependencies(t *testing.T) {
	_, currentFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("unable to resolve current file path")
	}
	repoRoot := filepath.Join(filepath.Dir(currentFile), "..", "..")

	mainSource := readRenderwarmTestFile(t, filepath.Join(repoRoot, "tools", "renderwarm", "main.go"))
	goMod := readRenderwarmTestFile(t, filepath.Join(repoRoot, "tools", "renderwarm", "go.mod"))

	for _, source := range []string{mainSource, goMod} {
		if strings.Contains(source, "goforj.dev/scheduler\"") || strings.Contains(source, "goforj.dev/scheduler v") {
			t.Fatalf("renderwarm should not include legacy scheduler module:\n%s", source)
		}
	}
	for _, want := range []string{
		`github.com/gomodule/redigo/redis`,
		`goforj.dev/cache/driver/rediscache`,
		`goforj.dev/events/driver/redisevents`,
		`goforj.dev/queue/driver/redisqueue`,
		`goforj.dev/storage/driver/redisstorage`,
		`goforj.dev/console`,
		`goforj.dev/httpclient`,
		`goforj.dev/scheduler/v2`,
		`github.com/klauspost/compress/zstd`,
	} {
		if !strings.Contains(mainSource, want) {
			t.Fatalf("expected renderwarm main to contain %s", want)
		}
	}
	if !strings.Contains(goMod, "goforj.dev/godump v1.11.0") {
		t.Fatalf("renderwarm should pin the host-validated godump release:\n%s", goMod)
	}
	for _, module := range []string{
		"github.com/gomodule/redigo",
		"goforj.dev/cache",
		"goforj.dev/cache/cachecore",
		"goforj.dev/cache/driver/rediscache",
		"goforj.dev/events/driver/redisevents",
		"goforj.dev/queue/driver/redisqueue",
		"goforj.dev/storage/driver/redisstorage",
		"goforj.dev/scheduler/v2",
		"goforj.dev/feature",
		"goforj.dev/search",
		"goforj.dev/search/driver/blevesearch",
	} {
		pin := module + " " + coredeps.MustVersionFor(module)
		if !strings.Contains(goMod, pin+"\n") {
			t.Errorf("renderwarm is missing %s", pin)
		}
	}
	for _, want := range []string{
		"goforj.dev/console v0.7.1-0.20261223073153-3092f8ac7eaf",
		"goforj.dev/httpclient v0.6.0",
		"goforj.dev/str/v3 v3.1.0",
		"github.com/klauspost/compress v1.20.5",
		"github.com/labstack/echo/v5 v5.4.7",
		"github.com/mattn/go-isatty v0.0.24",
		"modernc.org/sqlite v1.63.0",
	} {
		if !strings.Contains(goMod, want) {
			t.Fatalf("renderwarm should pin %q:\n%s", want, goMod)
		}
	}
}

// readRenderwarmTestFile reads a renderwarm file for regression assertions.
func readRenderwarmTestFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

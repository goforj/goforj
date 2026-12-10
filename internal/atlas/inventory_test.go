package atlas

import (
	"slices"
	"testing"

	atlasproject "github.com/goforj/goforj/internal/atlas/project"
	"github.com/goforj/goforj/project"
)

// TestMetricsMetadataKeepsJobsProjectionAppLocal verifies Jobs counters are advertised only for participating Apps.
func TestMetricsMetadataKeepsJobsProjectionAppLocal(t *testing.T) {
	config := &project.Config{
		Render: project.RenderConfig{Components: project.Components{
			CLI: true, WebAPI: true, Metrics: true, Cache: true,
		}},
		Apps: map[string]project.AppConfig{
			"worker": {Components: project.Components{CLI: true, Jobs: true}},
		},
	}
	metadata := metricsMetadata([]atlasproject.App{
		{Name: project.DefaultAppName, Default: true},
		{Name: "worker"},
	}, config, nil)
	if counters := metadata["app/http"].Counters; slices.Contains(counters, "queue_jobs_total") {
		t.Fatalf("default App advertised Jobs counters without Jobs: %#v", counters)
	}
	if counters := metadata["app/http"].Counters; !slices.Contains(counters, "cache_operations_total") {
		t.Fatalf("default App omitted its Cache counters: %#v", counters)
	}
	if counters := metadata["worker/jobs"].Counters; !slices.Contains(counters, "queue_jobs_total") {
		t.Fatalf("worker App omitted its Jobs counters: %#v", counters)
	}
	if counters := metadata["worker/jobs"].Counters; slices.Contains(counters, "cache_operations_total") {
		t.Fatalf("worker App advertised Cache counters without Cache: %#v", counters)
	}
}

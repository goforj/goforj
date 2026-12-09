package benchmark

import (
	"context"
	"reflect"
	"testing"
	"time"
)

// TestRunnerUsesAppSuites keeps CLI and agent dispatch scoped to the App that owns the resource.
func TestRunnerUsesAppSuites(t *testing.T) {
	instances := []Instance{{Name: "blue", Driver: "memory"}}
	var received Options
	runner := New(Suite{
		Name: "queue", Instances: func() []Instance { return instances },
		Run: func(_ context.Context, options Options) (Result, error) {
			received = options
			return Result{Suite: "queue"}, nil
		},
	})
	want := map[string]any{"queue": map[string]any{"instances": instances}}
	if catalog := runner.catalog(); !reflect.DeepEqual(catalog, want) {
		t.Fatalf("catalog = %#v, want %#v", catalog, want)
	}
	result, err := runner.run(t.Context(), Request{Instance: " BLUE ", Queue: "ops", DurationMS: 5, Concurrency: 3, PayloadSize: 1 << 20})
	if err != nil || result.Suite != "queue" {
		t.Fatalf("default suite returned %v, %v", result, err)
	}
	if received.Instance != "blue" || received.Queue != "ops" || received.Duration != 5*time.Millisecond || received.Concurrency != 3 || received.PayloadSize != 256*1024 {
		t.Fatalf("queue received %+v", received)
	}
	for _, suite := range []string{"db", "storage"} {
		if _, err := runner.run(t.Context(), Request{Suite: suite}); err == nil {
			t.Errorf("unconfigured suite %q was accepted", suite)
		}
	}
}

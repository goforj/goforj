package queuebench

import (
	"context"
	"testing"
	"time"

	"github.com/goforj/goforj/lighthouse/benchmark"
	"github.com/goforj/goforj/project/resource"
	"github.com/goforj/queue"
)

type testQueueManager struct{ instance resource.Queue[*queue.Queue] }

// Default supplies the live queue used by the test's suite.
func (m testQueueManager) Default() *queue.Queue { return m.instance.Queue }

// Instances exposes a logical name distinct from its physical queue.
func (m testQueueManager) Instances() []resource.Queue[*queue.Queue] {
	return []resource.Queue[*queue.Queue]{m.instance}
}

// TestQueueSuiteUsesPhysicalName exercises dispatch to the configured worker and an explicit override.
func TestQueueSuiteUsesPhysicalName(t *testing.T) {
	t.Setenv("BENCHMARK_QUEUE_PREFILL_COUNT", "2")
	q, err := queue.NewWorkerpool(queue.WithWorkers(1))
	if err != nil {
		t.Fatal(err)
	}
	q.Register(jobType, handleLighthouseBenchmarkQueueTask)
	if err := q.StartWorkers(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer q.Shutdown(context.Background())
	t.Setenv("BENCHMARK_QUEUE_DRAIN_TIMEOUT_MS", "1500")
	manager := testQueueManager{resource.Queue[*queue.Queue]{Name: "billing", QueueName: "admin-billing", Queue: q}}
	suite := Suite(manager, func() []resource.Instance { return []resource.Instance{{Name: "billing", Driver: "workerpool"}} })
	for _, tc := range []struct{ override, want string }{{"", "admin-billing"}, {"  priority  ", "priority"}} {
		report, err := suite.Run(t.Context(), benchmark.Options{Instance: "billing", Queue: tc.override, Concurrency: 1, Duration: time.Millisecond, Started: time.Now()})
		if err != nil || report.Queue != tc.want || report.Ops != 2 {
			t.Fatalf("override %q: queue=%q ops=%d error=%v", tc.override, report.Queue, report.Ops, err)
		}
	}
}

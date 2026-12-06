package metrics

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"example.com/observabilitybench/internal/resources/storages"
	"example.com/observabilitybench/internal/runtime"
	"github.com/goforj/cache/cachecore"
	gmetrics "github.com/goforj/metrics"
	"github.com/goforj/queue"
	"github.com/goforj/scheduler/v2"
	"github.com/goforj/storage"
	"github.com/goforj/web/webtest"
)

// TestExportFidelityReplay sends fixed observations through the rendered App's metrics manager.
func TestExportFidelityReplay(t *testing.T) {
	output := os.Getenv("GOFORJ_METRICS_REPLAY_OUT")
	if output == "" {
		t.Skip("set GOFORJ_METRICS_REPLAY_OUT to export snapshots")
	}
	m := NewManagerForApp("Uptime Replay", Config{
		HTTP: true, Database: true, Cache: true, Storage: true, Events: true,
		Mail: true, Queue: true, Auth: true, Scheduler: true,
	})
	cacheRecord := m.BindCacheMetrics("host_status", cachecore.DriverMemory)
	storageRecord := m.BindStorageMetrics("reports", "memory")
	jobs := runtime.WithSource(context.Background(), runtime.SourceJobs)
	httpSource := runtime.WithSource(context.Background(), runtime.SourceHTTP)
	schedules := runtime.WithSource(context.Background(), runtime.SourceScheduler)
	route := webtest.NewContext(httptestNewRequest(http.MethodGet, "/hosts/42"), nil, "/hosts/:id", nil)
	route.SetAppSourceName("http")
	event := EventDeliveryMetricEvent{Bus: "default", Driver: "inproc", Topic: "host.checked", Handler: "checks.persist"}
	m.RecordEventSubscribe(jobs, EventSubscriptionMetricEvent{Bus: event.Bus, Driver: event.Driver, Topic: event.Topic, Handler: event.Handler})
	fingerprint := DatabaseQueryFingerprintMetricEvent{Connection: "default", Driver: "sqlite", Target: "checks", Fingerprint: "97ac2834", QueryShape: "select * from checks where host_id = ?"}
	if err := os.MkdirAll(output, 0o755); err != nil {
		t.Fatal(err)
	}
	for frame := range 31 {
		load := 48 + (frame*7)%24
		if frame >= 10 && frame <= 19 {
			load += 54
		}
		for i := range load {
			status := http.StatusOK
			if i%29 == 0 {
				status = http.StatusServiceUnavailable
			}
			latency := time.Duration(4+(frame*3+i)%13) * time.Millisecond
			if frame >= 14 && frame <= 18 && i%3 == 0 {
				latency += 40 * time.Millisecond
			}
			m.RecordHTTPRequest(route, status, latency)
			cacheRecord(httpSource, cacheOperationEvent("host_status", "get", i%13 != 0, nil, time.Duration(5+i%23)*time.Microsecond).CacheOpEvent)
			if i%13 == 0 {
				cacheRecord(jobs, cacheOperationEvent("host_status", "set_string", false, nil, 0).CacheOpEvent)
			}
			storageRecord(jobs, storages.StorageOpEvent{Disk: "reports", Driver: "memory", Operation: "get", Duration: 160 * time.Microsecond})
			m.RecordDatabaseStatement(DatabaseStatementMetricEvent{Connection: "default", Driver: "sqlite", Operation: "select", Target: "checks", Status: "ok", Duration: latency / 4})
			m.RecordDatabaseQueryFingerprint(fingerprint)
			m.RecordEventPublish(jobs, EventPublishMetricEvent{Bus: event.Bus, Driver: event.Driver, Topic: event.Topic, Duration: 230 * time.Microsecond})
			m.RecordEventDeliveryStart(jobs, event)
			delivery := event
			delivery.Duration = time.Duration(2+i%7) * time.Millisecond
			m.RecordEventDeliveryFinish(jobs, delivery)
			if i%8 == 0 {
				job := queue.Event{Queue: "checks", JobType: "probe:host", Driver: queue.DriverSync}
				for _, kind := range []queue.EventKind{queue.EventEnqueueAccepted, queue.EventProcessStarted, queue.EventProcessSucceeded} {
					job.Kind = kind
					job.Duration = time.Duration(5+i%25) * time.Millisecond
					m.RecordQueueEvent(jobs, job)
				}
			}
		}
		storageRecord(jobs, storages.StorageOpEvent{Disk: "reports", Driver: "memory", Operation: "get", Err: storage.ErrNotFound})
		m.RecordDatabaseQueryFingerprintInfo(fingerprint)
		m.RecordDatabasePoolStats("default", "sqlite", sql.DBStats{OpenConnections: 8, InUse: 2 + frame%5, Idle: 6 - frame%5, WaitCount: int64(frame * 3)})
		m.RecordSchedulerJob(schedules, scheduler.JobEvent{Type: scheduler.JobStarted, Name: "poll:hosts"})
		m.RecordSchedulerJob(schedules, scheduler.JobEvent{Type: scheduler.JobSucceeded, Name: "poll:hosts", Duration: 12 * time.Millisecond})
		m.RecordAuthFlow("login", "succeeded", "", "password", 62*time.Millisecond)
		m.RecordMailSend(jobs, MailSendMetricEvent{Name: "notifications", Driver: "log", Duration: 2 * time.Millisecond})
		var snapshot bytes.Buffer
		if err := gmetrics.EncodePrometheus(&snapshot, m.Registry().Snapshot()); err != nil {
			t.Fatalf("encode snapshot %d: %v", frame, err)
		}
		if err := os.WriteFile(filepath.Join(output, fmt.Sprintf("%02d.prom", frame)), snapshot.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

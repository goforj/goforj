// Package queuebench measures configured queue producers and workers.
package queuebench

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/goforj/env/v2"
	"github.com/goforj/goforj/lighthouse"
	"github.com/goforj/goforj/lighthouse/benchmark"
	"github.com/goforj/goforj/lighthouse/internal/benchstat"
	"github.com/goforj/goforj/lighthouse/queueview"
	"github.com/goforj/goforj/project/resource"
	"github.com/goforj/queue"
)

// backend carries the configured resources for one suite.
type backend struct {
	queues       queueview.Manager
	discover     func() []resource.Instance
	defaultQueue func(string) string
}

// Suite exposes the configured queue instances to the CLI and console.
func Suite(manager queueview.Manager, discover func() []resource.Instance, defaultQueue func(string) string) benchmark.Suite {
	r := &backend{queues: manager, discover: discover, defaultQueue: defaultQueue}
	return benchmark.Suite{Name: "queue", Instances: r.catalog, Run: func(ctx context.Context, o benchmark.Options) (benchmark.Result, error) {
		return r.runQueue(ctx, o.Instance, o.Duration, o.Concurrency, o.PayloadSize, o.Queue, o.Started)
	}}
}

// catalog resolves the currently configured instances for the operator's selector.
func (r *backend) catalog() []benchmark.Instance {
	instances := r.discover()
	items := make([]benchmark.Instance, 0, len(instances))
	runtimeDrivers := map[string]string{}
	if r.queues != nil {
		for _, instance := range r.queues.Instances() {
			if instance.Queue == nil {
				continue
			}
			runtimeDrivers[benchstat.NormalizedBenchmarkName(instance.Name)] = resource.NormalizeQueueDriver(string(instance.Queue.Driver()))
		}
	}
	for _, instance := range instances {
		driver := benchmarkQueueCatalogDriver(runtimeDrivers, instance.Name, instance.Driver)
		items = append(items, benchmark.Instance{
			Name:   benchstat.NormalizedBenchmarkName(instance.Name),
			Driver: driver,
		})
	}
	return items
}

// benchmarkQueueCatalogDriver prefers the active queue driver over its configuration fallback.
func benchmarkQueueCatalogDriver(runtimeDrivers map[string]string, instanceName, fallback string) string {
	driver := runtimeDrivers[benchstat.NormalizedBenchmarkName(instanceName)]
	if driver != "" {
		return driver
	}
	return resource.NormalizeQueueDriver(fallback)
}

// queueInstances indexes the live queues by their configured names.
func (r *backend) queueInstances() map[string]*queue.Queue {
	out := map[string]*queue.Queue{}
	if r.queues == nil {
		return out
	}
	for _, instance := range r.queues.Instances() {
		if instance.Queue == nil {
			continue
		}
		out[benchstat.NormalizedBenchmarkName(instance.Name)] = instance.Queue
	}
	return out
}

// runQueue selects one queue or the full configured inventory for measurement.
func (r *backend) runQueue(ctx context.Context, instanceName string, duration time.Duration, concurrency, payloadSize int, queueName string, started time.Time) (benchmark.Result, error) {
	concurrency = benchstat.Concurrency(concurrency, 8, 1024)
	if r.queues == nil || r.queues.Default() == nil {
		return benchmark.Result{}, fmt.Errorf("queue benchmark unavailable: queue is not configured")
	}
	if instanceName != "" {
		queueInstance := r.queueInstances()[instanceName]
		if queueInstance == nil {
			return benchmark.Result{}, fmt.Errorf("queue benchmark unavailable: queue instance %q is not configured", instanceName)
		}
		queueName = strings.TrimSpace(queueName)
		if queueName == "" {
			queueName = r.benchmarkQueueDefaultQueue(instanceName)
		}
		return r.runQueueBenchmarkInstance(ctx, queueInstance, duration, concurrency, payloadSize, instanceName, queueName, started)
	}
	return r.runQueueBenchmark(ctx, r.queues, duration, concurrency, payloadSize, queueName, started)
}

// runQueueBenchmark combines throughput and latency across configured queues.
func (r *backend) runQueueBenchmark(ctx context.Context, manager queueview.Manager, duration time.Duration, concurrency, payloadSize int, queueOverride string, started time.Time) (benchmark.Result, error) {
	if manager == nil {
		return benchmark.Result{}, fmt.Errorf("queue benchmark unavailable: queue is not configured")
	}
	instances := manager.Instances()
	perQueue := make([]benchmark.Result, 0, len(instances))
	var totalOps int64
	var totalErrors int64
	var totalOpsPerSec float64
	var weightedP50 float64
	var weightedP95 float64
	var weightedP99 float64
	var totalWeight float64
	var maxElapsedMS int64
	driversSeen := map[string]struct{}{}

	for _, instance := range instances {
		queueInstance := instance.Queue
		if queueInstance == nil {
			continue
		}
		queueName := strings.TrimSpace(queueOverride)
		if queueName == "" {
			queueName = r.benchmarkQueueDefaultQueue(instance.Name)
		}
		report, err := r.runQueueBenchmarkInstance(ctx, queueInstance, duration, concurrency, payloadSize, benchstat.NormalizedBenchmarkName(instance.Name), queueName, started)
		if err != nil {
			return benchmark.Result{}, err
		}
		perQueue = append(perQueue, report)
		totalOps += report.Ops
		totalErrors += report.Errors
		totalOpsPerSec += report.OpsPerSec
		if report.ElapsedMS > maxElapsedMS {
			maxElapsedMS = report.ElapsedMS
		}
		weight := float64(report.Ops)
		if weight <= 0 {
			weight = 1
		}
		totalWeight += weight
		weightedP50 += report.P50MS * weight
		weightedP95 += report.P95MS * weight
		weightedP99 += report.P99MS * weight
		if report.Driver != "" && report.Driver != "-" {
			driversSeen[report.Driver] = struct{}{}
		}
	}
	if len(perQueue) == 0 {
		return benchmark.Result{}, fmt.Errorf("queue benchmark unavailable: queue is not configured")
	}
	if maxElapsedMS <= 0 {
		maxElapsedMS = int64(duration / time.Millisecond)
		if maxElapsedMS <= 0 {
			maxElapsedMS = 1
		}
	}
	if totalWeight <= 0 {
		totalWeight = 1
	}

	instanceRows := make([]map[string]any, 0, len(perQueue))
	for _, report := range perQueue {
		instanceRows = append(instanceRows, map[string]any{
			"name":        fmt.Sprint(report.Extra["instance"]),
			"driver":      report.Driver,
			"queue":       report.Queue,
			"ops":         report.Ops,
			"ops_per_sec": report.OpsPerSec,
			"errors":      report.Errors,
			"p95_ms":      report.P95MS,
			"elapsed_ms":  report.ElapsedMS,
		})
	}

	driverLabel := "-"
	if len(driversSeen) > 0 {
		drivers := make([]string, 0, len(driversSeen))
		for driver := range driversSeen {
			drivers = append(drivers, driver)
		}
		sort.Strings(drivers)
		driverLabel = strings.Join(drivers, ",")
	}

	result := benchmark.Result{
		Suite:       "queue",
		Driver:      driverLabel,
		DurationMS:  int64(duration / time.Millisecond),
		Concurrency: concurrency,
		PayloadSize: payloadSize,
		Queue:       strings.TrimSpace(queueOverride),
		StartedAt:   started.UTC().Format(time.RFC3339),
		CompletedAt: time.Now().UTC().Format(time.RFC3339),
		ElapsedMS:   maxElapsedMS,
		Ops:         totalOps,
		OpsPerSec:   totalOpsPerSec,
		Errors:      totalErrors,
		P50MS:       weightedP50 / totalWeight,
		P95MS:       weightedP95 / totalWeight,
		P99MS:       weightedP99 / totalWeight,
		Extra: map[string]any{
			"instance_count":    len(perQueue),
			"instances":         instanceRows,
			"driver":            driverLabel,
			"throughput_metric": "queue_ops_per_sec",
		},
	}
	benchstat.EnrichBenchmarkResult(&result)
	return result, nil
}

// runQueueBenchmarkInstance measures dispatch and worker completion for one queue.
func (r *backend) runQueueBenchmarkInstance(ctx context.Context, queueInstance *queue.Queue, duration time.Duration, concurrency, payloadSize int, instanceName, queueName string, started time.Time) (benchmark.Result, error) {
	warmup := time.Duration(0)
	startStats, err := queueInstance.Stats(ctx)
	if err != nil {
		return benchmark.Result{}, err
	}
	startCounters := startStats.ByQueue[queueName]
	resumedInitiallyPaused := false
	if startCounters.Paused > 0 {
		if err := queueInstance.Resume(ctx, queueName); err != nil {
			return benchmark.Result{}, fmt.Errorf("queue %q is paused and could not be resumed: %w", queueName, err)
		}
		if err := waitForQueuePauseState(ctx, queueInstance, queueName, false, 3*time.Second); err != nil {
			return benchmark.Result{}, err
		}
		resumedInitiallyPaused = true
	}

	payloadBody, err := json.Marshal(lighthouseBenchmarkQueuePayload{Bytes: payloadSize})
	if err != nil {
		return benchmark.Result{}, err
	}
	runID := newBenchmarkQueueRunID()
	runState := &benchmarkQueueRun{}
	benchmarkQueueRuns.Store(runID, runState)
	defer benchmarkQueueRuns.Delete(runID)
	defer cleanupQueueBenchmarkRun(ctx, queueInstance, queueName, runID)
	payloadBody, err = json.Marshal(lighthouseBenchmarkQueuePayload{
		RunID: runID,
		Bytes: payloadSize,
	})
	if err != nil {
		return benchmark.Result{}, err
	}

	prefillTarget := benchmarkQueuePrefillCount(duration, concurrency)
	var dispatched int64
	var dispatchErrs int64
	prefillStartedAt := time.Now()
	prefillCompletedAt := prefillStartedAt
	pausedBeforePrefill := false
	prefillPauseBlocked := false
	dispatchLatencies := make([]float64, 0, 2048)
	var latMu sync.Mutex

	enqueueWorkers := benchmarkQueueEnqueueWorkers(concurrency)
	runPrefill := func(withPause bool) (bool, bool, error) {
		dispatched = 0
		dispatchErrs = 0
		dispatchLatencies = dispatchLatencies[:0]
		atomic.StoreInt64(&runState.dispatched, 0)
		paused := false
		if withPause {
			if err := queueInstance.Pause(ctx, queueName); err != nil {
				return false, false, fmt.Errorf("pause queue %q before prefill: %w", queueName, err)
			}
			paused = true
		}

		prefillStartedAt = time.Now()
		var dispatchIndex int64
		var pauseBlocked int32
		var wg sync.WaitGroup
		for worker := 0; worker < enqueueWorkers; worker++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for {
					idx := atomic.AddInt64(&dispatchIndex, 1)
					if idx > prefillTarget {
						return
					}
					opStarted := time.Now()
					_, err := queueInstance.Dispatch(ctx,
						queue.NewJob(jobType).
							Payload(payloadBody).
							OnQueue(queueName).
							Timeout(30*time.Second).
							Retry(0),
					)
					if err != nil {
						atomic.AddInt64(&dispatchErrs, 1)
						if withPause && isQueuePausedDispatchErr(err) {
							atomic.StoreInt32(&pauseBlocked, 1)
							return
						}
						continue
					}
					atomic.AddInt64(&dispatched, 1)
					atomic.AddInt64(&runState.dispatched, 1)
					ms := float64(time.Since(opStarted)) / float64(time.Millisecond)
					latMu.Lock()
					dispatchLatencies = append(dispatchLatencies, ms)
					latMu.Unlock()
				}
			}()
		}
		wg.Wait()
		prefillCompletedAt = time.Now()

		blocked := withPause && atomic.LoadInt32(&pauseBlocked) == 1 && dispatched == 0
		if paused {
			if err := queueInstance.Resume(ctx, queueName); err != nil {
				return paused, blocked, fmt.Errorf("resume queue %q after prefill: %w", queueName, err)
			}
			if err := waitForQueuePauseState(ctx, queueInstance, queueName, false, 3*time.Second); err != nil {
				return paused, blocked, err
			}
		}
		return paused, blocked, nil
	}

	var errPrefill error
	pausedBeforePrefill, prefillPauseBlocked, errPrefill = runPrefill(true)
	if errPrefill != nil {
		return benchmark.Result{}, errPrefill
	}
	if prefillPauseBlocked {
		pausedBeforePrefill = false
		_, _, errPrefill = runPrefill(false)
		if errPrefill != nil {
			return benchmark.Result{}, errPrefill
		}
	}

	measureStart := time.Now()
	if prefillPauseBlocked {
		// For drivers where pause blocks dispatch (e.g. workerpool), prefill runs unpaused
		// and jobs can complete during enqueue. In that case, measure the combined window.
		measureStart = prefillStartedAt
	}
	windowCounts := benchstat.InitWindowCounts(duration)
	var windowMu sync.Mutex

	drainTimeout := benchmarkQueueDrainTimeout(duration)
	waitTimeout := time.NewTimer(drainTimeout)
	defer waitTimeout.Stop()
	pollTicker := time.NewTicker(200 * time.Millisecond)
	defer pollTicker.Stop()

	endCounters := startCounters
	var statsProcessedDelta int64
	var statsFailedDelta int64
	var statsArchivedDelta int64
	timedOut := false
	for {
		stats, statErr := queueInstance.Stats(ctx)
		if statErr == nil {
			counters := stats.ByQueue[queueName]
			endCounters = counters
			statsProcessedDelta = counters.Processed - startCounters.Processed
			if statsProcessedDelta < 0 {
				statsProcessedDelta = 0
			}
			if statsProcessedDelta > dispatched {
				statsProcessedDelta = dispatched
			}
			statsFailedDelta = counters.Failed - startCounters.Failed
			if statsFailedDelta < 0 {
				statsFailedDelta = 0
			}
			if statsFailedDelta > dispatched {
				statsFailedDelta = dispatched
			}
			statsArchivedDelta = counters.Archived - startCounters.Archived
			if statsArchivedDelta < 0 {
				statsArchivedDelta = 0
			}
			if statsArchivedDelta > dispatched {
				statsArchivedDelta = dispatched
			}
			accountedByStats := statsProcessedDelta + statsFailedDelta + statsArchivedDelta
			if accountedByStats > dispatched {
				accountedByStats = dispatched
			}
			remainingByStats := dispatched - accountedByStats
			if remainingByStats < 0 {
				remainingByStats = 0
			}
			// Completion is based on benchmark run accounting, not global queue shape.
			if remainingByStats == 0 {
				break
			}
			benchstat.RecordWindowCount(windowCounts, &windowMu, measureStart, time.Now())
		}
		select {
		case <-waitTimeout.C:
			timedOut = true
			stats, _ := queueInstance.Stats(ctx)
			endCounters = stats.ByQueue[queueName]
			statsProcessedDelta = endCounters.Processed - startCounters.Processed
			if statsProcessedDelta < 0 {
				statsProcessedDelta = 0
			}
			if statsProcessedDelta > dispatched {
				statsProcessedDelta = dispatched
			}
			statsFailedDelta = endCounters.Failed - startCounters.Failed
			if statsFailedDelta < 0 {
				statsFailedDelta = 0
			}
			if statsFailedDelta > dispatched {
				statsFailedDelta = dispatched
			}
			statsArchivedDelta = endCounters.Archived - startCounters.Archived
			if statsArchivedDelta < 0 {
				statsArchivedDelta = 0
			}
			if statsArchivedDelta > dispatched {
				statsArchivedDelta = dispatched
			}
			goto done
		case <-pollTicker.C:
			benchstat.RecordWindowCount(windowCounts, &windowMu, measureStart, time.Now())
		}
	}
done:
	completed := time.Now()
	elapsed := completed.Sub(measureStart)
	if elapsed <= 0 {
		elapsed = time.Millisecond
	}
	elapsedMS := int64(elapsed / time.Millisecond)
	if elapsedMS < 1 {
		elapsedMS = 1
	}
	prefillElapsed := prefillCompletedAt.Sub(prefillStartedAt)
	if prefillElapsed <= 0 {
		prefillElapsed = time.Millisecond
	}
	drainElapsed := completed.Sub(measureStart)
	if drainElapsed < 0 {
		drainElapsed = 0
	}
	localProcessed := atomic.LoadInt64(&runState.processed)
	localFailed := atomic.LoadInt64(&runState.failed)
	if dispatched > 0 && localProcessed == 0 && timedOut {
		return benchmark.Result{}, fmt.Errorf(
			"queue benchmark timed out with no processed jobs (queue=%s, dispatched=%d); ensure workers are running and queue is unpaused",
			queueName,
			dispatched,
		)
	}
	processedDelta := statsProcessedDelta
	if localProcessed > processedDelta {
		processedDelta = localProcessed
	}
	if processedDelta > dispatched {
		processedDelta = dispatched
	}
	failedDelta := statsFailedDelta
	if localFailed > failedDelta {
		failedDelta = localFailed
	}
	if failedDelta > dispatched {
		failedDelta = dispatched
	}
	archivedDelta := statsArchivedDelta
	if archivedDelta < 0 {
		archivedDelta = 0
	}
	if archivedDelta > dispatched {
		archivedDelta = dispatched
	}
	queueFailedDelta := endCounters.Failed - startCounters.Failed
	if queueFailedDelta < 0 {
		queueFailedDelta = 0
	}
	queueArchivedDelta := endCounters.Archived - startCounters.Archived
	if queueArchivedDelta < 0 {
		queueArchivedDelta = 0
	}
	p50, p95, p99 := benchstat.LatencyPercentiles(dispatchLatencies)
	configuredDriver := r.benchmarkQueueConfiguredDriver(instanceName)
	driver := resource.NormalizeQueueDriver(string(queueInstance.Driver()))
	if driver == "" {
		driver = configuredDriver
	}

	result := benchmark.Result{
		Suite:       "queue",
		Driver:      driver,
		DurationMS:  int64(duration / time.Millisecond),
		Concurrency: concurrency,
		PayloadSize: payloadSize,
		Queue:       queueName,
		StartedAt:   started.UTC().Format(time.RFC3339),
		CompletedAt: completed.UTC().Format(time.RFC3339),
		ElapsedMS:   elapsedMS,
		Ops:         processedDelta,
		OpsPerSec:   float64(processedDelta) / elapsed.Seconds(),
		Errors:      failedDelta + dispatchErrs,
		P50MS:       p50,
		P95MS:       p95,
		P99MS:       p99,
		Extra: map[string]any{
			"instance":                 instanceName,
			"run_id":                   runID,
			"prefill_target":           prefillTarget,
			"prefill_dispatched":       dispatched,
			"dispatched":               dispatched,
			"dispatch_errors":          dispatchErrs,
			"processed_delta":          processedDelta,
			"failed_delta":             failedDelta,
			"archived_delta":           archivedDelta,
			"queue_failed_delta":       queueFailedDelta,
			"queue_archived_delta":     queueArchivedDelta,
			"processed_from_stats":     statsProcessedDelta,
			"processed_from_local":     localProcessed,
			"failed_from_stats":        statsFailedDelta,
			"failed_from_local":        localFailed,
			"start_pending":            startCounters.Pending,
			"end_pending":              endCounters.Pending,
			"start_active":             startCounters.Active,
			"end_active":               endCounters.Active,
			"latency_metric":           "enqueue_ms",
			"throughput_metric":        "processed_jobs_per_sec_drain_only",
			"warmup_ms":                int64(warmup / time.Millisecond),
			"window_ms":                1000,
			"window_dispatch":          benchstat.BuildWindowOps(windowCounts),
			"effective_concurrency":    enqueueWorkers,
			"prefill_elapsed_ms":       int64(prefillElapsed / time.Millisecond),
			"drain_elapsed_ms":         int64(drainElapsed / time.Millisecond),
			"drain_timeout_ms":         int64(drainTimeout / time.Millisecond),
			"timed_out":                timedOut,
			"queue_paused_prefill":     pausedBeforePrefill,
			"prefill_pause_blocked":    prefillPauseBlocked,
			"configured_queue_workers": env.Get("QUEUE_WORKERS", ""),
			"configured_driver":        configuredDriver,
			"resumed_initially_paused": resumedInitiallyPaused,
		},
	}
	benchstat.EnrichBenchmarkResult(&result)
	return result, nil
}

// cleanupQueueBenchmarkRun retires jobs belonging to the finished benchmark.
func cleanupQueueBenchmarkRun(ctx context.Context, queueInstance *queue.Queue, queueName, runID string) {
	if queueInstance == nil || strings.TrimSpace(queueName) == "" || strings.TrimSpace(runID) == "" {
		return
	}
	states := []queue.JobState{
		queue.JobStatePending,
		queue.JobStateScheduled,
		queue.JobStateRetry,
		queue.JobStateArchived,
		queue.JobStateCompleted,
	}
	for _, state := range states {
		page := 1
		for {
			list, err := queueInstance.ListJobs(ctx, queue.ListJobsOptions{
				Queue:    queueName,
				State:    state,
				Page:     page,
				PageSize: 200,
			})
			if err != nil {
				return
			}
			if len(list.Jobs) == 0 {
				break
			}
			for _, job := range list.Jobs {
				if job.Type != jobType {
					continue
				}
				var payload lighthouseBenchmarkQueuePayload
				if err := json.Unmarshal([]byte(job.Payload), &payload); err != nil {
					continue
				}
				if payload.RunID != runID {
					continue
				}
				_ = queueInstance.DeleteJob(ctx, queueName, job.ID)
			}
			page++
		}
	}
}

// benchmarkQueueConfiguredDriver resolves the driver configured for the selected queue.
func (r *backend) benchmarkQueueConfiguredDriver(name string) string {
	instances := r.discover()
	normalizedName := benchstat.NormalizedBenchmarkName(name)
	for _, instance := range instances {
		if benchstat.NormalizedBenchmarkName(instance.Name) != normalizedName {
			continue
		}
		return resource.NormalizeQueueDriver(instance.Driver)
	}
	return ""
}

// benchmarkQueueDefaultQueue resolves the physical queue for the App instance.
func (r *backend) benchmarkQueueDefaultQueue(name string) string {
	return r.defaultQueue(name)
}

// benchmarkQueuePrefillCount bounds the starting backlog for a timed run.
func benchmarkQueuePrefillCount(duration time.Duration, concurrency int) int64 {
	_ = duration
	_ = concurrency
	raw := strings.TrimSpace(env.Get("BENCHMARK_QUEUE_PREFILL_COUNT", ""))
	if raw == "" {
		return benchmarkQueuePrefillDefault
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || v <= 0 {
		return benchmarkQueuePrefillDefault
	}
	return v
}

// benchmarkQueueEnqueueWorkers selects the number of concurrent producers.
func benchmarkQueueEnqueueWorkers(concurrency int) int {
	workers := concurrency * 4
	if workers < 1 {
		workers = 1
	}
	if workers > 256 {
		workers = 256
	}
	return workers
}

// benchmarkQueueDrainTimeout bounds the time spent waiting for benchmark jobs.
func benchmarkQueueDrainTimeout(duration time.Duration) time.Duration {
	raw := strings.TrimSpace(env.Get("BENCHMARK_QUEUE_DRAIN_TIMEOUT_MS", ""))
	if raw != "" {
		if ms, err := strconv.Atoi(raw); err == nil && ms > 0 {
			return time.Duration(ms) * time.Millisecond
		}
	}
	if duration <= 0 {
		return 90 * time.Second
	}
	timeout := duration * 4
	if timeout < 45*time.Second {
		timeout = 45 * time.Second
	}
	if timeout > benchmarkQueueDrainMax {
		timeout = benchmarkQueueDrainMax
	}
	return timeout
}

// isQueuePausedDispatchErr identifies an expected rejection while a queue is paused.
func isQueuePausedDispatchErr(err error) bool {
	if err == nil {
		return false
	}
	return strings.Contains(strings.ToLower(err.Error()), "queue is paused")
}

// waitForQueuePauseState waits for the backend to report the requested state.
func waitForQueuePauseState(
	ctx context.Context,
	queueInstance *queue.Queue,
	queueName string,
	paused bool,
	timeout time.Duration,
) error {
	deadline := time.Now().Add(timeout)
	for {
		stats, err := queueInstance.Stats(ctx)
		if err == nil {
			counters := stats.ByQueue[queueName]
			isPaused := counters.Paused > 0
			if isPaused == paused {
				return nil
			}
		}
		if time.Now().After(deadline) {
			if paused {
				return fmt.Errorf("queue %q did not enter paused state in time", queueName)
			}
			return fmt.Errorf("queue %q did not resume in time", queueName)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

const jobType = "lighthouse:benchmark"

type benchmarkQueueRun struct {
	dispatched int64
	processed  int64
	failed     int64
}

type lighthouseBenchmarkQueuePayload struct {
	RunID string `json:"run_id"`
	Bytes int    `json:"bytes"`
}

var (
	benchmarkQueuePrefillDefault = int64(100000)
	benchmarkQueueDrainMax       = 3 * time.Minute
	benchmarkQueueRunSeq         int64
	benchmarkQueueRuns           sync.Map // map[string]*benchmarkQueueRun
)

// newBenchmarkQueueRunID distinguishes concurrent runs within a worker process.
func newBenchmarkQueueRunID() string {
	seq := atomic.AddInt64(&benchmarkQueueRunSeq, 1)
	return fmt.Sprintf("%d-%d", time.Now().UnixNano(), seq)
}

// handleLighthouseBenchmarkQueueTask records worker completion against the originating run.
func handleLighthouseBenchmarkQueueTask(_ context.Context, msg queue.Message) error {
	var payload lighthouseBenchmarkQueuePayload
	if err := msg.Bind(&payload); err != nil {
		if payload.RunID != "" {
			if raw, ok := benchmarkQueueRuns.Load(payload.RunID); ok {
				if run, cast := raw.(*benchmarkQueueRun); cast && run != nil {
					atomic.AddInt64(&run.failed, 1)
				}
			}
		}
		return err
	}
	if payload.Bytes > 0 {
		_ = bytes.Repeat([]byte{'x'}, payload.Bytes)
	}
	if payload.RunID != "" {
		if raw, ok := benchmarkQueueRuns.Load(payload.RunID); ok {
			if run, cast := raw.(*benchmarkQueueRun); cast && run != nil {
				atomic.AddInt64(&run.processed, 1)
			}
		}
	}
	return nil
}

// Worker connects live queues to the console and installs their benchmark task.
func Worker(queues queueview.Manager) lighthouse.Capability {
	return queueview.Commands(queues, func(q *queue.Queue) { q.Register(jobType, handleLighthouseBenchmarkQueueTask) })
}

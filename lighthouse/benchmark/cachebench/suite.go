// Package cachebench measures the cache stores configured for an App.
package cachebench

import (
	"bytes"
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/goforj/cache"
	"github.com/goforj/cache/cachecore"
	"github.com/goforj/env/v2"
	"github.com/goforj/goforj/lighthouse/benchmark"
	"github.com/goforj/goforj/lighthouse/cacheview"
	"github.com/goforj/goforj/lighthouse/internal/benchstat"
	"github.com/goforj/goforj/project/resource"
	"github.com/goforj/str/v2"
)

// backend carries the configured resources for one suite.
type backend struct {
	caches   cacheview.Manager
	discover func() []resource.Instance
}

// Suite exposes the configured cache instances to the CLI and console.
func Suite(manager cacheview.Manager, discover func() []resource.Instance) benchmark.Suite {
	r := &backend{caches: manager, discover: discover}
	return benchmark.Suite{Name: "cache", Instances: r.catalog, Run: func(ctx context.Context, o benchmark.Options) (benchmark.Result, error) {
		return r.runCache(ctx, o.Instance, o.Duration, o.Concurrency, o.PayloadSize, o.Started)
	}}
}

// catalog projects generated stores into the bounded Lighthouse benchmark catalog.
func (r *backend) catalog() []benchmark.Instance {
	instances := r.discover()
	items := make([]benchmark.Instance, 0, len(instances))
	for _, instance := range instances {
		items = append(items, benchmark.Instance{
			Name:   benchstat.NormalizedBenchmarkName(instance.Name),
			Driver: resource.NormalizeCacheDriver(instance.Driver),
		})
	}
	return items
}

// cacheInstances indexes the live stores by the normalized names accepted by console requests.
func (r *backend) cacheInstances() map[string]*cache.Cache {
	out := map[string]*cache.Cache{}
	if r.caches == nil {
		return out
	}
	for _, instance := range r.caches.Instances() {
		if instance.Store == nil {
			continue
		}
		out[benchstat.NormalizedBenchmarkName(instance.Name)] = instance.Store
	}
	return out
}

// runCache rejects unavailable App-local Cache support before invoking the shared benchmark implementation.
func (r *backend) runCache(ctx context.Context, instanceName string, duration time.Duration, concurrency, payloadSize int, started time.Time) (benchmark.Result, error) {
	concurrency = benchstat.Concurrency(concurrency, 8, 256)
	if r.caches == nil || r.caches.Default() == nil {
		return benchmark.Result{}, fmt.Errorf("cache benchmark unavailable: cache store is not configured")
	}
	if instanceName != "" {
		cacheInstance := r.cacheInstances()[instanceName]
		if cacheInstance == nil {
			return benchmark.Result{}, fmt.Errorf("cache benchmark unavailable: cache instance %q is not configured", instanceName)
		}
		return runCacheBenchmarkStore(ctx, cacheInstance, instanceName, duration, concurrency, payloadSize, started), nil
	}
	return runCacheBenchmark(ctx, r.caches, duration, concurrency, payloadSize, started)
}

// runCacheBenchmark combines the measurements from every configured store.
func runCacheBenchmark(ctx context.Context, manager cacheview.Manager, duration time.Duration, concurrency, payloadSize int, started time.Time) (benchmark.Result, error) {
	if manager == nil {
		return benchmark.Result{}, fmt.Errorf("cache benchmark unavailable: cache store is not configured")
	}
	instances := manager.Instances()
	perStore := make([]benchmark.Result, 0, len(instances))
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
		cacheInstance := instance.Store
		if cacheInstance == nil {
			continue
		}
		report := runCacheBenchmarkStore(ctx, cacheInstance, benchstat.NormalizedBenchmarkName(instance.Name), duration, concurrency, payloadSize, started)
		perStore = append(perStore, report)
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
	if len(perStore) == 0 {
		return benchmark.Result{}, fmt.Errorf("cache benchmark unavailable: cache store is not configured")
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

	storeRows := make([]map[string]any, 0, len(perStore))
	for _, report := range perStore {
		storeRows = append(storeRows, map[string]any{
			"name":        report.Queue,
			"driver":      report.Driver,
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
		Suite:       "cache",
		Driver:      driverLabel,
		DurationMS:  int64(duration / time.Millisecond),
		Concurrency: concurrency,
		PayloadSize: payloadSize,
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
			"instance_count":    len(perStore),
			"instances":         storeRows,
			"driver":            driverLabel,
			"configured_driver": driverLabel,
			"throughput_metric": "cache_ops_per_sec",
		},
	}
	benchstat.EnrichBenchmarkResult(&result)
	return result, nil
}

// runCacheBenchmarkStore exercises one store and reports its latency distribution.
func runCacheBenchmarkStore(ctx context.Context, cacheInstance *cache.Cache, cacheName string, duration time.Duration, concurrency, payloadSize int, started time.Time) benchmark.Result {
	store := cacheInstance.Store()
	payload := bytes.Repeat([]byte{'a'}, payloadSize)
	var ops int64
	var errs int64
	latencies := make([]float64, 0, 2048)
	var latMu sync.Mutex
	warmup := benchstat.Warmup(duration)
	measureStart := started.Add(warmup)
	deadline := measureStart.Add(duration)
	runPrefix := fmt.Sprintf("lighthouse:bench:%d:%s", started.UnixNano(), cacheName)
	windowCounts := benchstat.InitWindowCounts(duration)
	var windowMu sync.Mutex
	workerSeqs := make([]int, concurrency)
	var wg sync.WaitGroup
	for worker := 0; worker < concurrency; worker++ {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			seq := 0
			for {
				now := time.Now()
				if now.After(deadline) {
					workerSeqs[workerID] = seq
					return
				}
				measured := !now.Before(measureStart)
				key := fmt.Sprintf("%s:%d:%d", runPrefix, workerID, seq)
				seq++
				opStarted := time.Now()
				if err := store.Set(ctx, key, payload, 2*time.Minute); err != nil {
					if measured {
						atomic.AddInt64(&errs, 1)
					}
					continue
				}
				_, ok, err := store.Get(ctx, key)
				if err != nil || !ok {
					if measured {
						atomic.AddInt64(&errs, 1)
					}
					continue
				}
				if measured {
					atomic.AddInt64(&ops, 1)
					ms := float64(time.Since(opStarted)) / float64(time.Millisecond)
					latMu.Lock()
					latencies = append(latencies, ms)
					latMu.Unlock()
					benchstat.RecordWindowCount(windowCounts, &windowMu, measureStart, time.Now())
				}
			}
		}(worker)
	}
	wg.Wait()

	completed := time.Now()
	elapsed := completed.Sub(measureStart)
	if elapsed <= 0 {
		elapsed = time.Millisecond
	}
	p50, p95, p99 := benchstat.LatencyPercentiles(latencies)
	driver := detectCacheDriver(cacheInstance, cacheName)
	result := benchmark.Result{
		Suite:       "cache",
		Driver:      driver,
		DurationMS:  int64(duration / time.Millisecond),
		Concurrency: concurrency,
		PayloadSize: payloadSize,
		Queue:       cacheName,
		StartedAt:   started.UTC().Format(time.RFC3339),
		CompletedAt: completed.UTC().Format(time.RFC3339),
		ElapsedMS:   int64(elapsed / time.Millisecond),
		Ops:         ops,
		OpsPerSec:   float64(ops) / elapsed.Seconds(),
		Errors:      errs,
		P50MS:       p50,
		P95MS:       p95,
		P99MS:       p99,
		Extra: map[string]any{
			"driver":            driver,
			"configured_driver": driver,
			"warmup_ms":         int64(warmup / time.Millisecond),
			"window_ms":         1000,
			"window_ops":        benchstat.BuildWindowOps(windowCounts),
			"window_type":       "steady_state",
		},
	}
	benchstat.EnrichBenchmarkResult(&result)
	cleanupCacheBenchmarkRun(ctx, store, runPrefix, workerSeqs)
	return result
}

// cleanupCacheBenchmarkRun removes only keys created by this run.
func cleanupCacheBenchmarkRun(ctx context.Context, store cachecore.Store, runPrefix string, workerSeqs []int) {
	for workerID, seqs := range workerSeqs {
		for seq := 0; seq < seqs; seq++ {
			_ = store.Delete(ctx, fmt.Sprintf("%s:%d:%d", runPrefix, workerID, seq))
		}
	}
}

// detectCacheDriver identifies the active store for the result table.
func detectCacheDriver(cacheInstance *cache.Cache, cacheName string) string {
	allowed := []string{
		string(cachecore.DriverNull),
		string(cachecore.DriverFile),
		string(cachecore.DriverMemory),
		string(cachecore.DriverMemcached),
		string(cachecore.DriverDynamo),
		string(cachecore.DriverSQL),
		string(cachecore.DriverRedis),
		string(cachecore.DriverNATS),
	}
	key := "CACHE_DRIVER"
	if benchstat.NormalizedBenchmarkName(cacheName) != "default" {
		key = "CACHE_" + strings.ToUpper(cacheName) + "_DRIVER"
	}
	configured := str.Of(env.GetEnum(key, env.Get("CACHE_DRIVER", string(cachecore.DriverMemory)), allowed)).Trim().ToLower().String()
	candidates := []string{
		string(cacheInstance.Driver()),
		configured,
		strings.ToLower(fmt.Sprintf("%T", cacheInstance.Store())),
	}
	for _, candidate := range candidates {
		if candidate == "" {
			continue
		}
		if normalized := resource.NormalizeCacheDriver(candidate); normalized != "" {
			return normalized
		}
	}
	if normalized := resource.NormalizeCacheDriver(configured); normalized != "" {
		return normalized
	}
	return string(cachecore.DriverMemory)
}

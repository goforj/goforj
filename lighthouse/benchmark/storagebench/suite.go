// Package storagebench measures configured storage disks.
package storagebench

import (
	"bytes"
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/goforj/goforj/lighthouse/benchmark"
	"github.com/goforj/goforj/lighthouse/internal/benchstat"
	"github.com/goforj/goforj/lighthouse/storageview"
	"github.com/goforj/goforj/project/resource"
	"github.com/goforj/storage"
)

// backend carries the configured resources for one suite.
type backend struct {
	storages storageview.Manager
	discover func() []resource.Instance
}

// Suite exposes the configured storage instances to the CLI and console.
func Suite(manager storageview.Manager, discover func() []resource.Instance) benchmark.Suite {
	r := &backend{storages: manager, discover: discover}
	return benchmark.Suite{Name: "storage", Instances: r.catalog, Run: func(ctx context.Context, o benchmark.Options) (benchmark.Result, error) {
		return r.runStorage(ctx, o.Instance, o.Duration, o.Concurrency, o.PayloadSize, o.Started)
	}}
}

// catalog projects generated disks into the bounded Lighthouse benchmark catalog.
func (r *backend) catalog() []benchmark.Instance {
	instances := r.discover()
	items := make([]benchmark.Instance, 0, len(instances))
	for _, instance := range instances {
		items = append(items, benchmark.Instance{
			Name:   benchstat.NormalizedBenchmarkName(instance.Name),
			Driver: resource.NormalizeStorageDriver(instance.Driver),
		})
	}
	return items
}

// storageInstances omits nil disks so an unavailable backend is never advertised as runnable.
func (r *backend) storageInstances() map[string]storage.Storage {
	out := map[string]storage.Storage{}
	if r.storages == nil {
		return out
	}
	for _, instance := range r.storages.Instances() {
		if instance.Disk == nil {
			continue
		}
		out[benchstat.NormalizedBenchmarkName(instance.Name)] = instance.Disk
	}
	return out
}

// runStorage rejects unavailable App-local Storage before invoking the shared benchmark implementation.
func (r *backend) runStorage(ctx context.Context, instanceName string, duration time.Duration, concurrency, payloadSize int, started time.Time) (benchmark.Result, error) {
	concurrency = benchstat.Concurrency(concurrency, 8, 128)
	if r.storages == nil || r.storages.Default() == nil {
		return benchmark.Result{}, fmt.Errorf("storage benchmark unavailable: storage is not configured")
	}
	if instanceName != "" {
		disk := r.storageInstances()[instanceName]
		if disk == nil {
			return benchmark.Result{}, fmt.Errorf("storage benchmark unavailable: storage instance %q is not configured", instanceName)
		}
		return r.runStorageBenchmarkDisk(ctx, disk, instanceName, duration, concurrency, payloadSize, started), nil
	}
	return r.runStorageBenchmark(ctx, r.storages, duration, concurrency, payloadSize, started)
}

// runStorageBenchmark selects the default generated disk before starting a bounded benchmark run.
func (r *backend) runStorageBenchmark(ctx context.Context, manager storageview.Manager, duration time.Duration, concurrency, payloadSize int, started time.Time) (benchmark.Result, error) {
	if manager == nil {
		return benchmark.Result{}, fmt.Errorf("storage benchmark unavailable: storage is not configured")
	}
	instances := manager.Instances()
	perDisk := make([]benchmark.Result, 0, len(instances))
	var totalOps int64
	var totalErrors int64
	var totalOpsPerSec float64
	var totalWriteOps int64
	var totalReadOps int64
	var totalDeleteOps int64
	var weightedP50 float64
	var weightedP95 float64
	var weightedP99 float64
	var totalWeight float64
	var maxElapsedMS int64
	driversSeen := map[string]struct{}{}

	for _, instance := range instances {
		disk := instance.Disk
		if disk == nil {
			continue
		}
		report := r.runStorageBenchmarkDisk(ctx, disk, benchstat.NormalizedBenchmarkName(instance.Name), duration, concurrency, payloadSize, started)
		perDisk = append(perDisk, report)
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
		if report.Extra != nil {
			if v, ok := report.Extra["write_ops"].(int64); ok {
				totalWriteOps += v
			}
			if v, ok := report.Extra["read_ops"].(int64); ok {
				totalReadOps += v
			}
			if v, ok := report.Extra["delete_ops"].(int64); ok {
				totalDeleteOps += v
			}
		}
		if report.Driver != "" && report.Driver != "-" {
			driversSeen[report.Driver] = struct{}{}
		}
	}
	if len(perDisk) == 0 {
		return benchmark.Result{}, fmt.Errorf("storage benchmark unavailable: storage is not configured")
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

	diskRows := make([]map[string]any, 0, len(perDisk))
	for _, report := range perDisk {
		diskRows = append(diskRows, map[string]any{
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
		Suite:       "storage",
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
			"instance_count":    len(perDisk),
			"instances":         diskRows,
			"write_ops":         totalWriteOps,
			"read_ops":          totalReadOps,
			"delete_ops":        totalDeleteOps,
			"driver":            driverLabel,
			"throughput_metric": "storage_ops_per_sec",
		},
	}
	benchstat.EnrichBenchmarkResult(&result)
	return result, nil
}

// runStorageBenchmarkDisk isolates benchmark objects under a run prefix so cleanup never touches App data.
func (r *backend) runStorageBenchmarkDisk(ctx context.Context, disk storage.Storage, diskName string, duration time.Duration, concurrency, payloadSize int, started time.Time) benchmark.Result {
	payload := bytes.Repeat([]byte{'s'}, payloadSize)
	var ops int64
	var errs int64
	var writeOps int64
	var readOps int64
	var deleteOps int64
	latencies := make([]float64, 0, 2048)
	var latMu sync.Mutex
	warmup := benchstat.Warmup(duration)
	measureStart := started.Add(warmup)
	deadline := measureStart.Add(duration)
	runPrefix := fmt.Sprintf("lighthouse/bench/%d/%s", started.UnixNano(), diskName)
	windowCounts := benchstat.InitWindowCounts(duration)
	var windowMu sync.Mutex
	var wg sync.WaitGroup
	for worker := 0; worker < concurrency; worker++ {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			seq := 0
			for {
				now := time.Now()
				if now.After(deadline) {
					return
				}
				measured := !now.Before(measureStart)
				key := fmt.Sprintf("%s/%d/%d.bin", runPrefix, workerID, seq)
				seq++
				opStarted := time.Now()
				if err := disk.Put(ctx, key, payload); err != nil {
					if measured {
						atomic.AddInt64(&errs, 1)
					}
					continue
				}
				if measured {
					atomic.AddInt64(&writeOps, 1)
				}
				data, err := disk.Get(ctx, key)
				if err != nil || !bytes.Equal(data, payload) {
					if measured {
						atomic.AddInt64(&errs, 1)
					}
					_ = disk.Delete(ctx, key)
					continue
				}
				if measured {
					atomic.AddInt64(&readOps, 1)
				}
				if err := disk.Delete(ctx, key); err != nil {
					if measured {
						atomic.AddInt64(&errs, 1)
					}
					continue
				}
				if measured {
					atomic.AddInt64(&deleteOps, 1)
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
	driver := "-"
	for _, instance := range r.discover() {
		if benchstat.NormalizedBenchmarkName(instance.Name) == benchstat.NormalizedBenchmarkName(diskName) {
			driver = resource.NormalizeStorageDriver(instance.Driver)
			break
		}
	}
	result := benchmark.Result{
		Suite:       "storage",
		Driver:      driver,
		DurationMS:  int64(duration / time.Millisecond),
		Concurrency: concurrency,
		PayloadSize: payloadSize,
		Queue:       diskName,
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
			"write_ops":         writeOps,
			"read_ops":          readOps,
			"delete_ops":        deleteOps,
			"driver":            driver,
			"warmup_ms":         int64(warmup / time.Millisecond),
			"window_ms":         1000,
			"window_ops":        benchstat.BuildWindowOps(windowCounts),
			"throughput_metric": "storage_ops_per_sec",
		},
	}
	benchstat.EnrichBenchmarkResult(&result)
	cleanupStorageBenchmarkRun(ctx, disk, runPrefix)
	return result
}

// cleanupStorageBenchmarkRun removes only entries created beneath the benchmark run prefix.
func cleanupStorageBenchmarkRun(ctx context.Context, disk storage.Storage, prefix string) {
	paths := storageBenchmarkPaths(ctx, disk, prefix)
	for _, path := range paths {
		_ = disk.Delete(ctx, path)
	}
}

// storageBenchmarkPaths orders run-owned entries deepest first so directory cleanup is safe.
func storageBenchmarkPaths(ctx context.Context, disk storage.Storage, prefix string) []string {
	if strings.TrimSpace(prefix) == "" {
		return nil
	}
	seen := map[string]struct{}{}
	if err := disk.Walk(ctx, prefix, func(entry storage.Entry) error {
		if entry.Path == "" {
			return nil
		}
		seen[entry.Path] = struct{}{}
		return nil
	}); err == nil {
		seen[prefix] = struct{}{}
		paths := make([]string, 0, len(seen))
		for path := range seen {
			paths = append(paths, path)
		}
		sort.Slice(paths, func(i, j int) bool {
			return depth(paths[i]) > depth(paths[j])
		})
		return paths
	}
	paths := storageBenchmarkPathsRecursive(ctx, disk, prefix, seen)
	sort.Slice(paths, func(i, j int) bool {
		return depth(paths[i]) > depth(paths[j])
	})
	return paths
}

// storageBenchmarkPathsRecursive bounds traversal to the benchmark prefix while avoiding duplicate backend entries.
func storageBenchmarkPathsRecursive(ctx context.Context, disk storage.Storage, prefix string, seen map[string]struct{}) []string {
	if prefix == "" {
		return nil
	}
	if _, ok := seen[prefix]; ok {
		return nil
	}
	seen[prefix] = struct{}{}

	entries, err := disk.List(ctx, prefix)
	if err != nil {
		return []string{prefix}
	}

	paths := make([]string, 0, len(entries)+1)
	for _, entry := range entries {
		child := entry.Path
		if child == "" {
			continue
		}
		if entry.IsDir {
			paths = append(paths, storageBenchmarkPathsRecursive(ctx, disk, child, seen)...)
			continue
		}
		if _, ok := seen[child]; ok {
			continue
		}
		seen[child] = struct{}{}
		paths = append(paths, child)
	}

	return append(paths, prefix)
}

// depth supplies deterministic deepest-first ordering for Storage benchmark cleanup.
func depth(path string) int {
	if path == "" {
		return 0
	}
	return strings.Count(path, "/")
}

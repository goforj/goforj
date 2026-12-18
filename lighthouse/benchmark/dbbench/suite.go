// Package dbbench measures configured SQL connections.
package dbbench

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math/rand"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"database/sql"
	"goforj.dev/env/v3"
	"goforj.dev/lighthouse/benchmark"
	"goforj.dev/lighthouse/internal/benchstat"
	"goforj.dev/project/resource"
)

// backend carries the configured resources for one suite.
type backend struct {
	db       Connections
	discover func() []resource.Instance
}

// Connections resolves the live SQL connection selected by the operator.
type Connections interface {
	// SQL resolves a configured connection by its App name.
	SQL(string) (*sql.DB, string, error)
}

// Suite exposes the configured db instances to the CLI and console.
func Suite(manager Connections, discover func() []resource.Instance) benchmark.Suite {
	r := &backend{db: manager, discover: discover}
	return benchmark.Suite{Name: "db", Instances: r.catalog, Run: func(ctx context.Context, o benchmark.Options) (benchmark.Result, error) {
		return r.runDB(ctx, o.Instance, o.Duration, o.Concurrency, o.PayloadSize, o.Started)
	}}
}

// catalog projects generated connections into the bounded Lighthouse benchmark catalog.
func (r *backend) catalog() []benchmark.Instance {
	instances := r.discover()
	items := make([]benchmark.Instance, 0, len(instances))
	for _, instance := range instances {
		items = append(items, benchmark.Instance{
			Name:   benchstat.NormalizedBenchmarkName(instance.Name),
			Driver: resource.NormalizeDBDriver(instance.Driver),
		})
	}
	return items
}

// runDB rejects unavailable App-local Database support before starting a benchmark.
func (r *backend) runDB(ctx context.Context, instanceName string, duration time.Duration, concurrency, payloadSize int, started time.Time) (benchmark.Result, error) {
	concurrency = benchstat.Concurrency(concurrency, 8, 128)
	if r.db == nil {
		return benchmark.Result{}, fmt.Errorf("database benchmark unavailable: db connection is not configured")
	}
	if instanceName != "" {
		report, err := runDBBenchmarkConnection(ctx, r.db, instanceName, duration, concurrency, payloadSize, started)
		if err != nil {
			return benchmark.Result{}, err
		}
		if report.Extra == nil {
			report.Extra = map[string]any{}
		}
		report.Extra["instance"] = instanceName
		return report, nil
	}
	return r.runDBBenchmark(ctx, r.db, duration, concurrency, payloadSize, started)
}

// runDBBenchmark selects a generated connection before starting a bounded benchmark run.
func (r *backend) runDBBenchmark(
	ctx context.Context,
	dbConnections Connections,
	duration time.Duration,
	concurrency int,
	payloadSize int,
	started time.Time,
) (benchmark.Result, error) {
	connectionNames := make([]string, 0, len(r.discover()))
	for _, instance := range r.discover() {
		connectionNames = append(connectionNames, benchstat.NormalizedBenchmarkName(instance.Name))
	}
	if len(connectionNames) == 0 {
		connectionNames = []string{"default"}
	}

	perConnection := make([]benchmark.Result, 0, len(connectionNames))
	var totalOps int64
	var totalErrors int64
	var totalReadOps int64
	var totalUpdateOps int64
	var totalWriteOps int64
	var totalSeedRows int64
	var weightedP50 float64
	var weightedP95 float64
	var weightedP99 float64
	var totalWeight float64
	var totalOpsPerSec float64
	var maxElapsedMS int64
	errClasses := map[string]int64{}
	driversSeen := map[string]struct{}{}

	for _, name := range connectionNames {
		report, err := runDBBenchmarkConnection(ctx, dbConnections, name, duration, concurrency, payloadSize, started)
		if err != nil {
			return benchmark.Result{}, err
		}
		perConnection = append(perConnection, report)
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
			if v, ok := report.Extra["read_ops"].(int64); ok {
				totalReadOps += v
			}
			if v, ok := report.Extra["update_ops"].(int64); ok {
				totalUpdateOps += v
			}
			if v, ok := report.Extra["write_ops"].(int64); ok {
				totalWriteOps += v
			}
			if v, ok := report.Extra["seed_rows"].(int); ok {
				totalSeedRows += int64(v)
			}
			if cls, ok := report.Extra["error_classes"].(map[string]int64); ok {
				for key, count := range cls {
					errClasses[key] += count
				}
			}
		}
		if report.Driver != "" {
			driversSeen[report.Driver] = struct{}{}
		}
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

	connectionRows := make([]map[string]any, 0, len(perConnection))
	for _, report := range perConnection {
		row := map[string]any{
			"name":        report.Queue,
			"driver":      report.Driver,
			"ops":         report.Ops,
			"ops_per_sec": report.OpsPerSec,
			"errors":      report.Errors,
			"p95_ms":      report.P95MS,
			"elapsed_ms":  report.ElapsedMS,
		}
		connectionRows = append(connectionRows, row)
	}

	driverLabel := "-"
	if len(driversSeen) > 0 {
		drivers := make([]string, 0, len(driversSeen))
		for d := range driversSeen {
			drivers = append(drivers, d)
		}
		sort.Strings(drivers)
		driverLabel = strings.Join(drivers, ",")
	}

	result := benchmark.Result{
		Suite:       "db",
		Driver:      driverLabel,
		DurationMS:  int64(duration / time.Millisecond),
		Concurrency: concurrency,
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
			"profile":           "mixed",
			"connection_count":  len(perConnection),
			"connections":       connectionRows,
			"read_ops":          totalReadOps,
			"update_ops":        totalUpdateOps,
			"write_ops":         totalWriteOps,
			"seed_rows":         totalSeedRows,
			"driver":            driverLabel,
			"throughput_metric": "db_ops_per_sec",
			"error_classes":     errClasses,
		},
	}
	benchstat.EnrichBenchmarkResult(&result)
	return result, nil
}

// runDBBenchmarkConnection confines writes to run-owned identifiers and records bounded latency samples.
func runDBBenchmarkConnection(
	ctx context.Context,
	dbConnections Connections,
	connectionName string,
	duration time.Duration,
	concurrency int,
	payloadSize int,
	started time.Time,
) (benchmark.Result, error) {
	warmup := benchstat.Warmup(duration)
	db, dialect, err := dbConnections.SQL(connectionName)
	if err != nil {
		return benchmark.Result{}, err
	}
	if _, err := db.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS lighthouse_benchmark_records (id BIGINT PRIMARY KEY, value TEXT NOT NULL, updated_at_ms BIGINT NOT NULL)"); err != nil {
		return benchmark.Result{}, err
	}
	payload := bytes.Repeat([]byte{'d'}, payloadSize)
	payloadStr := string(payload)
	if payloadStr == "" {
		payloadStr = "benchmark"
	}
	seedRows := concurrency * 200
	if seedRows < 500 {
		seedRows = 500
	}
	runBaseID := uint64(started.UnixNano()%1_000_000_000_000) * 100000
	if runBaseID == 0 {
		runBaseID = 100000
	}
	firstRunID := runBaseID + 1
	nowMS := time.Now().UnixMilli()
	maxID := int64(runBaseID)
	var failedWrites []uint64
	var failedMu sync.Mutex
	defer func() {
		clean, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		cleanupDBBenchmarkRun(clean, db, dialect, firstRunID, uint64(atomic.LoadInt64(&maxID)), failedWrites)
	}()
	for first := 1; first <= seedRows; first += 200 {
		last := min(first+199, seedRows)
		var values []string
		var args []any
		for i := first; i <= last; i++ {
			base := len(args)
			values = append(values, "("+dbPlaceholder(dialect, base+1)+","+dbPlaceholder(dialect, base+2)+","+dbPlaceholder(dialect, base+3)+")")
			args = append(args, runBaseID+uint64(i), payloadStr, nowMS)
		}
		if _, err := db.ExecContext(ctx, "INSERT INTO lighthouse_benchmark_records (id,value,updated_at_ms) VALUES "+strings.Join(values, ","), args...); err != nil {
			return benchmark.Result{}, err
		}
		maxID = int64(runBaseID) + int64(last)
	}

	var ops int64
	var errs int64
	var readOps int64
	var writeOps int64
	var updateOps int64
	errClasses := map[string]int64{}
	var errClassMu sync.Mutex
	latencies := make([]float64, 0, 2048)
	var latMu sync.Mutex
	windowCounts := benchstat.InitWindowCounts(duration)
	var windowMu sync.Mutex

	dialect = strings.ToLower(dialect)
	driver := detectDBDriver(connectionName, dialect)
	isSQLite := strings.Contains(dialect, "sqlite")
	workerConcurrency := concurrency
	readPercent := 70
	updatePercent := 20
	writePercent := 10
	if isSQLite {
		// SQLite has coarse write locks; use a read-heavy profile to reduce lock noise.
		readPercent = 95
		updatePercent = 5
		writePercent = 0
		if workerConcurrency > 4 {
			workerConcurrency = 4
		}
	}
	// Setup and earlier connections must not consume this connection's measurement window.
	measureStart := time.Now().Add(warmup)
	deadline := measureStart.Add(duration)
	var wg sync.WaitGroup
	for worker := 0; worker < workerConcurrency; worker++ {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			rng := rand.New(rand.NewSource(time.Now().UnixNano() + int64(workerID+1)*7919))
			for {
				if ctx.Err() != nil || time.Now().After(deadline) {
					return
				}
				opStarted := time.Now()
				measured := !time.Now().Before(measureStart)
				opKind := rng.Intn(100)
				readThreshold := readPercent
				updateThreshold := readPercent + updatePercent
				switch {
				case opKind < readThreshold:
					id := firstRunID + uint64(rng.Int63n(int64(seedRows)))
					var rowID uint64
					var rowValue string
					err := runDBOpWithRetry(isSQLite, func() error {
						return db.QueryRowContext(ctx, "SELECT id,value FROM lighthouse_benchmark_records WHERE id = "+dbPlaceholder(dialect, 1), id).Scan(&rowID, &rowValue)
					})
					if err != nil {
						if !errors.Is(err, sql.ErrNoRows) {
							if measured {
								atomic.AddInt64(&errs, 1)
								errClassMu.Lock()
								errClasses[classifyDBError(err)]++
								errClassMu.Unlock()
							}
						}
						continue
					}
					if measured {
						atomic.AddInt64(&readOps, 1)
					}
				case opKind < updateThreshold:
					id := firstRunID + uint64(rng.Int63n(int64(seedRows)))
					err := runDBOpWithRetry(isSQLite, func() error {
						_, err := db.ExecContext(ctx, "UPDATE lighthouse_benchmark_records SET value = "+dbPlaceholder(dialect, 1)+", updated_at_ms = "+dbPlaceholder(dialect, 2)+" WHERE id = "+dbPlaceholder(dialect, 3), payloadStr, time.Now().UnixMilli(), id)
						return err
					})
					if err != nil {
						if measured {
							atomic.AddInt64(&errs, 1)
							errClassMu.Lock()
							errClasses[classifyDBError(err)]++
							errClassMu.Unlock()
						}
						continue
					}
					if measured {
						atomic.AddInt64(&updateOps, 1)
					}
				default:
					id := uint64(atomic.AddInt64(&maxID, 1))
					err := runDBOpWithRetry(isSQLite, func() error {
						_, err := db.ExecContext(ctx, "INSERT INTO lighthouse_benchmark_records (id,value,updated_at_ms) VALUES ("+dbPlaceholder(dialect, 1)+","+dbPlaceholder(dialect, 2)+","+dbPlaceholder(dialect, 3)+")", id, payloadStr, time.Now().UnixMilli())
						return err
					})
					if err != nil {
						// An allocated ID may belong to another run if the insert failed.
						failedMu.Lock()
						failedWrites = append(failedWrites, id)
						failedMu.Unlock()
						if measured {
							atomic.AddInt64(&errs, 1)
							errClassMu.Lock()
							errClasses[classifyDBError(err)]++
							errClassMu.Unlock()
						}
						continue
					}
					if measured {
						atomic.AddInt64(&writeOps, 1)
					}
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

	result := benchmark.Result{
		Suite:       "db",
		Driver:      driver,
		DurationMS:  int64(duration / time.Millisecond),
		Concurrency: concurrency,
		Queue:       connectionName,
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
			"connection":         connectionName,
			"profile":            "mixed",
			"mix_read_percent":   readPercent,
			"mix_update_percent": updatePercent,
			"mix_write_percent":  writePercent,
			"read_ops":           readOps,
			"update_ops":         updateOps,
			"write_ops":          writeOps,
			"seed_rows":          seedRows,
			"dialect":            dialect,
			"driver":             driver,
			"worker_concurrency": workerConcurrency,
			"throughput_metric":  "db_ops_per_sec",
			"error_classes":      errClasses,
			"warmup_ms":          int64(warmup / time.Millisecond),
			"window_ms":          1000,
			"window_ops":         benchstat.BuildWindowOps(windowCounts),
		},
	}
	benchstat.EnrichBenchmarkResult(&result)
	return result, nil
}

// cleanupDBBenchmarkRun removes only records created by the current benchmark identifier range.
func cleanupDBBenchmarkRun(ctx context.Context, db *sql.DB, dialect string, firstID, lastID uint64, failed []uint64) {
	if firstID == 0 || lastID < firstID {
		return
	}
	remove := func(lo, hi uint64) {
		if lo <= hi {
			_, _ = db.ExecContext(ctx, "DELETE FROM lighthouse_benchmark_records WHERE id >= "+dbPlaceholder(dialect, 1)+" AND id <= "+dbPlaceholder(dialect, 2), lo, hi)
		}
	}
	sort.Slice(failed, func(i, j int) bool { return failed[i] < failed[j] })
	for _, id := range failed {
		remove(firstID, id-1)
		firstID = id + 1
	}
	remove(firstID, lastID)
}

// dbPlaceholder preserves PostgreSQL numbering while other drivers use question marks.
func dbPlaceholder(dialect string, ordinal int) string {
	if dialect == "postgres" {
		return fmt.Sprintf("$%d", ordinal)
	}
	return "?"
}

// detectDBDriver reconciles generated connection metadata with the active dialect.
func detectDBDriver(connectionName, dialect string) string {
	key := "DB_DRIVER"
	if connectionName != "" && connectionName != "default" {
		key = "DB_" + strings.ToUpper(connectionName) + "_DRIVER"
	}
	candidates := []string{
		env.Get(key, ""),
		env.Get("DB_DRIVER", ""),
		dialect,
	}
	for _, candidate := range candidates {
		if normalized := resource.NormalizeDBDriver(candidate); normalized != "" {
			return normalized
		}
	}
	return "-"
}

// classifyDBError groups database failures into reportable causes.
func classifyDBError(err error) string {
	if err == nil {
		return "none"
	}
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "locked"), strings.Contains(msg, "busy"):
		return "lock"
	case strings.Contains(msg, "deadlock"):
		return "deadlock"
	case strings.Contains(msg, "duplicate"), strings.Contains(msg, "unique"):
		return "duplicate"
	case strings.Contains(msg, "timeout"):
		return "timeout"
	default:
		return "other"
	}
}

// runDBOpWithRetry accounts for transient SQLite contention during concurrent runs.
func runDBOpWithRetry(sqlite bool, fn func() error) error {
	if !sqlite {
		return fn()
	}
	var err error
	backoff := 2 * time.Millisecond
	for attempt := 0; attempt < 4; attempt++ {
		err = fn()
		if err == nil {
			return nil
		}
		msg := strings.ToLower(err.Error())
		if !strings.Contains(msg, "database is locked") &&
			!strings.Contains(msg, "database table is locked") &&
			!strings.Contains(msg, "busy") {
			return err
		}
		time.Sleep(backoff)
		backoff *= 2
	}
	return err
}

package benchmark

import (
	"context"
	"fmt"
	"time"

	"github.com/goforj/env/v2"
	"github.com/goforj/goforj/lighthouse"
	"github.com/goforj/goforj/lighthouse/internal/benchstat"
	"github.com/goforj/goforj/project/resource"
	"github.com/goforj/str/v2"
)

// Request configures one console or CLI benchmark run.
type Request struct {
	Suite       string `json:"suite"`
	Instance    string `json:"instance,omitempty"`
	DurationMS  int64  `json:"duration_ms"`
	Concurrency int    `json:"concurrency"`
	PayloadSize int    `json:"payload_size"`
	Queue       string `json:"queue"`
	Sweep       bool   `json:"sweep"`
	SweepMax    int    `json:"sweep_max"`
}

// Instance supplies a resource name and driver for the benchmark catalog.
type Instance struct {
	Name   string `json:"name"`
	Driver string `json:"driver"`
}

// Result is the benchmark report shared by the CLI and console.
type Result = benchstat.Result

// Options holds validated limits and the target of one benchmark operation.
type Options struct {
	Instance, Queue          string
	Duration                 time.Duration
	Concurrency, PayloadSize int
	Started                  time.Time
}

// Suite connects a resource to its catalog and executable benchmark.
type Suite struct {
	Name      string
	Instances func() []Instance
	Run       func(context.Context, Options) (Result, error)
}

// Runner owns the benchmark suites wired for one App.
type Runner struct{ suites map[string]Suite }

// New installs the App's enabled suites. HTTP requires no resource manager.
func New(suites ...Suite) *Runner {
	r := &Runner{make(map[string]Suite, len(suites))}
	for _, s := range suites {
		r.suites[s.Name] = s
	}
	return r
}

// catalog lists the resources an operator can select.
func (r *Runner) catalog() map[string]any {
	c := make(map[string]any, len(r.suites))
	for name, suite := range r.suites {
		c[name] = map[string]any{"instances": suite.Instances()}
	}
	return c
}

// run dispatches one normalized benchmark request without widening the App's component surface.
func (r *Runner) run(ctx context.Context, req Request) (Result, error) {
	if req.Sweep {
		return r.runSweep(ctx, req)
	}
	duration := time.Duration(req.DurationMS) * time.Millisecond
	if duration <= 0 {
		duration = 15 * time.Second
	}
	payloadSize := req.PayloadSize
	if payloadSize < 0 {
		payloadSize = 0
	}
	if payloadSize > 256*1024 {
		payloadSize = 256 * 1024
	}
	started := time.Now()
	instanceName := benchstat.OptionalBenchmarkName(req.Instance)
	name := r.suiteName(req.Suite)
	if name == "http" {
		return runHTTPBenchmark(ctx, duration, benchstat.Concurrency(req.Concurrency, 8, 512), started), nil
	}
	suite, ok := r.suites[name]
	if !ok {
		if name == "db" {
			return Result{}, fmt.Errorf("database benchmark unavailable: db connection is not configured")
		}
		return Result{}, fmt.Errorf("unsupported benchmark suite: %s", name)
	}
	return suite.Run(ctx, Options{Instance: instanceName, Queue: req.Queue, Duration: duration, Concurrency: req.Concurrency, PayloadSize: payloadSize, Started: started})
}

// suiteName resolves an omitted suite to the App's default.
func (r *Runner) suiteName(suite string) string {
	value := str.Of(suite).ToLower().Trim().String()
	if value == "" {
		if r.suites["cache"].Run != nil {
			return "cache"
		}
		return "queue"
	}
	return value
}

// runSweep compares throughput across progressively larger worker counts.
func (r *Runner) runSweep(ctx context.Context, req Request) (Result, error) {
	baseConcurrency := req.Concurrency
	if baseConcurrency <= 0 {
		baseConcurrency = 8
	}
	maxConcurrency := req.SweepMax
	if maxConcurrency <= 0 {
		maxConcurrency = baseConcurrency
	}
	if maxConcurrency < baseConcurrency {
		maxConcurrency = baseConcurrency
	}
	if maxConcurrency > 128 {
		maxConcurrency = 128
	}

	levels := make([]int, 0, 8)
	level := 1
	for level < baseConcurrency {
		levels = append(levels, level)
		level *= 2
	}
	if len(levels) == 0 || levels[len(levels)-1] != baseConcurrency {
		levels = append(levels, baseConcurrency)
	}
	for level < maxConcurrency {
		level *= 2
		if level > maxConcurrency {
			level = maxConcurrency
		}
		if levels[len(levels)-1] == level {
			break
		}
		levels = append(levels, level)
		if level == maxConcurrency {
			break
		}
	}

	sweepRows := make([]map[string]any, 0, len(levels))
	var final Result
	var best int = -1
	var bestOps float64
	for idx, c := range levels {
		childReq := req
		childReq.Sweep = false
		childReq.Concurrency = c
		report, err := r.run(ctx, childReq)
		if err != nil {
			return Result{}, err
		}
		errRate := benchstat.ErrorRate(report)
		row := map[string]any{
			"concurrency": c,
			"ops_per_sec": report.OpsPerSec,
			"p95_ms":      report.P95MS,
			"errors":      report.Errors,
			"error_rate":  errRate,
		}
		sweepRows = append(sweepRows, row)
		if errRate <= 0.01 && report.OpsPerSec >= bestOps {
			bestOps = report.OpsPerSec
			best = c
		}
		if idx == len(levels)-1 {
			final = report
		}
	}
	if final.Extra == nil {
		final.Extra = map[string]any{}
	}
	final.Extra["sweep"] = sweepRows
	final.Extra["sweep_levels"] = levels
	if best > 0 {
		final.Extra["recommended_concurrency"] = best
	}
	return final, nil
}

// enforceBenchmarkDriver reconciles benchmark metadata with each generated runtime driver contract.
func enforceBenchmarkDriver(report Result) Result {
	if report.Extra == nil {
		report.Extra = map[string]any{}
	}
	switch report.Suite {
	case "cache":
		driver := resource.NormalizeCacheDriver(fmt.Sprint(report.Extra["configured_driver"]))
		if driver == "" {
			driver = resource.NormalizeCacheDriver(fmt.Sprint(report.Extra["driver"]))
		}
		if driver == "" {
			driver = resource.NormalizeCacheDriver(report.Driver)
		}
		if driver == "" {
			driver = resource.NormalizeCacheDriver(env.Get("CACHE_DRIVER", "memory"))
		}
		if driver == "" {
			driver = "memory"
		}
		report.Driver = driver
		report.Extra["driver"] = driver
		report.Extra["configured_driver"] = driver
	case "queue":
		driver := resource.NormalizeQueueDriver(fmt.Sprint(report.Extra["configured_driver"]))
		if driver == "" {
			driver = resource.NormalizeQueueDriver(fmt.Sprint(report.Extra["driver"]))
		}
		if driver == "" {
			driver = resource.NormalizeQueueDriver(report.Driver)
		}
		if driver != "" {
			report.Driver = driver
			report.Extra["driver"] = driver
			report.Extra["configured_driver"] = driver
		}
	case "storage":
		driver := resource.NormalizeStorageDriver(fmt.Sprint(report.Extra["driver"]))
		if driver == "" {
			driver = resource.NormalizeStorageDriver(report.Driver)
		}
		if driver != "" {
			report.Driver = driver
			report.Extra["driver"] = driver
		}
	case "db":
		driver := resource.NormalizeDBDriver(fmt.Sprint(report.Extra["driver"]))
		if driver == "" {
			driver = resource.NormalizeDBDriver(report.Driver)
		}
		if driver == "" {
			driver = resource.NormalizeDBDriver(env.Get("DB_DRIVER", ""))
		}
		if driver != "" {
			report.Driver = driver
			report.Extra["driver"] = driver
		}
	}
	return report
}

// Commands exposes the configured benchmarks to an agent.
func (r *Runner) Commands(ctx context.Context, agent *lighthouse.Agent) {
	agent.RegisterCapability("benchmark")
	agent.RegisterCommand("benchmark:catalog", func(_ lighthouse.Command) (any, error) {
		return map[string]any{
			"catalog": r.catalog(),
		}, nil
	})

	agent.RegisterCommand("benchmark:run", func(cmd lighthouse.Command) (any, error) {
		params, err := lighthouse.Decode[Request](cmd)
		if err != nil {
			return nil, err
		}
		report, err := r.run(ctx, params)
		if err != nil {
			return nil, err
		}
		report = enforceBenchmarkDriver(report)
		return map[string]any{
			"report": report,
			"system": collectSystemBenchmarkInfo(ctx),
		}, nil
	})

	agent.RegisterCommand("benchmark:system", func(_ lighthouse.Command) (any, error) {
		return map[string]any{
			"system": collectSystemBenchmarkInfo(ctx),
		}, nil
	})
}

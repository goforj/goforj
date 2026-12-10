// Package benchstat calculates the shared measurements used by Lighthouse benchmark suites.
package benchstat

import (
	"fmt"
	"sort"
	"sync"
	"time"

	"goforj.dev/str/v3"
)

// Result carries throughput, latency and suite-specific measurements.
type Result struct {
	Suite       string         `json:"suite"`
	Driver      string         `json:"driver"`
	DurationMS  int64          `json:"duration_ms"`
	Concurrency int            `json:"concurrency"`
	PayloadSize int            `json:"payload_size"`
	Queue       string         `json:"queue,omitempty"`
	StartedAt   string         `json:"started_at"`
	CompletedAt string         `json:"completed_at"`
	ElapsedMS   int64          `json:"elapsed_ms"`
	Ops         int64          `json:"ops"`
	OpsPerSec   float64        `json:"ops_per_sec"`
	Errors      int64          `json:"errors"`
	P50MS       float64        `json:"p50_ms"`
	P95MS       float64        `json:"p95_ms"`
	P99MS       float64        `json:"p99_ms"`
	Extra       map[string]any `json:"extra,omitempty"`
}

// NormalizedBenchmarkName uses the default resource when an instance name is empty.
func NormalizedBenchmarkName(name string) string {
	value := str.Of(name).TrimSpace().ToLower().String()
	if value == "" {
		return "default"
	}
	return value
}

// OptionalBenchmarkName preserves an empty instance selection for inventory-wide runs.
func OptionalBenchmarkName(name string) string {
	value := str.Of(name).TrimSpace().ToLower().String()
	if value == "" {
		return ""
	}
	return value
}

// Warmup determines how much of the run is used to warm the backend.
func Warmup(duration time.Duration) time.Duration {
	if duration <= 0 {
		return 0
	}
	w := duration / 5
	if w > time.Second {
		w = time.Second
	}
	if w < 200*time.Millisecond {
		w = 200 * time.Millisecond
	}
	return w
}

// InitWindowCounts sizes the per-second throughput buckets for the requested duration.
func InitWindowCounts(duration time.Duration) []int64 {
	if duration <= 0 {
		return []int64{0}
	}
	n := int(duration / time.Second)
	if duration%time.Second != 0 {
		n++
	}
	if n < 1 {
		n = 1
	}
	return make([]int64, n)
}

// RecordWindowCount records an operation in its elapsed-time bucket.
func RecordWindowCount(counts []int64, mu *sync.Mutex, start, at time.Time) {
	if len(counts) == 0 {
		return
	}
	idx := int(at.Sub(start) / time.Second)
	if idx < 0 {
		return
	}
	if idx >= len(counts) {
		idx = len(counts) - 1
	}
	mu.Lock()
	counts[idx]++
	mu.Unlock()
}

// BuildWindowOps converts the time buckets to the wire report.
func BuildWindowOps(counts []int64) []map[string]any {
	out := make([]map[string]any, 0, len(counts))
	for i, c := range counts {
		out = append(out, map[string]any{
			"bucket": i,
			"ops":    c,
		})
	}
	return out
}

// ErrorRate calculates the fraction of measured operations that failed.
func ErrorRate(report Result) float64 {
	denom := float64(report.Ops + report.Errors)
	if denom <= 0 {
		return 0
	}
	return float64(report.Errors) / denom
}

// EnrichBenchmarkResult adds derived grades and rates to the result.
func EnrichBenchmarkResult(report *Result) {
	if report == nil {
		return
	}
	if report.Extra == nil {
		report.Extra = map[string]any{}
	}
	errRate := ErrorRate(*report)
	report.Extra["error_rate"] = errRate
	report.Extra["performance_grade"] = PerformanceGrade(*report)
	report.Extra["stability_grade"] = StabilityGrade(errRate)
}

// PerformanceGrade applies suite-specific thresholds so unlike backends receive meaningful grades.
func PerformanceGrade(report Result) string {
	opsPerSec := report.OpsPerSec
	p95 := report.P95MS
	aThreshold := 50000.0
	bThreshold := 5000.0
	cThreshold := 500.0

	switch str.Of(report.Suite).TrimSpace().ToLower().String() {
	case "queue":
		driver := str.Of(report.Driver).TrimSpace().ToLower().String()
		if driver == "redis" || driver == "asynq" {
			aThreshold = 6000
			bThreshold = 2500
			cThreshold = 500
		} else if driver == "workerpool" {
			aThreshold = 30000
			bThreshold = 10000
			cThreshold = 2000
		}
	case "db":
		aThreshold = 20000
		bThreshold = 8000
		cThreshold = 2000
	case "storage":
		aThreshold = 3000
		bThreshold = 1200
		cThreshold = 300
	case "http":
		aThreshold = 20000
		bThreshold = 6000
		cThreshold = 1500
	case "cache":
		driver := str.Of(report.Driver).TrimSpace().ToLower().String()
		switch driver {
		case "memory":
			aThreshold = 500000
			bThreshold = 100000
			cThreshold = 30000
		case "redis", "nats", "memcached":
			// Networked caches should not be graded against in-process memory throughput.
			aThreshold = 25000
			bThreshold = 10000
			cThreshold = 3000
		case "file", "sql", "sqlite", "mysql", "postgres", "dynamodb":
			// Persistence-backed caches trade throughput for durability/IO.
			aThreshold = 12000
			bThreshold = 4000
			cThreshold = 1000
		default:
			aThreshold = 25000
			bThreshold = 10000
			cThreshold = 3000
		}
	}

	grade := "D"
	switch {
	case opsPerSec >= aThreshold:
		grade = "A"
	case opsPerSec >= bThreshold:
		grade = "B"
	case opsPerSec >= cThreshold:
		grade = "C"
	default:
		grade = "D"
	}
	if p95 > 250 {
		return DegradeGrade(DegradeGrade(grade))
	}
	if p95 > 100 {
		return DegradeGrade(grade)
	}
	return grade
}

// StabilityGrade categorizes the measured error rate.
func StabilityGrade(errorRate float64) string {
	switch {
	case errorRate <= 0.001:
		return "A"
	case errorRate <= 0.01:
		return "B"
	case errorRate <= 0.05:
		return "C"
	default:
		return "D"
	}
}

// DegradeGrade lowers the grade when stability reduces confidence in throughput.
func DegradeGrade(in string) string {
	switch in {
	case "A":
		return "B"
	case "B":
		return "C"
	case "C":
		return "D"
	default:
		return "D"
	}
}

// TopErrorCounts selects the most frequent errors for the report.
func TopErrorCounts(counts map[string]int64, max int) []string {
	if len(counts) == 0 || max <= 0 {
		return nil
	}
	type pair struct {
		key   string
		count int64
	}
	items := make([]pair, 0, len(counts))
	for key, count := range counts {
		if count <= 0 {
			continue
		}
		items = append(items, pair{key: key, count: count})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].count == items[j].count {
			return items[i].key < items[j].key
		}
		return items[i].count > items[j].count
	})
	if len(items) > max {
		items = items[:max]
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		out = append(out, fmt.Sprintf("%d× %s", item.count, item.key))
	}
	return out
}

// LatencyPercentiles computes the median and tail latencies from measured samples.
func LatencyPercentiles(raw []float64) (float64, float64, float64) {
	if len(raw) == 0 {
		return 0, 0, 0
	}
	sorted := append([]float64(nil), raw...)
	sort.Float64s(sorted)
	pick := func(q float64) float64 {
		if q <= 0 {
			return sorted[0]
		}
		if q >= 1 {
			return sorted[len(sorted)-1]
		}
		idx := int(float64(len(sorted)-1) * q)
		if idx < 0 {
			idx = 0
		}
		if idx >= len(sorted) {
			idx = len(sorted) - 1
		}
		return sorted[idx]
	}
	return pick(0.50), pick(0.95), pick(0.99)
}

// TransportErrorBackoff limits repeated HTTP attempts after transport failures.
func TransportErrorBackoff(streak int) time.Duration {
	if streak <= 1 {
		return 0
	}
	if streak > 6 {
		streak = 6
	}
	// 2ms,4ms,8ms,16ms,32ms,64ms
	return time.Duration(1<<streak) * time.Millisecond
}

// Concurrency chooses the default worker count and enforces the suite limit.
func Concurrency(value, fallback, max int) int {
	if value <= 0 {
		value = fallback
	}
	if value > max {
		value = max
	}
	return value
}

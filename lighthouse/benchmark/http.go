package benchmark

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/goforj/env/v2"
	"github.com/goforj/goforj/lighthouse/internal/benchstat"
	"github.com/goforj/str/v2"
)

var (
	httpBenchmarkClientOnce sync.Once
	httpBenchmarkClientInst *http.Client
)

// runHTTPBenchmark measures requests to the configured App endpoint.
func runHTTPBenchmark(ctx context.Context, options Options) (Result, error) {
	duration, started := options.Duration, options.Started
	concurrency := benchstat.Concurrency(options.Concurrency, 8, 512)
	baseURL := strings.TrimSpace(env.Get("BENCHMARK_HTTP_URL", env.Get("APP_URL", "http://localhost:3000")))
	path := strings.TrimSpace(env.Get("BENCHMARK_HTTP_PATH", "/-/health"))
	target := normalizeHTTPBenchmarkURL(baseURL, path)

	warmup := benchstat.Warmup(duration)
	measureStart := started.Add(warmup)
	deadline := measureStart.Add(duration)
	client := benchmarkHTTPClient()
	var ops int64
	var errs int64
	statusCounts := map[string]int64{}
	var statusMu sync.Mutex
	errorCounts := map[string]int64{}
	var errMu sync.Mutex
	latencies := make([]float64, 0, 2048)
	var latMu sync.Mutex
	windowCounts := benchstat.InitWindowCounts(duration)
	var windowMu sync.Mutex
	var wg sync.WaitGroup
	for worker := 0; worker < concurrency; worker++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			transportErrStreak := 0
			for {
				if ctx.Err() != nil {
					return
				}
				now := time.Now()
				if now.After(deadline) {
					return
				}
				measured := !now.Before(measureStart)
				opStarted := time.Now()
				remaining := time.Until(deadline)
				if remaining <= 50*time.Millisecond {
					return
				}
				requestTimeout := 5 * time.Second
				if remaining > 0 && remaining < requestTimeout {
					requestTimeout = remaining
				}
				reqCtx, reqCancel := context.WithTimeout(context.Background(), requestTimeout)
				req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, target, nil)
				if err != nil {
					reqCancel()
					if measured {
						atomic.AddInt64(&errs, 1)
						errMu.Lock()
						errorCounts["request_build:"+strings.TrimSpace(err.Error())]++
						errMu.Unlock()
					}
					continue
				}
				resp, err := client.Do(req)
				if err != nil {
					reqCancel()
					if measured {
						if time.Now().After(deadline) {
							return
						}
						atomic.AddInt64(&errs, 1)
						errMu.Lock()
						errorCounts["transport:"+classifyHTTPError(err)]++
						errMu.Unlock()
					}
					transportErrStreak++
					backoff := benchstat.TransportErrorBackoff(transportErrStreak)
					if backoff > 0 {
						time.Sleep(backoff)
					}
					continue
				}
				transportErrStreak = 0
				_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
				_ = resp.Body.Close()
				reqCancel()
				codeKey := fmt.Sprintf("%d", resp.StatusCode)
				if measured {
					statusMu.Lock()
					statusCounts[codeKey]++
					statusMu.Unlock()
				}
				if resp.StatusCode >= 400 {
					if measured {
						atomic.AddInt64(&errs, 1)
						errMu.Lock()
						errorCounts[fmt.Sprintf("status_%d", resp.StatusCode)]++
						errMu.Unlock()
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
		}()
	}
	wg.Wait()

	topErrors := benchstat.TopErrorCounts(errorCounts, 5)

	completed := time.Now()
	elapsed := completed.Sub(measureStart)
	if elapsed <= 0 {
		elapsed = time.Millisecond
	}
	p50, p95, p99 := benchstat.LatencyPercentiles(latencies)

	result := Result{
		Suite:       "http",
		Driver:      "http",
		DurationMS:  int64(duration / time.Millisecond),
		Concurrency: concurrency,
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
			"url":               target,
			"status_counts":     statusCounts,
			"error_counts":      errorCounts,
			"top_errors":        topErrors,
			"throughput_metric": "successful_requests_per_sec",
			"warmup_ms":         int64(warmup / time.Millisecond),
			"window_ms":         1000,
			"window_ops":        benchstat.BuildWindowOps(windowCounts),
		},
	}
	benchstat.EnrichBenchmarkResult(&result)
	return result, nil
}

// benchmarkHTTPClient shares the HTTP transport across workers and runs.
func benchmarkHTTPClient() *http.Client {
	httpBenchmarkClientOnce.Do(func() {
		transport := &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			DialContext:           (&net.Dialer{Timeout: 3 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			ForceAttemptHTTP2:     true,
			MaxIdleConns:          512,
			MaxIdleConnsPerHost:   256,
			MaxConnsPerHost:       256,
			IdleConnTimeout:       2 * time.Minute,
			TLSHandshakeTimeout:   5 * time.Second,
			ExpectContinueTimeout: time.Second,
		}
		httpBenchmarkClientInst = &http.Client{Transport: transport}
	})
	return httpBenchmarkClientInst
}

// normalizeHTTPBenchmarkURL resolves the benchmark endpoint against the App URL.
func normalizeHTTPBenchmarkURL(baseURL string, path string) string {
	if baseURL == "" {
		baseURL = "http://localhost:3000"
	}
	parsed, err := url.Parse(baseURL)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "http://localhost:3000/health"
	}
	if path == "" {
		path = "/-/health"
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	parsed.Path = path
	parsed.RawQuery = ""
	parsed.Fragment = ""
	if strings.EqualFold(parsed.Hostname(), "localhost") {
		port := parsed.Port()
		if port != "" {
			parsed.Host = "127.0.0.1:" + port
		} else {
			parsed.Host = "127.0.0.1"
		}
	}
	return parsed.String()
}

// classifyHTTPError groups transport errors for the benchmark report.
func classifyHTTPError(err error) string {
	if err == nil {
		return "unknown"
	}
	msg := str.Of(err.Error()).Trim().ToLower().String()
	switch {
	case errors.Is(err, context.DeadlineExceeded) || strings.Contains(msg, "deadline exceeded") || strings.Contains(msg, "timeout"):
		return "timeout"
	case errors.Is(err, context.Canceled) || strings.Contains(msg, "context canceled"):
		return "canceled"
	case strings.Contains(msg, "connection refused"):
		return "connection_refused"
	case strings.Contains(msg, "reset by peer"):
		return "connection_reset"
	case strings.Contains(msg, "broken pipe"):
		return "broken_pipe"
	case strings.Contains(msg, "no such host"):
		return "dns"
	default:
		if msg == "" {
			return "unknown"
		}
		return msg
	}
}

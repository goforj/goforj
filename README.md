# GoForj metrics comparison

## Prometheus output

The replay runs the same observations through the generated metrics manager in GoForj v0.45.1, the Metrics library candidate, the framework candidate, and both candidates together. The fixtures cover HTTP, Cache, Storage, Database, Events, Queue, Scheduler, Auth, and Mail. They include cache hits and misses, an untimed operation, HTTP errors, SQL fingerprints, and changing pool gauges.

The 31 Prometheus exports in each build matched byte for byte. Each comparison includes 44 metric families, 272 labeled time series, and 8,431 samples. The exports include histogram buckets, sums, and counts. The candidate replay exercises bound Cache and Storage observers and records Scheduler lifecycle events. [Released-build replay](replay_test.go) · [Candidate replay](replay_bound_test.go) · [Comparison report](fidelity-report.json)

The Grafana dashboard overlays the released build and the combined candidate. The replay import adds a `revision` label for the overlay after the exact comparison. You can compare throughput and p95 latency for HTTP requests and Events deliveries, along with Storage read rates, completed Scheduler runs, and SQL fingerprint metadata.

![Grafana comparison with matching HTTP and Events throughput and latency, matching Storage and Scheduler series, and zero mismatched samples](grafana-metrics-fidelity.webp)

## Open the dashboard

1. Import the [replay data](prometheus-replay.prom.gz) into VictoriaMetrics.

   ```sh
   curl -fsS -H 'Content-Encoding: gzip' --data-binary @prometheus-replay.prom.gz \
     http://localhost:8428/api/v1/import/prometheus
   ```

2. Configure a Prometheus data source in Grafana with UID `replay-prometheus` and point it at VictoriaMetrics.
3. Import the [Grafana dashboard JSON](grafana-metrics-fidelity.json). The file opens at the replay's absolute time range.

## Benchmark data

The timings use the [GoForj docs benchmark fixture](https://github.com/goforj/docs/tree/main/benchmarks/observability) on generated Apps. The calls execute real framework operations. Go 1.27.4 ran on an Apple M4 Max with `GOMAXPROCS=1`. Measurements disable OTLP exports and Lighthouse capture. The [benchmark table](benchmark-table.md) summarizes the timings. The [paired samples](benchmark-samples.csv) include the released build, each candidate on its own, and both candidates together.

The [warm Cache reads table](cache-read-variants.md) checks hits, misses, a named store, and alternating stores and runtime sources. The [paired Cache samples](cache-read-samples.csv) include the framework candidate before and after store binding.

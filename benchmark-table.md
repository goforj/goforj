# Metrics-only overhead

The follow-up combines the framework and Metrics library candidates. Times are medians of five runs. Extra time is the median of the paired on/off differences. The percentage divides that difference by the metrics-off median. The measurements keep tracing and Lighthouse capture disabled.

| Workload | v0.45.1 metrics on | Follow-up metrics off | Follow-up metrics on | Extra time with metrics | Extra allocations, v0.45.1 → follow-up |
| --- | ---: | ---: | ---: | ---: | ---: |
| API with cache and database | 53.34 µs | 52.84 µs | 52.79 µs | +740 ns (+1.4%) | 22 → 0 |
| HTTP | 1.35 µs | 1.04 µs | 1.28 µs | +217 ns (+20.9%) | 1 → 0 |
| Database | 17.06 µs | 14.61 µs | 15.08 µs | +510 ns (+3.5%) | 21 → 0 |
| Cache | 272 ns | 123 ns | 235 ns | +111 ns (+90.2%) | 0 → 0 |
| Storage | 275 ns | 153 ns | 238 ns | +85 ns (+55.5%) | 0 → 0 |
| Events | 2.83 µs | 1.30 µs | 1.62 µs | +335 ns (+25.7%) | 34 → 0 |
| Queue | 15.45 µs | 12.21 µs | 13.07 µs | +822 ns (+6.7%) | 78 → 0 |
| Scheduler | 11.48 µs | 7.75 µs | 9.92 µs | +2.29 µs (+29.5%) | 36 → 1 |
| Auth | 51.11 ms | 51.37 ms | 51.32 ms | +15.51 µs (0%) | 94 → 2 |
| Mail | 2.66 µs | 2.23 µs | 2.25 µs | +105 ns (+4.7%) | 9 → 0 |

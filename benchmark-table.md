# Metrics-only overhead

The follow-up combines the framework and Metrics library candidates. Times are medians of five runs. Extra time is the median of the paired on/off differences. The percentage divides that difference by the metrics-off median. The measurements keep tracing and Lighthouse capture disabled.

| Workload | v0.45.1 metrics on | Follow-up metrics off | Follow-up metrics on | Extra time with metrics | Extra allocations, v0.45.1 → follow-up |
| --- | ---: | ---: | ---: | ---: | ---: |
| API with cache and database | 58.13 µs | 52.55 µs | 53.28 µs | +1.20 µs (+2.3%) | 22 → 0 |
| HTTP | 1.29 µs | 1.04 µs | 1.20 µs | +137 ns (+13.1%) | 1 → 0 |
| Database | 15.87 µs | 14.54 µs | 15.64 µs | +515 ns (+3.5%) | 21 → 0 |
| Cache | 267 ns | 115 ns | 127 ns | +12 ns (+10.7%) | 0 → 0 |
| Storage | 273 ns | 146 ns | 161 ns | +15 ns (+10.2%) | 0 → 0 |
| Events | 2.75 µs | 1.30 µs | 1.50 µs | +198 ns (+15.2%) | 34 → 0 |
| Queue | 15.02 µs | 11.55 µs | 12.34 µs | +782 ns (+6.8%) | 78 → 0 |
| Scheduler | 11.40 µs | 7.52 µs | 7.49 µs | +57 ns (+0.8%) | 36 → 1 |
| Auth | 51.74 ms | 51.48 ms | 51.57 ms | +37.76 µs (+0.1%) | 94 → 2 |
| Mail | 2.58 µs | 2.12 µs | 2.21 µs | +72 ns (+3.4%) | 9 → 0 |

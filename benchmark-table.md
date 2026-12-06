# Metrics-only overhead

The follow-up combines the framework and Metrics library candidates. Times are medians of five runs. Extra time is the median of the paired on/off differences. The percentage divides that difference by the metrics-off median. The measurements keep tracing and Lighthouse capture disabled.

| Workload | v0.45.1 metrics on | Follow-up metrics off | Follow-up metrics on | Extra time with metrics | Extra allocations, v0.45.1 → follow-up |
| --- | ---: | ---: | ---: | ---: | ---: |
| API with cache and database | 54.64 µs | 50.81 µs | 54.12 µs | +2.19 µs (+4.3%) | 22 → 0 |
| HTTP | 1.25 µs | 1.04 µs | 1.22 µs | +173 ns (+16.6%) | 1 → 0 |
| Database | 15.56 µs | 14.59 µs | 14.99 µs | +568 ns (+3.9%) | 21 → 0 |
| Cache | 269 ns | 122 ns | 187 ns | +65 ns (+53.2%) | 0 → 0 |
| Storage | 274 ns | 150 ns | 236 ns | +87 ns (+58%) | 0 → 0 |
| Events | 2.73 µs | 1.30 µs | 1.61 µs | +318 ns (+24.4%) | 34 → 0 |
| Queue | 15.07 µs | 11.59 µs | 12.43 µs | +837 ns (+7.2%) | 78 → 0 |
| Scheduler | 10.99 µs | 7.47 µs | 9.82 µs | +2.35 µs (+31.4%) | 36 → 1 |
| Auth | 51.45 ms | 51.18 ms | 51.13 ms | -5.28 µs (0%) | 94 → 2 |
| Mail | 2.50 µs | 2.08 µs | 2.25 µs | +169 ns (+8.1%) | 9 → 0 |

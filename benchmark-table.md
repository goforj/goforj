# Metrics-only overhead

The follow-up combines the framework and Metrics library candidates. Times are medians of five runs. Extra time is the median of the paired on/off differences. The percentage divides that difference by the metrics-off median. The measurements keep tracing and Lighthouse capture disabled.

| Workload | v0.45.1 metrics on | Follow-up metrics off | Follow-up metrics on | Extra time with metrics | Extra allocations, v0.45.1 → follow-up |
| --- | ---: | ---: | ---: | ---: | ---: |
| API with cache and database | 55.28 µs | 53.07 µs | 54.85 µs | +2.37 µs (+4.5%) | 22 → 0 |
| HTTP | 1.30 µs | 1.07 µs | 1.25 µs | +194 ns (+18.2%) | 1 → 0 |
| Database | 15.93 µs | 14.77 µs | 15.25 µs | +324 ns (+2.2%) | 21 → 0 |
| Cache | 268 ns | 114 ns | 127 ns | +13 ns (+11.2%) | 0 → 0 |
| Storage | 276 ns | 156 ns | 235 ns | +81 ns (+52%) | 0 → 0 |
| Events | 2.74 µs | 1.32 µs | 1.62 µs | +302 ns (+22.9%) | 34 → 0 |
| Queue | 15.24 µs | 11.87 µs | 12.54 µs | +774 ns (+6.5%) | 78 → 0 |
| Scheduler | 11.23 µs | 7.50 µs | 9.76 µs | +2.27 µs (+30.2%) | 36 → 1 |
| Auth | 51.67 ms | 51.56 ms | 51.40 ms | -8.79 µs (0%) | 94 → 2 |
| Mail | 2.55 µs | 2.11 µs | 2.24 µs | +125 ns (+5.9%) | 9 → 0 |

# Metrics-only overhead

The follow-up combines the framework and Metrics library candidates. Times are medians of five runs. Extra time is the median of the paired on/off differences. The percentage divides that difference by the metrics-off median. The measurements keep tracing and Lighthouse capture disabled.

| Workload | v0.45.1 metrics on | Follow-up metrics off | Follow-up metrics on | Extra time with metrics | Extra allocations, v0.45.1 → follow-up |
| --- | ---: | ---: | ---: | ---: | ---: |
| API with cache and database | 54.52 µs | 52.57 µs | 52.67 µs | -285 ns (-0.5%) | 22 → 0 |
| HTTP | 1.28 µs | 1.03 µs | 1.25 µs | +198 ns (+19.2%) | 1 → 0 |
| Database | 16.07 µs | 14.59 µs | 15.28 µs | +464 ns (+3.2%) | 21 → 0 |
| Cache | 272 ns | 124 ns | 138 ns | +13 ns (+10.4%) | 0 → 0 |
| Storage | 276 ns | 145 ns | 161 ns | +17 ns (+11.9%) | 0 → 0 |
| Events | 2.74 µs | 1.30 µs | 1.62 µs | +309 ns (+23.8%) | 34 → 0 |
| Queue | 14.87 µs | 11.62 µs | 12.49 µs | +822 ns (+7.1%) | 78 → 0 |
| Scheduler | 11.12 µs | 7.44 µs | 7.53 µs | +151 ns (+2%) | 36 → 1 |
| Auth | 51.42 ms | 51.34 ms | 51.61 ms | +151.65 µs (+0.3%) | 94 → 2 |
| Mail | 2.53 µs | 2.08 µs | 2.19 µs | +88 ns (+4.2%) | 9 → 0 |

# Warm in-memory Cache reads

The generated App records metrics and latency histograms. These medians use five paired runs on Go 1.27.4 and Apple M4 Max. The alternating workload measures two reads per operation.

| Warm read | Metrics off | Metrics on | Extra time with metrics | Extra allocations |
| --- | ---: | ---: | ---: | ---: |
| Default Cache byte hit | 98.8 ns | 114.9 ns | +16.0 ns (+16.2%) | 0 |
| Named Cache string hit | 161.7 ns | 193.2 ns | +30.9 ns (+19.1%) | 0 |
| Default Cache miss | 72.4 ns | 84.7 ns | +12.3 ns (+17.0%) | 0 |
| Alternating stores and sources | 264.6 ns | 309.0 ns | +42.8 ns (+16.2%) | 0 |

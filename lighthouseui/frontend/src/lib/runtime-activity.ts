export type Capture = {
  trace_id: string;
  otel_trace_id?: string;
  source: string;
  name: string;
  started_at: string;
  status: string;
  duration_ms?: number;
  max_query_ms?: number;
  labels?: Record<string, string>;
  agent_key?: string;
};

export const internalRequest = (item: Capture) =>
  item.source === "http" && /(^|\s)\/lighthouse(\/|\?|$)/i.test(item.labels?.path || item.name);

export function activity(items: Capture[], now: number) {
  const recent = items.filter((item) => {
    const age = now - Date.parse(item.started_at);
    return age >= 0 && age < 300000 && !internalRequest(item);
  });
  const requests = recent.filter((item) => item.source === "http");
  const durations = requests.map((item) => item.duration_ms ?? 0).sort((a, b) => a - b);
  const failures = recent.filter((item) => item.status === "error");
  return {
    recent,
    requests: requests.length,
    p95: durations[Math.ceil(durations.length * 0.95) - 1],
    errors: requests.filter((item) => item.status === "error").length,
    slowQueries: recent
      .filter((item) => (item.max_query_ms || 0) >= 100)
      .sort((a, b) => b.max_query_ms! - a.max_query_ms!)
      .slice(0, 5),
    failedJobs: failures.filter((item) => item.source === "jobs").length,
    failures: failures.slice(0, 5),
    slow: requests
      .filter((item) => (item.duration_ms || 0) >= 500)
      .sort((a, b) => b.duration_ms! - a.duration_ms!)
      .slice(0, 5),
  };
}

// Workflow correlation uses trace identity, never names or coincident timestamps.
export function workflow(items: Capture[], current: Capture) {
  if (!current.otel_trace_id || /^0+$/.test(current.otel_trace_id)) return [];
  const records = new Map<string, Capture>();
  for (const item of items) {
    if (item.otel_trace_id === current.otel_trace_id) records.set(item.trace_id, item);
  }
  records.set(current.trace_id, current);
  return [...records.values()].sort((a, b) => Date.parse(a.started_at) - Date.parse(b.started_at));
}

export function nextRun(next: string, now: number) {
  const ms = Date.parse(next) - now;
  if (!Number.isFinite(ms) || next.startsWith("0001-")) return "Not reported";
  if (ms <= 0) return "Due";
  const seconds = Math.ceil(ms / 1000);
  return seconds < 60
    ? "In " + seconds + "s"
    : seconds < 3600
      ? "In " + Math.ceil(seconds / 60) + "m"
      : new Date(next).toLocaleString();
}

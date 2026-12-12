import assert from "node:assert/strict";
import { test } from "node:test";
import { loadSource } from "../../test/load-source.mjs";

const { activity, nextRun, workflow } = await loadSource(new URL("./runtime-activity.ts", import.meta.url));
const { connections, queueCommand } = await loadSource(new URL("./queue-connections.ts", import.meta.url));
const { summarizeSchedules } = await loadSource(new URL("./dashboard-insights.ts", import.meta.url));

test("five-minute summaries exclude internal traffic, old samples and future timestamps", () => {
  const now = Date.now();
  const request = {
    source: "http",
    started_at: new Date(now).toISOString(),
    name: "GET /orders",
    duration_ms: 530,
    max_query_ms: 123,
  };
  const report = activity(
    [
      request,
      { ...request, duration_ms: 10, status: "error", max_query_ms: 2 },
      { ...request, started_at: new Date(now - 300000).toISOString() },
      { ...request, started_at: new Date(now + 1).toISOString() },
      { ...request, name: "GET /lighthouse/api/inspect" },
      { ...request, source: "jobs", status: "error", max_query_ms: 0 },
    ],
    now,
  );
  assert.equal(report.p95, 530);
  assert.equal(report.requests, 2);
  assert.equal(report.errors, 1);
  assert.equal(report.failedJobs, 1);
  assert.deepEqual(report.slow, [request]);
  assert.deepEqual(report.slowQueries, [request]);
  assert.equal(activity([], now).p95, undefined);
});

test("workflows match only captures sharing a nonzero OTel trace and preserve ordering", () => {
  const a = { trace_id: "a", otel_trace_id: "123", started_at: "2026-01-01" };
  const b = { ...a, trace_id: "b", started_at: "2026-01-02" };
  assert.deepEqual(workflow([b, a, { ...b, trace_id: "c", otel_trace_id: "456" }], a), [a, b]);
  for (const id of ["", "0000", undefined]) assert.deepEqual(workflow([a, b], { ...a, otel_trace_id: id }), []);
});

test("paused schedules stay out of the next runs list", () => {
  const now = Date.now();
  const start = new Date(now + 31000).toISOString();
  const sample = summarizeSchedules([
    { id: "a", next_run: start },
    { id: "b", paused: true, next_run: start },
    { id: "missing", next: "-" },
    { id: "legacy", next: "now" },
    { id: "zero", next_run: "0001-01-01T00:00:00Z" },
  ]);
  assert.equal(sample.paused, 1);
  assert.deepEqual(
    sample.upcoming.map((x) => x.id),
    ["legacy", "a"],
  );
  assert.equal(nextRun(start, now), "In 31s");
  assert.equal(nextRun("0001-01-01T00:00:00Z", now), "Not reported");
  assert.equal(nextRun(start, now + 32000), "Due");
});

test("named command failures never fall back to the default queue", async () => {
  const calls = [];
  const send = async (...args) => {
    calls.push(args);
    return { ok: false, error: "unavailable" };
  };
  await assert.rejects(connections(send, { source: "jobs", capabilities: ["queue:resources"] }), /unavailable/);
  await assert.rejects(
    queueCommand(send, "jobs", { name: "orders", driver: "redis" }, "queue:clear", { queue: "shared" }),
    /unavailable/,
  );
  assert.deepEqual(
    calls.map((x) => x[1]),
    ["queue:resources", "queue:resource"],
  );
  const [legacy] = await connections(send, { source: "jobs", capabilities: ["queue"] });
  await assert.rejects(queueCommand(send, "jobs", legacy, "queue:queues"), /unavailable/);
  assert.deepEqual(calls[2], ["jobs", "queue:queues", {}]);
});

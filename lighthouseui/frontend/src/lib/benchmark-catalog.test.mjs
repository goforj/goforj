import assert from "node:assert/strict";
import test from "node:test";
import { loadSource } from "../../test/load-source.mjs";

const { createCatalogLoader, normalizeBenchmarkCatalog, benchmarkTargetsFor } = await loadSource(new URL("./benchmark-catalog.ts", import.meta.url));

test("a jobs-only App offers its queue and the built-in HTTP benchmark", () => {
  const queue = { name: "mail", driver: "workerpool" };
  const catalog = normalizeBenchmarkCatalog({ queue: { instances: [queue] } });
  assert.deepEqual(catalog, { cache: [], queue: [queue], storage: [], db: [] });
  assert.deepEqual(benchmarkTargetsFor(catalog), [
    { id: "queue:mail", suite: "queue", instance: "mail", driver: "workerpool" },
    { id: "http:default", suite: "http", instance: "default", driver: "-" },
  ]);
});

test("switching agents clears prior targets and ignores late catalog responses", async () => {
  const pending = [];
  let visible;
  const load = createCatalogLoader(() => new Promise(resolve => pending.push(resolve)), catalog => { visible = catalog; });
  const initial = load("A");
  pending.shift()({ queue: { instances: [{ name: "a" }] } });
  await initial;
  const b = load("B");
  assert.equal(visible, undefined);
  const a = load("A");
  const latestB = load("B");
  const latest = { queue: { instances: [{ name: "new-b" }] } };
  pending[2](latest);
  await latestB;
  pending[0]({});
  pending[1]({});
  await Promise.all([a, b]);
  assert.equal(visible, latest);
  await load("");
  assert.equal(visible, undefined);
});

test("a failed request reports the error for the current agent", async () => {
  let error;
  const load = createCatalogLoader(async () => { throw new Error("Agent offline"); }, (_, message) => { error = message; });
  await load("jobs");
  assert.equal(error, "Agent offline");
});

import assert from "node:assert/strict";
import test from "node:test";
import { loadSource } from "../../test/load-source.mjs";

const { normalizeBenchmarkCatalog, benchmarkTargetsFor } = await loadSource(new URL("./benchmark-catalog.ts", import.meta.url));

test("a jobs-only App offers its queue and the built-in HTTP benchmark", () => {
  const queue = { name: "mail", driver: "workerpool" };
  const catalog = normalizeBenchmarkCatalog({ queue: { instances: [queue] } });
  assert.deepEqual(catalog, { cache: [], queue: [queue], storage: [], db: [] });
  assert.deepEqual(benchmarkTargetsFor(catalog), [
    { id: "queue:mail", suite: "queue", instance: "mail", driver: "workerpool" },
    { id: "http:default", suite: "http", instance: "default", driver: "-" },
  ]);
});

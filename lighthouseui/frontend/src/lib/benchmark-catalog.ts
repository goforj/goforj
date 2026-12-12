const resourceSuites = ["cache", "queue", "storage", "db"] as const;
type ResourceSuite = typeof resourceSuites[number];
export type SuiteKey = ResourceSuite | "http";
type Instance = { name: string; driver: string };
type AgentCatalog = Partial<Record<ResourceSuite, { instances: Instance[] }>>;

export type BenchmarkTarget = {
  id: string;
  suite: SuiteKey;
  instance: string;
  driver: string;
};

// normalizeBenchmarkCatalog fills in resource suites omitted by the selected App.
export function normalizeBenchmarkCatalog(catalog: AgentCatalog = {}) {
  return {
    cache: catalog.cache?.instances ?? [],
    queue: catalog.queue?.instances ?? [],
    storage: catalog.storage?.instances ?? [],
    db: catalog.db?.instances ?? [],
  };
}

// benchmarkTargetsFor keeps the built-in HTTP benchmark available in every App.
export function benchmarkTargetsFor(catalog: Record<ResourceSuite, Instance[]>): BenchmarkTarget[] {
  const targets: BenchmarkTarget[] = [];
  for (const suite of resourceSuites) {
    for (const { name, driver } of catalog[suite]) {
      targets.push({ id: `${suite}:${name}`, suite, instance: name, driver: driver || "-" });
    }
  }
  targets.push({ id: "http:default", suite: "http", instance: "default", driver: "-" });
  return targets;
}

// createCatalogLoader discards outdated responses, including an earlier request for the same agent.
export function createCatalogLoader(
  request: (agent: string) => Promise<AgentCatalog | undefined>,
  update: (catalog: AgentCatalog | undefined, error?: string) => void,
) {
  let revision = 0;
  return async (agent: string) => {
    const current = ++revision;
    update(undefined);
    if (!agent) return;
    try {
      const catalog = await request(agent);
      if (current === revision) update(catalog);
    } catch (err) {
      if (current === revision) update(undefined, err instanceof Error ? err.message : "Could not load the benchmark catalog.");
    }
  };
}

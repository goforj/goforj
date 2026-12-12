<template>
  <div class="dashboard">
    <header class="dashboard-heading">
      <div>
        <h1 class="workspace-heading">{{ about.environment.app_name || "Dashboard" }}</h1>
        <p v-if="about.environment.module" class="workspace-caption font-mono">{{ about.environment.module }}</p>
      </div>
      <Button as-child variant="outline" size="sm">
        <RouterLink to="/inspect/requests">Inspect requests <ArrowRight class="size-4" /></RouterLink>
      </Button>
    </header>

    <p v-if="aboutError" role="alert" class="runtime-notice">Project details unavailable. <button class="underline" @click="refreshAbout">Retry</button></p>
    <p v-if="!state.agents.length" class="runtime-notice">No agents connected. Start an App process with Lighthouse enabled to see live runtime data.</p>
    <RuntimeActivity />
    <dl class="dashboard-facts">
      <div>
        <dt>Environment</dt>
        <dd>{{ about.environment.environment || "Unknown" }}</dd>
        <dd class="dashboard-fact-note">{{ about.network.app_url || "No App URL configured" }}</dd>
      </div>
      <div>
        <dt>Connected agents</dt>
        <dd>{{ state.agents.length }}</dd>
      </div>
      <div>
        <dt>Go</dt>
        <dd>{{ about.environment.go_version || "Unknown" }}</dd>
      </div>
      <div>
        <dt>GoForj scaffold</dt>
        <dd>{{ about.environment.goforj_version || "Unknown" }}</dd>
        <dd v-if="about.build.wire_generated" class="dashboard-fact-note">Wire {{ about.build.wire_generated }}</dd>
      </div>
    </dl>

    <section class="dashboard-resources">
      <h2>Connected resources</h2>
      <p v-if="!primitiveSections.length" class="text-sm text-muted">No resources reported.</p>
      <div v-else class="grid gap-3 sm:grid-cols-2 xl:grid-cols-3">
        <section v-for="section in primitiveSections" :key="section.title" class="dashboard-resource">
          <h3>
            <component :is="sectionIcon(section.title)" class="size-4 shrink-0" aria-hidden="true" />
            {{ section.title }}
          </h3>
          <dl class="divide-y divide-divider">
            <div v-for="connection in section.connections" :key="connection.name" class="dashboard-connection">
              <dt>{{ connection.name }} <span v-if="connection.is_default">Default</span></dt>
              <dd>{{ formatConnectionDetails(connection.details) }}</dd>
            </div>
          </dl>
        </section>
      </div>
    </section>

    <section class="grid gap-4 lg:grid-cols-3" aria-label="Runtime activity">
      <Card class="card-texture">
        <CardHeader>
          <template #title><CardTitle>Job queues</CardTitle></template>
        </CardHeader>
        <p v-if="!queueRows.length" class="text-sm text-muted-foreground">{{ queueStatus }}</p>
        <RouterLink v-for="row in queueRows" :key="row.agent + '/' + row.name" :to="{path:'/queues', query:{agent:row.agent,resource:row.name}}" class="block border-t border-divider py-3 text-xs hover:text-chart-2">
          <p class="break-all font-medium">{{ row.name }} · {{ row.driver }}</p>
          <p class="mb-2 break-all text-muted-foreground">{{ row.agent }} {{ row.workers ? '· ' + row.workers + ' workers' : '' }}</p>
          <p v-if="row.error" class="text-destructive">{{ row.error }}</p>
          <dl v-else-if="row.totals" class="dashboard-queues">
            <div v-for="(value, label) in row.totals" :key="label">
              <dt>{{ label }}</dt><dd>{{ value }}</dd>
            </div>
          </dl>
          <p v-else>No queue statistics reported.</p>
        </RouterLink>
      </Card>
      <RoutesSummaryCard v-if="Object.keys(state.routesByAgent).length" :routes="state.routes" detail-to="/routes" />
      <Card v-else class="p-5">
        <h2 class="font-semibold">Routes</h2>
        <p class="text-sm text-muted-foreground">Waiting for route data from an agent.</p>
      </Card>
      <SchedulesSummaryCard v-if="Object.keys(state.schedulesByAgent).length" :schedules="scheduleRows" detail-to="/schedules" />
      <Card v-else class="p-5">
        <h2 class="font-semibold">Schedules</h2>
        <p class="text-sm text-muted-foreground">Waiting for schedule data from an agent.</p>
      </Card>
    </section>

    <details v-if="about.build.components.length" class="dashboard-components">
      <summary>Enabled components</summary>
      <ul class="mt-3 flex flex-wrap gap-2">
        <li v-for="component in about.build.components" :key="component">{{ component }}</li>
      </ul>
    </details>
  </div>
</template>

<script setup lang="ts">
import RuntimeActivity from "../components/RuntimeActivity.vue";
import { isQueueAgent, connections, queueCommand } from "../lib/queue-connections";
import { computed, onMounted, onUnmounted, ref, watch } from "vue";
import { useLighthouseStore } from "../stores/lighthouse";
import { lighthousePath } from "../lib/base-path";
import { ArrowRight, Boxes, Database, HardDrive, Mail, Package, Server, Workflow } from "lucide-vue-next";
import Card from "../components/ui/card/Card.vue";
import Button from "../components/ui/button/Button.vue";
import CardHeader from "../components/ui/card/CardHeader.vue";
import CardTitle from "../components/ui/card/CardTitle.vue";
import RoutesSummaryCard from "../components/RoutesSummaryCard.vue";
import SchedulesSummaryCard from "../components/SchedulesSummaryCard.vue";

const { state, sendCommand } = useLighthouseStore();
const scheduleRows = computed(() => state.schedules.map(row => ({
  ...row, id: row.source + "/" + row.id,
  paused: row.paused || state.schedulesPausedAllByAgent[row.source || ""],
})));
const about = ref({
  environment: {
    app_name: "",
    module: "",
    environment: "",
    go_version: "",
    goforj_version: "",
  },
  build: {
    components: [] as string[],
    wire_generated: "",
  },
  network: {
    app_url: "",
  },
  sections: [] as Array<{
    title: string;
    rows?: Array<{ key: string; value: string }>;
    connections?: Array<{
      name: string;
      is_default: boolean;
      details: Array<{ key: string; value: string }>;
    }>;
  }>,
});
const primitiveSections = computed(() =>
  about.value.sections.filter((section) => (section.connections || []).length > 0)
);
type Health = { agent: string; name: string; driver: string; workers?: number; error?: string; totals?: Record<string,number> };
const queueRows = ref<Health[]>([]);
const queueStatus = ref("Loading queue connections…");
let generation = 0;
const refreshJobTotals = async () => {
  const current = ++generation;
  const agents = state.agents.filter(isQueueAgent);
  if (!agents.length || !state.socketConnected) {
    queueRows.value = [];
    queueStatus.value = "Waiting for a queue agent.";
    return;
  }
  const rows = await Promise.all(agents.map(async agent => {
    try {
      const list = await connections(sendCommand, agent);
      return await Promise.all(list.map(async c => {
        const row: Health = { ...c, agent: agent.source };
        try {
          const data = await queueCommand(sendCommand, agent.source, c, "queue:queues");
          if (data.queues?.length) {
            row.totals = {};
            for (const key of ["pending","active","scheduled","retry","processed","failed"]) {
              row.totals[key] = data.queues.reduce((sum:number, q:Record<string, number>) => sum + q[key], 0);
            }
          }
        } catch { row.error = "Statistics unavailable"; }
        return row;
      }));
    } catch { return [{ agent:agent.source, name:"Inventory unavailable", driver:"", error:"Check connection" }]; }
  }));
  if (current !== generation) return;
  queueRows.value = rows.flat();
  queueStatus.value = "No configured queues.";
};

const aboutError = ref(false);
const refreshAbout = async () => {
  try {
    const res = await fetch(lighthousePath("/api/about"), { signal: AbortSignal.timeout(8000) });
    if (!res.ok) throw new Error();
    const data = await res.json();
    about.value = { environment:data.environment || {}, network:data.network || {},
      build:{ ...data.build, components:data.build?.components || [] }, sections:data.sections || [] };
    aboutError.value = false;
  } catch { aboutError.value = true; }
};

const sectionIcon = (title: string) => {
  switch (title) {
    case "Databases":
      return Database;
    case "Mail":
      return Mail;
    case "Storages":
      return HardDrive;
    case "Caches":
      return Boxes;
    case "Queues":
      return Server;
    case "Events":
      return Workflow;
    default:
      return Package;
  }
};

const formatConnectionDetails = (details: Array<{ key: string; value: string }>) =>
  details.map((detail) => `${detail.key} ${detail.value}`).join(" · ");

let timer: number;
onMounted(() => {
  void refreshAbout();
  timer = window.setInterval(() => {
    if (!document.hidden && state.socketConnected) {
      useLighthouseStore().requestSchedulesAll();
      void refreshJobTotals();
    }
  }, 20000);
});
onUnmounted(() => { generation++; window.clearInterval(timer); });
watch(() => [state.socketConnected, ...state.agents.map(a => a.source + a.connected_at)].join("|"), refreshJobTotals, { immediate: true });
</script>

<style scoped>
.dashboard {
  display: grid;
  gap: 1.25rem;
}

.dashboard-heading {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem;
}

.dashboard-facts {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 12rem), 1fr));
  gap: 1px;
  overflow: hidden;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  background: var(--divider);
}

.dashboard-facts > div {
  min-width: 0;
  padding: 0.875rem 1rem;
  background: var(--card);
  overflow-wrap: anywhere;
}

.dashboard-facts dt,
.dashboard-queues dt {
  color: var(--muted-foreground);
  font-size: 0.75rem;
}

.dashboard-facts dd {
  margin: 0.25rem 0;
  font: 600 1.25rem/1.3 var(--font-display);
}

.dashboard-facts .dashboard-fact-note,
.dashboard-connection dd {
  color: var(--muted-foreground);
  font: 400 0.6875rem/1.55 var(--font-mono);
}

.dashboard-resources h2 {
  margin-bottom: 0.75rem;
  font: 600 1.125rem/1.3 var(--font-display);
}

.dashboard-resource {
  min-width: 0;
  overflow: hidden;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  background: var(--card);
}

.dashboard-resource h3 {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  padding: 0.625rem 0.875rem;
  border-bottom: 1px solid var(--divider);
  background: var(--secondary);
  font-size: 0.8125rem;
  font-weight: 600;
}

.dashboard-resource h3 svg {
  color: var(--muted-foreground);
}

.dashboard-connection {
  display: grid;
  gap: 0.25rem;
  padding: 0.625rem 0.875rem;
  overflow-wrap: anywhere;
}

.dashboard-connection dt {
  font-size: 0.8125rem;
  font-weight: 500;
}

.dashboard-connection dt span {
  margin-left: 0.375rem;
  color: var(--muted-foreground);
  font-size: 0.6875rem;
  font-weight: 400;
}

.dashboard-queues {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 0.75rem;
  text-transform: capitalize;
}

.dashboard-queues dd {
  font: 500 0.875rem/1.5 var(--font-mono);
}

.dashboard-components {
  border-top: 1px solid var(--divider);
  padding-block: 0.875rem;
  color: var(--muted-foreground);
  font-size: 0.8125rem;
}

.dashboard-components summary {
  width: fit-content;
  cursor: pointer;
}

.dashboard-components li {
  padding: 0.25rem 0.5rem;
  border: 1px solid var(--divider);
  border-radius: 4px;
  font-family: var(--font-mono);
  font-size: 0.6875rem;
}
</style>

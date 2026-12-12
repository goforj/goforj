<template>
  <div><section class="grid gap-6">
      <Card class="card-texture">
        <CardHeader class="mb-0">
          <template #title>
            <CardTitle class="inline-flex items-center gap-2">
              <ListChecks class="h-4 w-4 text-muted-foreground" />
              Job Queues
            </CardTitle>
          </template>
          <template #description>
            <CardDescription>Inspect queue health and manage jobs across supported drivers.</CardDescription>
          </template>
          <template #action>
            <div class="flex flex-wrap items-center justify-end gap-2">
              <div class="flex items-center gap-2 text-xs text-muted-foreground">
                <span class="text-[10px] uppercase tracking-[0.2em] text-muted">Refresh</span>
                <Select v-model="refreshIntervalModel">
                  <SelectTrigger class="w-[5.5rem]">
                    <SelectValue placeholder="Refresh" />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem v-for="option in refreshOptions" :key="option" :value="String(option)">
                    {{ option }}s
                    </SelectItem>
                  </SelectContent>
                </Select>
              </div>
              <Button variant="outline" @click="toggleRefresh">
                <component :is="autoRefresh ? Pause : Play" class="mr-1 h-3.5 w-3.5" />
                {{ autoRefresh ? "Pause refresh" : "Start refresh" }}
              </Button>
              <RefreshButton :refreshing="refreshingQueues" :on-click="reload" />
            </div>
          </template>
        </CardHeader>
        <CardContent>
          <div class="mb-4 grid gap-3 text-xs sm:flex sm:flex-wrap sm:items-end">
            <label class="grid min-w-0 flex-1 gap-1">Agent
              <select aria-label="Agent" class="runtime-select" v-model="target" :disabled="busy">
                <option v-if="!queueAgents.some(a => a.source === target)" :value="target">{{ target || "No queue agents" }}</option>
                <option v-for="agent in queueAgents" :key="agent.source" :value="agent.source">{{ agent.source }}</option>
              </select>
            </label>
            <label class="grid min-w-0 flex-1 gap-1">Connection
              <select aria-label="Connection" class="runtime-select" v-model="resource" :disabled="busy || !resources.length">
                <option v-if="resource && !connection" :value="resource">{{ resource }} (unavailable)</option>
                <option v-for="item in resources" :key="item.name" :value="item.name">{{ item.name }} · {{ item.driver }}{{ item.default ? " (default)" : "" }}</option>
              </select>
            </label>
            <span v-if="connection?.workers" class="py-2 text-muted-foreground">{{ connection.workers }} configured workers</span>
          </div>
          <p v-if="status" role="status" class="runtime-notice">{{ status }}</p>
          <div class="max-h-[60vh] overflow-auto rounded-xl border border-border/60">
            <table class="runtime-table w-full text-xs">
              <thead class="bg-muted/40 text-muted">
                <tr>
                  <th class="px-4 py-2 text-left">
                    <span class="inline-flex items-center gap-1">
                      <ListOrdered class="h-3.5 w-3.5" />
                      Queue
                    </span>
                  </th>
                  <th class="px-3 py-2 text-left">
                    <span class="inline-flex items-center gap-1">
                      <CircleDot class="h-3.5 w-3.5" />
                      Pending
                    </span>
                  </th>
                  <th class="px-3 py-2 text-left">
                    <span class="inline-flex items-center gap-1">
                      <Activity class="h-3.5 w-3.5" />
                      Active
                    </span>
                  </th>
                  <th class="px-3 py-2 text-left">
                    <span class="inline-flex items-center gap-1">
                      <CalendarClock class="h-3.5 w-3.5" />
                      Scheduled
                    </span>
                  </th>
                  <th class="px-3 py-2 text-left">
                    <span class="inline-flex items-center gap-1">
                      <RotateCw class="h-3.5 w-3.5" />
                      Retry
                    </span>
                  </th>
                  <th class="px-3 py-2 text-left">
                    <span class="inline-flex items-center gap-1">
                      <Archive class="h-3.5 w-3.5" />
                      Archived
                    </span>
                  </th>
                  <th class="px-3 py-2 text-left">
                    <span class="inline-flex items-center gap-1">
                      <CheckCircle2 class="h-3.5 w-3.5" />
                      Processed
                    </span>
                  </th>
                  <th class="px-3 py-2 text-left">
                    <span class="inline-flex items-center gap-1">
                      <XCircle class="h-3.5 w-3.5" />
                      Failed
                    </span>
                  </th>
                  <th class="px-3 py-2 text-left">
                    <span class="inline-flex items-center gap-1">
                      <PauseCircle class="h-3.5 w-3.5" />
                      Paused
                    </span>
                  </th>
                  <th class="px-3 py-2 text-left">
                    <span class="inline-flex items-center gap-1">
                      <SlidersHorizontal class="h-3.5 w-3.5" />
                      Actions
                    </span>
                  </th>
                </tr>
              </thead>
              <tbody>
                <tr v-if="queues.length === 0" class="border-t border-border/60">
                  <td colspan="10" class="px-4 py-2 text-muted">{{ refreshingQueues ? "Loading queues…" : "No queue statistics reported." }}</td>
                </tr>
                <tr
                  v-for="queue in queues"
                  :key="queue.name"
                  class="group border-t border-border/60 cursor-pointer"
                  :class="[
                    queue.name === selectedQueue ? 'bg-primary/10' : '',
                    queue.paused ? 'opacity-60' : '',
                  ]"
                  @click="selectQueue(queue.name)"
                >
                  <td data-label="Queue" class="px-4 py-2 text-foreground"><button type="button" class="font-medium hover:underline" :aria-pressed="selectedQueue === queue.name" @click.stop="selectQueue(queue.name)">{{ queue.name }}</button></td>
                  <td data-label="Pending" class="px-3 py-2 text-muted">{{ queue.pending }}</td>
                  <td data-label="Active" class="px-3 py-2 text-muted">{{ queue.active }}</td>
                  <td data-label="Scheduled" class="px-3 py-2 text-muted">{{ queue.scheduled }}</td>
                  <td data-label="Retry" class="px-3 py-2 text-muted">{{ queue.retry }}</td>
                  <td data-label="Archived" class="px-3 py-2 text-muted">{{ queue.archived }}</td>
                  <td data-label="Processed" class="px-3 py-2 text-muted">{{ queue.processed }}</td>
                  <td data-label="Failed" class="px-3 py-2 text-muted">{{ queue.failed }}</td>
                  <td data-label="Paused" class="px-3 py-2 text-muted">{{ queue.paused ? "yes" : "no" }}</td>
                  <td data-label="Actions" class="px-3 py-2 text-left">
                    <div class="flex flex-wrap items-center gap-3">
                      <Button
                        variant="outline"
                        size="icon-xs"
                        class="rounded-full border-destructive/60 text-destructive hover:bg-destructive/10 hover:text-destructive"
                        v-if="connection?.pause" :disabled="busy" :aria-label="(queue.paused ? 'Resume ' : 'Pause ') + queue.name" :title="(queue.paused ? 'Resume ' : 'Pause ') + queue.name"
                        @click.stop="togglePause(queue)"
                      >
                        <component :is="queue.paused ? Play : Pause" class="h-3 w-3" />
                      </Button>
                      <Button
                        variant="outline"
                        size="icon-xs"
                        class="rounded-full border-destructive/60 text-destructive hover:bg-destructive/10 hover:text-destructive"
                        v-if="connection?.admin" :disabled="busy" :aria-label="'Clear ' + queue.name" :title="'Clear ' + queue.name"
                        @click.stop="clearQueue(queue)"
                      >
                        <Trash2 class="h-3 w-3" />
                      </Button>
                    </div>
                  </td>
                </tr>
              </tbody>
            </table>
          </div>
          <div class="mt-4 rounded-xl border border-border/60 bg-card/60 p-4">
            <div class="mb-3 flex flex-wrap items-start justify-between gap-3 border-b border-border/50 pb-3">
              <div>
                <p class="text-xl font-semibold text-foreground">Throughput</p>
                <p class="text-sm text-muted-foreground">Processed vs failed jobs per bucket · {{ resolutionLabel }}</p>
              </div>
              <div class="flex flex-wrap items-center gap-2">
                <div class="flex flex-wrap items-center gap-2 text-xs">
                  <span
                    v-for="entry in queueWindowTotals"
                    :key="entry.name"
                    class="inline-flex items-center gap-2 whitespace-nowrap rounded-full border border-border/60 bg-muted/30 px-2.5 py-1"
                  >
                    <span class="font-medium text-foreground">{{ entry.name }}</span>
                    <span class="text-blue-600 dark:text-blue-300">P:{{ formatJobCount(entry.processed) }}</span>
                    <span class="text-muted-foreground">/</span>
                    <span class="text-red-600 dark:text-red-300">F:{{ formatJobCount(entry.failed) }}</span>
                  </span>
                </div>
                <div class="flex items-center gap-2">
                <button
                  v-for="option in resolutions"
                  :key="option.value"
                  class="rounded-full border border-border/60 px-3 py-1 text-sm transition"
                  :class="option.value === resolution ? 'bg-background text-foreground' : 'hover:border-border'"
                  @click="setResolution(option.value)"
                >
                  {{ option.label }}
                </button>
                </div>
              </div>
            </div>
            <div class="mt-4">
              <div v-if="history.length === 0" class="text-xs text-muted">{{ historyError || "No throughput samples for this window." }}</div>
              <div v-else class="space-y-3">
                <div v-if="insufficientSamples" class="text-sm text-muted-foreground">
                  Collecting samples... throughput needs at least 2 timeline points.
                </div>
                <div
                  ref="chartRef"
                  class="relative rounded-xl border border-border/50 bg-[rgba(7,10,16,0.78)] px-3 py-4 pl-11 shadow-[inset_0_1px_0_rgba(255,255,255,0.03)]"
                  @mousemove="onChartMove"
                  @mouseleave="clearHover"
                >
                  <svg viewBox="0 0 100 40" preserveAspectRatio="none" class="block h-32 w-full">
                    <defs>
                      <linearGradient id="processed-fill" x1="0" y1="0" x2="0" y2="1">
                        <stop offset="0%" stop-color="rgba(96, 165, 250, 0.32)" />
                        <stop offset="100%" stop-color="rgba(96, 165, 250, 0.02)" />
                      </linearGradient>
                      <linearGradient id="failed-fill" x1="0" y1="0" x2="0" y2="1">
                        <stop offset="0%" stop-color="rgba(239, 118, 122, 0.24)" />
                        <stop offset="100%" stop-color="rgba(239, 118, 122, 0.02)" />
                      </linearGradient>
                    </defs>
                    <line
                      v-for="x in chartGridX"
                      :key="`grid-x-${x}`"
                      :x1="x"
                      y1="2"
                      :x2="x"
                      y2="38"
                      stroke="rgba(255, 255, 255, 0.06)"
                      stroke-width="0.2"
                    />
                    <line
                      v-for="y in chartGridY"
                      :key="`grid-y-${y}`"
                      x1="0"
                      :y1="y"
                      x2="100"
                      :y2="y"
                      stroke="rgba(255, 255, 255, 0.06)"
                      stroke-width="0.2"
                    />
                    <path
                      v-for="series in chartLineSeriesWithPath"
                      :key="`area-${series.id}`"
                      :d="series.areaPath"
                      :fill="series.fillColor"
                    />
                    <path
                      v-for="series in chartLineSeriesWithPath"
                      :key="series.id"
                      :d="series.path"
                      fill="none"
                      :stroke="series.color"
                      stroke-width="1.5"
                      stroke-linecap="round"
                      stroke-linejoin="round"
                      :stroke-dasharray="series.kind === 'failed' ? '4 3' : undefined"
                      vector-effect="non-scaling-stroke"
                      shape-rendering="geometricPrecision"
                    />
                  </svg>
                  <div
                    v-if="hoverPoint"
                    class="pointer-events-none absolute inset-y-0"
                    :style="{ left: `${hoverLeft}%` }"
                  >
                    <div class="h-full w-px bg-border"></div>
                  </div>
                  <div
                    v-if="hoverPoint"
                    class="pointer-events-none absolute top-0 min-w-[140px] -translate-y-[110%] rounded-lg border border-border/60 bg-popover px-3 py-2 text-[10px] text-popover-foreground shadow-md"
                    :style="{ left: `calc(${tooltipLeft}% - 24px)` }"
                  >
                    <div class="text-[9px] uppercase tracking-[0.2em] text-muted">{{ hoverLabel }}</div>
                    <div v-if="hoverSeriesRows.length === 0" class="mt-1 text-muted">No activity</div>
                    <div
                      v-for="row in hoverSeriesRows"
                      :key="row.id"
                      class="mt-1 flex items-center justify-between gap-2"
                    >
                      <span :style="{ color: row.color }">{{ row.label }}</span>
                      <span>{{ formatJobCount(row.value) }}</span>
                    </div>
                  </div>
                  <div class="absolute left-0 top-0 flex h-full flex-col justify-between text-[10px] text-muted">
                  <span>{{ formatJobCount(chartMax) }}</span>
                    <span>0</span>
                  </div>
                  <div class="absolute -left-1 top-1/2 -translate-y-1/2 -rotate-90 text-[10px] uppercase tracking-[0.3em] text-muted">
                    Jobs
                  </div>
                </div>
                <div class="flex flex-wrap items-center gap-3 text-[10px] text-muted">
                  <span
                    v-for="series in chartLineSeriesWithPath"
                    :key="`legend-${series.id}`"
                    class="flex items-center gap-2"
                  >
                    <span class="h-2 w-2 rounded-full" :style="{ backgroundColor: series.color }"></span>
                    {{ series.label }}
                  </span>
                  <span class="text-[10px] uppercase tracking-[0.2em] text-muted">count</span>
                </div>
                <div class="flex items-center justify-between text-[10px] text-muted">
                  <span v-for="tick in timeLegendTicks" :key="tick.ts">{{ tick.label }}</span>
                </div>
                <div class="text-right text-[10px] text-muted">{{ chartMetaLabel }}</div>
              </div>
            </div>
          </div>
        </CardContent>
      </Card>

      <Card class="card-texture">
        <CardHeader>
          <template #title>
            <CardTitle>{{ selectedQueue || 'Jobs' }}</CardTitle>
          </template>
          <template #description>
            <CardDescription>{{ connection?.admin === false ? 'This driver reports queue totals only. Open job inspects for recorded executions.' : 'Select a job to see its payload, attempts and last error.' }}</CardDescription>
          </template>
          <template #action>
            <RefreshButton :disabled="!selectedQueue || !connection?.admin" :refreshing="refreshingJobs" :on-click="refreshJobs" />
          </template>
        </CardHeader>
        <CardContent>
          <RouterLink v-if="connection" :to="jobHistory()" class="text-sm text-chart-2 hover:underline">Inspect job executions →</RouterLink>
          <p v-if="jobError" class="runtime-notice" role="alert">{{ jobError }}</p>
          <template v-if="connection?.admin && selectedQueue">
          <div class="my-4 grid gap-4 text-xs sm:grid-cols-2">
            <FormField label="State">
              <Select v-model="selectedState">
                <SelectTrigger class="w-full">
                  <SelectValue placeholder="State" />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="pending">Pending</SelectItem>
                  <SelectItem value="active">Active</SelectItem>
                  <SelectItem value="scheduled">Scheduled</SelectItem>
                  <SelectItem value="retry">Retry</SelectItem>
                  <SelectItem value="archived">Archived</SelectItem>
                  <SelectItem value="completed">Completed</SelectItem>
                </SelectContent>
              </Select>
            </FormField>
            <FormField label="Search">
              <Input v-model="jobQuery" placeholder="Search this page by ID, type or error" />
            </FormField>
          </div>
          <div class="max-h-[60vh] overflow-auto rounded-xl border border-border/60">
            <table class="runtime-table w-full text-xs">
              <thead class="bg-muted/40 text-muted">
                <tr>
                  <th class="px-4 py-2 text-left">
                    <span class="inline-flex items-center gap-1">
                      <Fingerprint class="h-3.5 w-3.5" />
                      ID
                    </span>
                  </th>
                  <th class="px-4 py-2 text-left">
                    <span class="inline-flex items-center gap-1">
                      <Tag class="h-3.5 w-3.5" />
                      Type
                    </span>
                  </th>
                  <th class="px-4 py-2 text-left">
                    <span class="inline-flex items-center gap-1">
                      <FileText class="h-3.5 w-3.5" />
                      Payload
                    </span>
                  </th>
                  <th class="px-4 py-2 text-left">
                    <span class="inline-flex items-center gap-1">
                      <Clock class="h-3.5 w-3.5" />
                      Next / completed
                    </span>
                  </th>
                  <th class="px-2 py-2 text-left">
                    <span class="inline-flex items-center gap-1">
                      <SlidersHorizontal class="h-3.5 w-3.5" />
                      Actions
                    </span>
                  </th>
                </tr>
              </thead>
              <tbody>
                <tr v-if="filteredJobs.length === 0" class="border-t border-border/60">
                  <td colspan="5" class="px-4 py-4 text-muted-foreground">{{ refreshingJobs ? "Loading jobs…" : jobQuery ? "No matches on this page." : "No jobs in this state." }}</td>
                </tr>
                <template v-for="job in filteredJobs" :key="job.id">
                  <tr class="border-t border-divider">
                    <td data-label="Job ID" class="px-4 py-3"><button class="max-w-44 truncate font-mono text-chart-2 hover:underline" :aria-expanded="expanded === job.id" @click="expanded = expanded === job.id ? '' : job.id">{{ job.id }}</button></td>
                    <td data-label="Type" class="px-4 py-3">{{ job.application_type || job.type }}<p v-if="job.attempt != null" class="text-muted-foreground">Attempt {{ job.attempt }} · {{ job.max_retry }} retries max</p></td>
                    <td data-label="Payload" class="max-w-48 truncate px-4 py-3" :class="job.last_error ? 'text-destructive' : ''">{{ job.last_error || job.payload }}</td>
                    <td data-label="Next or completed" class="px-4 py-3">{{ localTime(job.next_process_at || job.completed_at) }}</td>
                    <td data-label="Actions" class="px-2 py-3"><div class="flex gap-2">
                      <Button v-if="['archived','retry','scheduled'].includes(selectedState)" :disabled="busy" variant="outline" size="sm" @click="jobAction('retry',job)">Retry</Button>
                      <Button v-if="selectedState === 'active'" :disabled="busy" variant="outline" size="sm" @click="jobAction('cancel',job)">Cancel</Button>
                      <Button v-else :disabled="busy" variant="outline" size="sm" @click="jobAction('delete',job)">Delete</Button>
                    </div></td>
                  </tr>
                  <tr v-if="expanded === job.id"><td colspan="5" class="bg-muted/30 p-4">
                    <p class="mb-2 break-all font-mono">{{ job.id }}</p>
                    <p v-if="job.last_error" class="mb-3 break-all text-destructive">{{ job.last_error }}</p>
                    <p v-if="job.application_type && job.application_type !== job.type" class="mb-1 text-muted-foreground">Transport payload · {{ job.type }}</p>
                    <pre class="max-h-72 max-w-[68vw] overflow-auto whitespace-pre-wrap break-all">{{ pretty(job.payload) }}</pre>
                    <RouterLink class="text-chart-2" :to="jobHistory(job.application_type || job.type)">Inspect this job type →</RouterLink>
                  </td></tr>
                </template>
              </tbody>
            </table>
          </div>
          <div class="mt-3 flex items-center justify-end gap-3 text-xs">
            <span>{{ total }} jobs · Page {{ page }} of {{ pages }}</span>
            <Button size="sm" variant="outline" :disabled="page <= 1" @click="page--">Previous</Button>
            <Button size="sm" variant="outline" :disabled="page >= pages" @click="page++">Next</Button>
          </div>
          </template>
        </CardContent>
      </Card>
    </section>
  </div>
</template>

<script setup lang="ts">
import { toast } from "vue-sonner";
import { connections, isQueueAgent, queueCommand, type Connection } from "../lib/queue-connections";
import { computed, onMounted, onUnmounted, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import { useLighthouseStore } from "../stores/lighthouse";
import {
  Activity,
  Archive,
  CalendarClock,
  CheckCircle2,
  CircleDot,
  Clock,
  FileText,
  Fingerprint,
  ListChecks,
  ListOrdered,
  Pause,
  PauseCircle,
  Play,
  RotateCw,
  SlidersHorizontal,
  Tag,
  Trash2,
  XCircle,
} from "lucide-vue-next";
import Button from "../components/ui/button/Button.vue";
import Card from "../components/ui/card/Card.vue";
import CardContent from "../components/ui/card/CardContent.vue";
import CardDescription from "../components/ui/card/CardDescription.vue";
import CardHeader from "../components/ui/card/CardHeader.vue";
import CardTitle from "../components/ui/card/CardTitle.vue";
import FormField from "../components/ui/form/FormField.vue";
import Input from "../components/ui/input/Input.vue";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "../components/ui/select";
import RefreshButton from "../components/ui/button/RefreshButton.vue";

type QueueSnapshot = {
  name: string;
  pending: number;
  active: number;
  scheduled: number;
  retry: number;
  archived: number;
  processed: number;
  failed: number;
  paused: boolean;
};

type JobSnapshot = {
  id: string;
  type: string;
  payload: string;
  application_type?: string;
  attempt?: number;
  max_retry?: number;
  last_error?: string;
  next_process_at?: string;
  completed_at?: string;
};

type HistoryPoint = {
  date: string;
  processed: number;
  failed: number;
  ts?: number;

};

const store = useLighthouseStore();
const { state, sendCommand } = store;
const route = useRoute();
const router = useRouter();
const param = (key: string) => typeof route.query[key] === "string" ? String(route.query[key]) : "";
const target = ref(param("agent"));
const resource = ref(param("resource"));
const resources = ref<Connection[]>([]);
const connection = computed(() => resources.value.find(item => item.name === resource.value));
const busy = ref(false);
const expanded = ref("");
const page = ref(1);
const total = ref(0);
const pages = computed(() => Math.max(1, Math.ceil(total.value / 50)));
const jobError = ref("");
const historyError = ref("");
const clock = ref(Date.now());
const localTime = (date?: string) => date ? new Date(date).toLocaleString() : "N/A";
const pretty = (payload: string) => {
  try { return JSON.stringify(JSON.parse(payload), null, 2); } catch { return payload; }
};
const queues = ref<QueueSnapshot[]>([]);
const jobs = ref<JobSnapshot[]>([]);
const history = ref<HistoryPoint[]>([]);
const historyByQueue = ref<Record<string, HistoryPoint[]>>({});
const selectedQueue = ref(param("queue"));
const selectedState = ref(["pending","active","scheduled","retry","archived","completed"].includes(param("state")) ? param("state") : "pending");
const jobQuery = ref("");
const jobHistory = (execution?: string) => {
  const c = connection.value;
  return {
    path: "/inspect/jobs",
    query: {
      agent: target.value,
      connection: c && !c.legacy ? c.name + " · " + c.driver : undefined,
      queue: c?.legacy ? undefined : selectedQueue.value || undefined,
      execution,
    },
  };
};
const status = ref("");
const refreshingQueues = ref(false);
const refreshingJobs = ref(false);
const resolution = ref<"15m" | "hour" | "day" | "week">("hour");
let refreshTimer: number | null = null;
const autoRefresh = ref(true);
const refreshInterval = ref(5);
const refreshOptions = [5, 10, 30, 60];
const chartRef = ref<HTMLElement | null>(null);
const hoverIndex = ref<number | null>(null);
let generation = 0;
let jobsGeneration = 0;
let historyGeneration = 0;

const resolutions = [
  { value: "15m" as const, label: "15m" },
  { value: "hour" as const, label: "1h" },
  { value: "day" as const, label: "1d" },
  { value: "week" as const, label: "1w" },
];

const refreshIntervalModel = computed({
  get: () => String(refreshInterval.value),
  set: (value: string) => {
    refreshInterval.value = Number(value);
  },
});

const queueAgents = computed(() =>
  state.agents.filter(isQueueAgent)
);
const resolutionLabel = computed(() => {
  switch (resolution.value) {
    case "15m":
      return "last 15 minutes";
    case "hour":
      return "last hour";
    case "week":
      return "last 7 days";
    default:
      return "last day";
  }
});

const filteredJobs = computed(() => {
  const needle = jobQuery.value.trim().toLowerCase();
  if (!needle) return jobs.value;
  return jobs.value.filter((job) => (job.application_type || job.type).toLowerCase().includes(needle) || job.id.toLowerCase().includes(needle) || job.last_error?.toLowerCase().includes(needle));
});

const resolutionWindowMs = computed(() => {
  switch (resolution.value) {
    case "15m":
      return 15 * 60 * 1000;
    case "hour":
      return 60 * 60 * 1000;
    case "week":
      return 7 * 24 * 60 * 60 * 1000;
    default:
      return 24 * 60 * 60 * 1000;
  }
});

const bucketCount = computed(() => {
  switch (resolution.value) {
    case "15m":
      return 15;
    case "hour":
      return 60;
    case "week":
      return 56;
    default:
      return 48;
  }
});

const bucketDurationMs = computed(() => {
  switch (resolution.value) {
    case "15m":
      return 60 * 1000; // 1m
    case "hour":
      return 60 * 1000; // 1m
    case "week":
      return 3 * 60 * 60 * 1000; // 3h
    default:
      return 30 * 60 * 1000; // 30m (1d view)
  }
});

const normalizePointTs = (point: HistoryPoint) => {
  const raw = point.ts ?? Date.parse(point.date);
  return raw < 1_000_000_000_000 ? raw * 1000 : raw;
};

const normalizeHistorySeries = (points: HistoryPoint[]) => {
  if (points.length === 0) return points;
  const sorted = [...points].sort((a, b) => (a.ts || 0) - (b.ts || 0));

  let comparisons = 0;
  let decreases = 0;
  for (let i = 1; i < sorted.length; i += 1) {
    comparisons += 1;
    const prev = sorted[i - 1];
    const curr = sorted[i];
    if ((curr.processed || 0) < (prev.processed || 0) || (curr.failed || 0) < (prev.failed || 0)) {
      decreases += 1;
    }
  }
  const decreaseRatio = comparisons > 0 ? decreases / comparisons : 0;

  // Some drivers expose bucket counters for long windows while others expose
  // cumulative totals. Normalize to cumulative so chart math is consistent.
  if (decreaseRatio > 0.25) {
    let runningProcessed = 0;
    let runningFailed = 0;
    return sorted.map((point) => {
      runningProcessed += Math.max(0, point.processed || 0);
      runningFailed += Math.max(0, point.failed || 0);
      return {
        ...point,
        processed: runningProcessed,
        failed: runningFailed,
      };
    });
  }

  // Handle occasional counter resets while preserving monotonic totals.
  let processedOffset = 0;
  let failedOffset = 0;
  let lastProcessed = Math.max(0, sorted[0].processed || 0);
  let lastFailed = Math.max(0, sorted[0].failed || 0);
  const out: HistoryPoint[] = [
    {
      ...sorted[0],
      processed: lastProcessed,
      failed: lastFailed,
    },
  ];
  for (let i = 1; i < sorted.length; i += 1) {
    const point = sorted[i];
    const rawProcessed = Math.max(0, point.processed || 0);
    const rawFailed = Math.max(0, point.failed || 0);

    if (rawProcessed+processedOffset < lastProcessed) {
      processedOffset += lastProcessed - (rawProcessed + processedOffset);
    }
    if (rawFailed+failedOffset < lastFailed) {
      failedOffset += lastFailed - (rawFailed + failedOffset);
    }

    lastProcessed = rawProcessed + processedOffset;
    lastFailed = rawFailed + failedOffset;
    out.push({
      ...point,
      processed: lastProcessed,
      failed: lastFailed,
    });
  }
  return out;
};

const chartPointsRaw = computed(() => {
  const start = chartWindowStart.value;
  const points = [...history.value]
    .map((point) => ({
      ...point,
      ts: normalizePointTs(point),
    }))
    .sort((a, b) => (a.ts || 0) - (b.ts || 0));
  const inWindow = points.filter((point) => (point.ts || 0) >= start);
  if (inWindow.length === 0) return [];
  const anchor = [...points].reverse().find((point) => (point.ts || 0) < start);
  if (!anchor) return inWindow;
  return [anchor, ...inWindow];
});
const insufficientSamples = computed(() => chartPointsRaw.value.length < 2);

const chartWindowEnd = computed(() => {
  const bucket = Math.max(1, bucketDurationMs.value);
  return Math.ceil(clock.value / bucket) * bucket;
});
const chartWindowStart = computed(() => chartWindowEnd.value - bucketCount.value * bucketDurationMs.value);

const perQueueBucketSeries = computed(() => {
  const byQueue: Record<string, Array<{ ts: number; processed: number; failed: number }>> = {};
  const start = chartWindowStart.value;
  const end = chartWindowEnd.value;
  const count = Math.max(bucketCount.value, 1);
  const bucketSize = Math.max(1, bucketDurationMs.value);
  const names = Object.keys(historyByQueue.value).sort((a, b) => a.localeCompare(b));

  for (const name of names) {
    const rawPoints = Array.isArray(historyByQueue.value[name]) ? historyByQueue.value[name] : [];
    const raw = normalizeHistorySeries(
      rawPoints
      .map((point) => ({
        ...point,
        ts: normalizePointTs(point),
        processed: Math.max(0, point.processed || 0),
        failed: Math.max(0, point.failed || 0),
      }))
      .filter((point) => (point.ts || 0) > 0)
      .sort((a, b) => (a.ts || 0) - (b.ts || 0))
    );

    const buckets = Array.from({ length: count }, (_, index) => ({
      ts: start + (index + 1) * bucketSize,
      processed: 0,
      failed: 0,
    }));
    if (raw.length < 2) {
      byQueue[name] = buckets;
      continue;
    }

    const distributeDelta = (
      startTs: number,
      endTs: number,
      processedDelta: number,
      failedDelta: number
    ) => {
      const span = Math.max(1, endTs - startTs);
      if (processedDelta <= 0 && failedDelta <= 0) {
        return;
      }
      const clippedStart = Math.max(start, startTs);
      const clippedEnd = Math.min(end, endTs);
      if (clippedEnd <= clippedStart) {
        return;
      }
      let idx = Math.max(0, Math.min(count - 1, Math.floor((clippedStart - start) / bucketSize)));
      while (idx < count) {
        const bucketStart = start + idx * bucketSize;
        const bucketEnd = bucketStart + bucketSize;
        const overlapStart = Math.max(bucketStart, clippedStart);
        const overlapEnd = Math.min(bucketEnd, clippedEnd);
        if (overlapEnd > overlapStart) {
          const ratio = (overlapEnd - overlapStart) / span;
          buckets[idx].processed += processedDelta * ratio;
          buckets[idx].failed += failedDelta * ratio;
        }
        if (bucketEnd >= clippedEnd) {
          break;
        }
        idx += 1;
      }
    };

    for (let i = 1; i < raw.length; i += 1) {
      const prev = raw[i - 1];
      const curr = raw[i];
      const prevTs = prev.ts || 0;
      const currTs = curr.ts || 0;
      if (prevTs <= 0 || currTs <= 0 || currTs <= prevTs) {
        continue;
      }
      if (currTs < start || prevTs > end) {
        continue;
      }
      const processedDelta = Math.max(0, (curr.processed || 0) - (prev.processed || 0));
      const failedDelta = Math.max(0, (curr.failed || 0) - (prev.failed || 0));
      distributeDelta(prevTs, currTs, processedDelta, failedDelta);
    }
    byQueue[name] = buckets;
  }
  return byQueue;
});

const chartSeriesColors = [
  "#60a5fa",
  "#22d3ee",
  "#34d399",
  "#fbbf24",
  "#a78bfa",
  "#f472b6",
];

const chartLineSeries = computed(() => {
  const entries: Array<{
    id: string;
    queue: string;
    kind: "processed" | "failed";
    label: string;
    color: string;
    points: Array<{ ts: number; value: number }>;
    path: string;
  }> = [];
  const names = Object.keys(perQueueBucketSeries.value).sort((a, b) => a.localeCompare(b));
  for (let i = 0; i < names.length; i += 1) {
    const name = names[i];
    const buckets = perQueueBucketSeries.value[name] || [];
    const base = chartSeriesColors[i % chartSeriesColors.length];
    const processedPoints = buckets.map((point) => ({ ts: point.ts, value: point.processed }));
    const failedPoints = buckets.map((point) => ({ ts: point.ts, value: point.failed }));
    const processedMax = processedPoints.reduce((max, point) => Math.max(max, point.value), 0);
    const failedMax = failedPoints.reduce((max, point) => Math.max(max, point.value), 0);
    if (processedMax > 0) {
      entries.push({
        id: `${name}:processed`,
        queue: name,
        kind: "processed",
        label: `${name} processed`,
        color: base,
        points: processedPoints,
        path: "",
      });
    }
    if (failedMax > 0) {
      entries.push({
        id: `${name}:failed`,
        queue: name,
        kind: "failed",
        label: `${name} failed`,
        color: "#fca5a5",
        points: failedPoints,
        path: "",
      });
    }
  }
  return entries;
});

const chartMax = computed(() => {
  const values = chartLineSeries.value.flatMap((series) => series.points.map((point) => point.value));
  return Math.max(1, ...values);
});

const buildCoords = (points: Array<{ ts: number; value: number }>) => {
  if (points.length === 0) return [];
  const lastIndex = Math.max(points.length - 1, 1);
  return points.map((point, index) => ({
    x: (index / lastIndex) * 100,
    y: 38 - (point.value / chartMax.value) * 34,
  }));
};

const smoothPath = (coords: Array<{ x: number; y: number }>) => {
  if (coords.length === 0) return "";
  if (coords.length === 1) return `M ${coords[0].x.toFixed(2)} ${coords[0].y.toFixed(2)}`;
  let path = `M ${coords[0].x.toFixed(2)} ${coords[0].y.toFixed(2)}`;
  for (let i = 1; i < coords.length - 1; i += 1) {
    const xc = (coords[i].x + coords[i + 1].x) / 2;
    const yc = (coords[i].y + coords[i + 1].y) / 2;
    path += ` Q ${coords[i].x.toFixed(2)} ${coords[i].y.toFixed(2)}, ${xc.toFixed(2)} ${yc.toFixed(2)}`;
  }
  const last = coords.length - 1;
  path += ` Q ${coords[last - 1].x.toFixed(2)} ${coords[last - 1].y.toFixed(2)}, ${coords[last].x.toFixed(2)} ${coords[last].y.toFixed(2)}`;
  return path;
};

const chartLineSeriesWithPath = computed(() =>
  chartLineSeries.value.map((series) => {
    const coords = buildCoords(series.points);
    const line = smoothPath(coords);
    const area =
      coords.length === 0
        ? ""
        : `${line} L ${coords[coords.length - 1].x.toFixed(2)} 38.00 L ${coords[0].x.toFixed(2)} 38.00 Z`;
    return {
      ...series,
      path: line,
      areaPath: area,
      fillColor: series.kind === "failed" ? "rgba(252, 165, 165, 0.08)" : "rgba(96, 165, 250, 0.12)",
    };
  })
);
const chartGridX = [0, 12.5, 25, 37.5, 50, 62.5, 75, 87.5, 100];
const chartGridY = [4, 10, 16, 22, 28, 34, 38];
const hoverPoint = computed(() => {
  const idx = hoverIndex.value;
  if (idx === null) return null;
  const firstSeries = chartLineSeriesWithPath.value[0];
  if (!firstSeries || !firstSeries.points[idx]) return null;
  return firstSeries.points[idx];
});
const hoverSeriesRows = computed(() => {
  const idx = hoverIndex.value;
  if (idx === null) return [];
  return chartLineSeriesWithPath.value
    .map((series) => ({
      id: series.id,
      label: series.label,
      color: series.color,
      value: series.points[idx]?.value ?? 0,
    }))
    .filter((row) => row.value > 0);
});
const formatJobCount = (value: number) => Math.max(0, Math.round(value)).toString();
const hoverLeft = computed(() => {
  const count = Math.max(bucketCount.value, 1);
  if (count <= 1) return 0;
  const idx = hoverIndex.value ?? 0;
  return Math.min(100, Math.max(0, (idx / (count - 1)) * 100));
});
const tooltipLeft = computed(() => {
  const left = hoverLeft.value;
  if (left < 5) return 5;
  if (left > 70) return 70;
  return left;
});
const hoverLabel = computed(() => {
  const point = hoverPoint.value;
  if (!point) return "";
  return new Date(point.ts).toLocaleString();
});

const formatLegendTime = (ts: number) => {
  const date = new Date(ts);
  switch (resolution.value) {
    case "week":
      return date.toLocaleDateString([], { month: "short", day: "numeric" });
    case "day":
      return date.toLocaleTimeString([], { hour: "numeric", minute: "2-digit" });
    default:
      return date.toLocaleTimeString([], { hour: "numeric", minute: "2-digit" });
  }
};

const timeLegendTicks = computed(() => {
  const start = chartWindowStart.value;
  const end = chartWindowEnd.value;
  const mid = start + (end - start) / 2;
  return [
    { ts: start, label: formatLegendTime(start) },
    { ts: mid, label: formatLegendTime(mid) },
    { ts: end, label: formatLegendTime(end) },
  ];
});

const queueWindowTotals = computed(() => {
  return Object.entries(perQueueBucketSeries.value)
    .map(([name, buckets]) => ({
      name,
      processed: buckets.reduce((sum, bucket) => sum + Math.max(0, bucket.processed || 0), 0),
      failed: buckets.reduce((sum, bucket) => sum + Math.max(0, bucket.failed || 0), 0),
    }))
    .sort((a, b) => a.name.localeCompare(b.name));
});

const chartMetaLabel = computed(() => {
  const pointsCount = chartLineSeriesWithPath.value[0]?.points.length ?? 0;
  const start = new Date(chartWindowStart.value);
  const end = new Date(chartWindowEnd.value);
  const fmt = (d: Date) =>
    d.toLocaleTimeString([], {
      hour: "numeric",
      minute: "2-digit",
    });
  if (resolution.value === "week") {
    const dateFmt = (d: Date) => d.toLocaleDateString([], { month: "short", day: "numeric" });
    return `${pointsCount} points · ${dateFmt(start)} - ${dateFmt(end)}`;
  }
  if (resolution.value === "day") {
    return `${pointsCount} points · ${start.toLocaleDateString([], { month: "short", day: "numeric" })}, ${fmt(start)} - ${end.toLocaleDateString([], { month: "short", day: "numeric" })}, ${fmt(end)}`;
  }
  return `${pointsCount} points · ${fmt(start)} - ${fmt(end)}`;
});

const onChartMove = (event: MouseEvent) => {
  const el = chartRef.value;
  if (!el) return;
  const count = chartLineSeriesWithPath.value[0]?.points.length ?? 0;
  if (count === 0) return;
  const rect = el.getBoundingClientRect();
  const x = Math.min(Math.max(event.clientX - rect.left, 0), rect.width);
  const idx = count === 1 ? 0 : Math.round((x / rect.width) * (count - 1));
  hoverIndex.value = idx;
};

const clearHover = () => {
  hoverIndex.value = null;
};

const setResolution = (value: "15m" | "hour" | "day" | "week") => {
  resolution.value = value;
};

const metricsWindow = computed(() => (resolution.value === "15m" ? "hour" : resolution.value));

const clearJobs = () => {
  jobsGeneration++;
  jobs.value = [];
  total.value = 0;
  jobError.value = "";
  expanded.value = "";
  refreshingJobs.value = false;
};

const clearData = () => {
  generation++;
  refreshingQueues.value = false;
  clearSnapshots();
};

const clearSnapshots = () => {
  historyGeneration++;
  queues.value = [];
  history.value = [];
  historyByQueue.value = {};
  historyError.value = "";
  clearJobs();
};

const refreshJobs = async () => {
  const c = connection.value;
  if (!c?.admin || !queues.value.some(q => q.name === selectedQueue.value)) return;
  const id = ++jobsGeneration;
  refreshingJobs.value = true;
  try {
    const data = await queueCommand(sendCommand, target.value, c, "queue:jobs", {
      queue: selectedQueue.value, state: selectedState.value, page: page.value, page_size: 50,
    });
    if (id !== jobsGeneration) return;
    jobError.value = "";
    jobs.value = data.jobs || [];
    total.value = Number(data.total ?? jobs.value.length);
    if (page.value > pages.value) page.value = pages.value;
  } catch (error) {
    if (id !== jobsGeneration) return;
    jobs.value = [];
    total.value = 0;
    jobError.value = String(error);
  } finally {
    if (id === jobsGeneration) refreshingJobs.value = false;
  }
};

const refreshHistory = async () => {
  const c = connection.value;
  if (!c || !queues.value.length) return;
  const id = ++historyGeneration;
  try {
    const data = await queueCommand(sendCommand, target.value, c, "queue:metrics:all", {
      queues: queues.value.map(q => q.name), window: metricsWindow.value,
    });
    if (id !== historyGeneration) return;
    clock.value = Date.now();
    historyError.value = "";
    historyByQueue.value = data.points_by_queue || {};
    history.value = Object.values(historyByQueue.value).flatMap(points => points || []);
  } catch (error) {
    if (id !== historyGeneration) return;
    history.value = [];
    historyByQueue.value = {};
    historyError.value = String(error);
  }
};

const reload = async () => {
  const agent = queueAgents.value.find(a => a.source === target.value);
  if (!agent || !state.socketConnected) {
    clearData();
    resources.value = [];
    status.value = !state.socketConnected ? "Waiting for the console connection." :
      target.value ? "Selected agent unavailable. Choose another agent." : "Waiting for a queue agent.";
    return;
  }
  const id = ++generation;
  refreshingQueues.value = true;
  try {
    const list = await connections(sendCommand, agent);
    if (id !== generation) return;
    const previous = connection.value;
    const next = list.find(item => item.name === resource.value);
    if (previous && (previous.driver !== next?.driver || previous.queue !== next?.queue)) {
      clearSnapshots();
      page.value = 1;
    }
    resources.value = list;
    if (!resource.value && list.length) {
      resource.value = (list.find(item => item.default) || list[0]).name;
    }
    const c = connection.value;
    if (!c) throw new Error(resource.value ? "Selected connection unavailable. Choose another connection." : "No configured queues.");
    const data = await queueCommand(sendCommand, agent.source, c, "queue:queues");
    if (id !== generation) return;
    queues.value = data.queues || [];
    status.value = "";
    if (!selectedQueue.value) selectedQueue.value = queues.value.find(q => q.name === c.queue)?.name || queues.value[0]?.name || "";
    if (!queues.value.some(q => q.name === selectedQueue.value)) {
      clearJobs();
      if (selectedQueue.value) status.value = "Selected queue unavailable. Select a queue below.";
    }
    if (!queues.value.length) {
      historyGeneration++;
      history.value = [];
      historyByQueue.value = {};
    }
    await Promise.all([refreshJobs(), refreshHistory()]);
  } catch (error) {
    if (id !== generation) return;
    clearData();
    status.value = String(error);
  } finally {
    if (id === generation) refreshingQueues.value = false;
  }
};

const selectQueue = (name: string) => {
  if (busy.value) return;
  selectedQueue.value = name;
  status.value = "";
  page.value = 1;
  clearJobs();
  void refreshJobs();
};

const act = async (action: string, label: string, queue: string, id?: string) => {
  const c = connection.value;
  const agent = target.value;
  if (busy.value || !c || !window.confirm(label + " on " + agent + " / " + c.name + " / " + queue + "?")) return;
  busy.value = true;
  try {
    await queueCommand(sendCommand, agent, c, action, { queue, id });
    toast.success(label + " succeeded");
    await reload();
  } catch (error) {
    toast.error(String(error));
  } finally {
    busy.value = false;
  }
};
const clearQueue = (q: QueueSnapshot) => act("queue:clear", "Permanently clear queued jobs", q.name);
const togglePause = (q: QueueSnapshot) => act(q.paused ? "queue:resume" : "queue:pause", q.paused ? "Resume" : "Pause", q.name);
const jobAction = (action: string, job: JobSnapshot) =>
  act("queue:job:" + action, action + " job " + job.id, selectedQueue.value, job.id);

watch(() => queueAgents.value.find(a => a.source === target.value)?.connected_at, () => {
  resources.value = [];
  clearData();
}, { flush: "sync" });
watch(() => [state.socketConnected, ...queueAgents.value.map(a => a.source + a.connected_at)].join("|"), () => {
  if (!target.value && queueAgents.value.length) {
    target.value = queueAgents.value[0].source;
  } else void reload();
}, { immediate: true });
watch(target, () => {
  resources.value = [];
  resource.value = "";
  selectedQueue.value = "";
  page.value = 1;
  clearData();
  void reload();
}, { flush: "sync" });
watch(resource, (_, old) => {
  if (!old || !resource.value) return;
  selectedQueue.value = "";
  page.value = 1;
  clearData();
  void reload();
}, { flush: "sync" });
watch(selectedState, () => {
  clearJobs();
  if (page.value !== 1) page.value = 1;
  else void refreshJobs();
});
watch(page, () => { clearJobs(); void refreshJobs(); });
watch(resolution, () => { void refreshHistory(); });
watch([target, resource, selectedQueue, selectedState, resolution, refreshInterval], () => {
  void router.replace({ query: { ...route.query, agent: target.value || undefined, resource: resource.value || undefined,
    queue: selectedQueue.value || undefined, state: selectedState.value, range: resolution.value, refresh: refreshInterval.value } });
});

const tick = () => {
  if (!document.hidden && !refreshingQueues.value && !busy.value && autoRefresh.value) void reload();
};
const toggleRefresh = () => { autoRefresh.value = !autoRefresh.value; };
const resetTimer = () => {
  window.clearInterval(refreshTimer ?? undefined);
  if (autoRefresh.value) refreshTimer = window.setInterval(tick, refreshInterval.value * 1000);
};
watch([autoRefresh, refreshInterval], resetTimer);
onMounted(() => {
  const range = resolutions.find(item => item.value === param("range"));
  if (range) resolution.value = range.value;
  if (refreshOptions.includes(Number(param("refresh")))) refreshInterval.value = Number(param("refresh"));
  if (!refreshingQueues.value) void reload();
  resetTimer();
  window.addEventListener("focus", tick);
});
onUnmounted(() => {
  clearData();
  window.removeEventListener("focus", tick);
  window.clearInterval(refreshTimer ?? undefined);
});
</script>

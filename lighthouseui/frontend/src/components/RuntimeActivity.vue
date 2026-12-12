<template>
  <section aria-label="Captured activity" class="space-y-3">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <h2>Recent activity</h2>
      <span class="text-xs text-muted-foreground"
        >Last 5 minutes · Latest 500 captures
        <button class="ml-2 text-chart-2 hover:underline" :disabled="loading" @click="refresh">
          {{ loading ? "Refreshing…" : "Refresh" }}
        </button>
      </span>
    </div>
    <p v-if="error" role="alert" class="runtime-notice">
      Could not load activity. Check your connection and retry.
    </p>
    <p v-else-if="!sample.recent.length" class="runtime-notice">
      {{
        loading
          ? "Checking for activity…"
          : "No recent captures. Send a request or run a job with inspection enabled."
      }}
    </p>
    <template v-else>
      <div class="grid grid-cols-2 gap-3 lg:grid-cols-4">
        <RouterLink
          v-for="tile in tiles"
          :key="tile.label"
          :to="{ path: tile.path, query: { window: '5m', status: tile.failed ? 'error' : undefined } }"
          class="rounded-xl border border-divider bg-card p-4 hover:border-chart-2"
        >
          <p class="text-xs text-muted-foreground">{{ tile.label }}</p>
          <p class="mt-2 text-2xl font-semibold tabular-nums" :class="tile.warn ? 'text-destructive' : ''">
            {{ tile.value }}
          </p>
          <p class="mt-1 text-xs text-muted-foreground">{{ tile.note }}</p>
        </RouterLink>
      </div>
      <div
        v-if="sample.failures.length || sample.slow.length || sample.slowQueries.length"
        class="grid gap-3 lg:grid-cols-3"
      >
        <div v-for="list in lists" :key="list.label" class="min-w-0 rounded-xl border border-divider p-4">
          <h3 class="mb-2 text-sm font-semibold">{{ list.label }}</h3>
          <p v-if="!list.rows.length" class="text-xs text-muted-foreground">None in this sample.</p>
          <RouterLink
            v-for="row in list.rows"
            :key="row.trace_id"
            :to="target(row, list.sql)"
            class="flex items-center gap-3 border-t border-divider py-2 text-xs hover:text-chart-2"
          >
            <span class="text-muted-foreground">{{ row.source }}</span
            ><span class="flex-1 truncate font-mono">{{ row.name }}</span
            ><span>{{ (list.sql ? row.max_query_ms : row.duration_ms) || 0 }} ms</span>
          </RouterLink>
        </div>
      </div>
    </template>
  </section>
</template>
<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from "vue";
import { activity, type Capture } from "../lib/runtime-activity";
import { inspectLogTarget } from "../lib/inspect-links";
import { lighthousePath } from "../lib/base-path";
const sample = ref(activity([], Date.now()));
const error = ref(false);
const loading = ref(false);
const target = (row: Capture, sql = false) => {
  const link = inspectLogTarget({ source: row.source, inspect_id: row.trace_id });
  if (!link) return "/logs";
  return sql ? { ...link, query: { ...link.query, kind: "slow" } } : link;
};
const lists = computed(() => [
  { label: "Slow SQL · 100 ms or more", rows: sample.value.slowQueries, sql: true },
  { label: "Recent failures", rows: sample.value.failures },
  { label: "Slow requests · 500 ms or more", rows: sample.value.slow },
]);
const tiles = computed(() => {
  const m = sample.value;
  return [
    {
      label: "Captured requests",
      value: m.requests,
      note: (m.requests / 5).toFixed(1) + " per minute",
      path: "/inspect/requests",
    },
    {
      label: "Request p95",
      value: m.requests ? m.p95 + " ms" : "N/A",
      note: "Response time",
      path: "/inspect/requests",
    },
    {
      label: "Request errors",
      value: m.requests ? ((m.errors * 100) / m.requests).toFixed(1) + "%" : "N/A",
      note: m.errors + " failed",
      warn: m.errors > 0,
      failed: true,
      path: "/inspect/requests",
    },
    {
      label: "Failed jobs",
      value: m.failedJobs,
      note: "Captured executions",
      warn: m.failedJobs > 0,
      failed: true,
      path: "/inspect/jobs",
    },
  ];
});
const refresh = async () => {
  if (loading.value || document.hidden) return;
  loading.value = true;
  try {
    const res = await fetch(lighthousePath("/api/inspect?limit=500"), { signal: AbortSignal.timeout(8000) });
    if (!res.ok) throw new Error();
    sample.value = activity((await res.json()).inspects || [], Date.now());
    error.value = false;
  } catch {
    error.value = true;
  } finally {
    loading.value = false;
  }
};
let timer: number;
onMounted(() => {
  void refresh();
  timer = window.setInterval(refresh, 10000);
});
onUnmounted(() => window.clearInterval(timer));
</script>

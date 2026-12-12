<template>
  <section
    v-if="steps.length > 1 || failed"
    class="mb-4 rounded-xl border border-divider bg-muted/20 p-3"
    aria-label="Related executions"
  >
    <div class="flex items-center justify-between gap-2 text-xs">
      <h3 class="font-semibold">Trace workflow</h3>
      <span class="text-muted-foreground">From the latest 500 captures</span>
    </div>
    <button v-if="failed" @click="refresh" class="py-2 text-xs text-chart-2">
      Related activity unavailable. Retry
    </button>
    <ol v-else class="mt-2 divide-y divide-divider">
      <li v-for="step in steps" :key="step.trace_id">
        <RouterLink
          :to="inspectLogTarget({ source: step.source, inspect_id: step.trace_id })!"
          :aria-current="step.trace_id === current.trace_id ? 'step' : undefined"
          class="flex items-center gap-2 rounded px-1 py-2 text-xs hover:bg-muted aria-[current=step]:text-chart-2"
        >
          <span class="font-mono text-muted-foreground">{{ offset(step) }}</span>
          <span>{{ step.source }}</span>
          <span v-if="step.labels?.driver" class="hidden text-muted-foreground md:block"
            >{{ step.labels.connection }} · {{ step.labels.driver }}</span
          >
          <span class="min-w-0 flex-1 truncate" :title="step.agent_key">{{ step.name }}</span>
          <span :class="step.status === 'error' ? 'text-destructive' : ''">{{ step.status }}</span>
          <span class="font-mono">{{ step.duration_ms || 0 }} ms</span>
        </RouterLink>
      </li>
    </ol>
  </section>
</template>
<script setup lang="ts">
import { computed, ref, watch, onUnmounted } from "vue";
import { workflow, type Capture } from "../lib/runtime-activity";
import { inspectLogTarget } from "../lib/inspect-links";
import { lighthousePath } from "../lib/base-path";
const props = defineProps<{ current: Capture; live: boolean }>();
const records = ref<Capture[]>([]);
const failed = ref(false);
const steps = computed(() =>
  workflow(records.value, props.current).filter((step) =>
    inspectLogTarget({ source: step.source, inspect_id: step.trace_id }),
  ),
);
const offset = (step: Capture) =>
  "+" + (Date.parse(step.started_at) - Date.parse(steps.value[0].started_at)) + " ms";
let loading = false;
let last = 0;
const refresh = async () => {
  if (loading || !props.current.otel_trace_id || document.hidden) return;
  loading = true;
  try {
    const response = await fetch(lighthousePath("/api/inspect?limit=500"), { signal: AbortSignal.timeout(8000) });
    if (!response.ok) throw new Error();
    records.value = (await response.json()).inspects || [];
    last = Date.now();
    failed.value = false;
  } catch {
    failed.value = true;
  } finally {
    loading = false;
  }
};
watch(
  () => props.current.otel_trace_id,
  () => {
    if (Date.now() - last > 5000) void refresh();
  },
  { immediate: true },
);
const timer = window.setInterval(() => {
  if (props.live) void refresh();
}, 15000);
onUnmounted(() => window.clearInterval(timer));
</script>

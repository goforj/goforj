<template>
  <div class="inline-flex min-w-max items-center gap-2 text-xs font-medium" role="status">
    <span class="size-2 rounded-full" :class="!state.socketConnected ? 'bg-destructive' : ready ? 'bg-chart-3' : 'bg-chart-2'" />
    {{ !state.socketConnected ? "Offline" : state.agentError ? "Agents unavailable" : ready ? "Live" : "Waiting for agents" }}
  </div>
</template>

<script setup lang="ts">
import { computed } from "vue";
import { useLighthouseStore } from "../stores/lighthouse";
const { state } = useLighthouseStore();
const ready = computed(() => !state.agentError && state.agents.length > 0);
</script>

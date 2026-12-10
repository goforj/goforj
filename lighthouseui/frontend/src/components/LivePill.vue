<template>
  <div class="inline-flex min-w-max items-center gap-2 text-xs font-medium" role="status">
    <span
      class="inline-flex h-2 w-2 rounded-full"
      :class="connected ? 'bg-chart-3' : 'bg-destructive'"
    />
    <span :class="connected ? 'text-foreground' : 'text-destructive'">{{ connected ? "Live" : "Offline" }}</span>
  </div>
</template>

<script setup lang="ts">
import { computed } from "vue";
import { useLighthouseStore } from "../stores/lighthouse";

const store = useLighthouseStore();
const connected = computed(() => store.state.socketConnected);
</script>

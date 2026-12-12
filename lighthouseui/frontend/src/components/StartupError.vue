<template>
  <main class="grid min-h-screen place-items-center bg-background p-6 text-foreground">
    <section class="max-w-md rounded-xl border border-divider bg-card p-6" role="alert">
      <LighthouseMark class="mb-5 size-9" />
      <h1 class="workspace-heading">Lighthouse is unavailable</h1>
      <p class="my-4 text-sm text-muted-foreground">
        Check that the HTTP App is running and reachable. Retry to reopen this page.
      </p>
      <Button @click="retry">Retry connection</Button>
    </section>
  </main>
</template>
<script setup lang="ts">
import Button from "./ui/button/Button.vue";
import LighthouseMark from "./LighthouseMark.vue";
const retry = () => window.location.reload();
</script>

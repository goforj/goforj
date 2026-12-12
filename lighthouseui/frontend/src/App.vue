<template>
  <div class="lighthouse-app min-h-screen w-full bg-background text-foreground">
    <SidebarProvider
      :inert="showReconnectOverlay"
      :style="{
        '--sidebar-width': '13rem',
        '--header-height': '3.5rem',
      }"
    >
      <AppSidebar
        v-if="!isLogin"
        @logout="handleLogout"
      />

      <SidebarInset :class="isLogin ? 'main-surface-login' : 'main-surface'">
        <header
          v-if="!isLogin"
          data-slot="app-header"
          class="shrink-0 border-b border-divider"
        >
          <div class="flex h-(--header-height) w-full items-center gap-2 px-4 lg:px-6">
            <SidebarTrigger class="-ml-1" />
            <Separator orientation="vertical" class="mx-2 data-[orientation=vertical]:h-4" />
            <Breadcrumb class="min-w-0">
              <BreadcrumbList>
                <BreadcrumbItem v-if="pageSection" class="hidden md:block">
                  <span>{{ pageSection }}</span>
                </BreadcrumbItem>
                <BreadcrumbSeparator v-if="pageSection" class="hidden md:block" />
                <BreadcrumbItem>
                  <BreadcrumbPage class="inline-flex items-center gap-1.5">
                    {{ pageTitle }}
                  </BreadcrumbPage>
                </BreadcrumbItem>
              </BreadcrumbList>
            </Breadcrumb>
            <div class="ml-auto flex min-w-0 items-center gap-3">
              <div class="hidden min-w-0 items-center lg:flex">
                <AgentPills />
              </div>
              <LivePill />
              <Separator orientation="vertical" class="hidden data-[orientation=vertical]:h-4 sm:block" />
              <button type="button" class="header-command" aria-label="Open command menu" @click="commandOpen = true">
                <Search class="size-4" aria-hidden="true" />
                <span class="hidden lg:inline">Search</span>
              </button>
              <button
                type="button"
                class="goforj-mode-switch"
                role="switch"
                :aria-checked="isDark"
                :aria-label="isDark ? 'Switch to light mode' : 'Switch to dark mode'"
                @click="toggleTheme"
              >
                <span class="goforj-mode-switch__thumb">
                  <Moon v-if="isDark" aria-hidden="true" />
                  <Sun v-else aria-hidden="true" />
                </span>
              </button>
            </div>
          </div>
        </header>
        <div :class="isLogin ? 'flex flex-1' : 'main-content-area flex flex-1 flex-col p-4 lg:p-6'">
          <RouterView v-if="isLogin || (ready && authenticated)" />
        </div>
      </SidebarInset>
    </SidebarProvider>
    <div
      v-if="showReconnectOverlay"
      class="reconnect-overlay"
      aria-live="polite"
      aria-busy="true"
    >
      <div class="reconnect-overlay__panel">
        <div class="reconnect-overlay__pulse" />
        <p class="reconnect-overlay__eyebrow">Live connection lost</p>
        <h2 class="reconnect-overlay__title">Reconnecting to Lighthouse</h2>
        <p class="reconnect-overlay__copy">
          Your view will refresh when the console reconnects.
        </p>
      </div>
    </div>
    <CommandMenu
      v-if="!isLogin && authenticated"
      :open="commandOpen"
      @update:open="(value) => (commandOpen = value)"
    />
  </div>
  <Toaster />
</template>

<script setup lang="ts">
import { RouterView, useRoute, useRouter } from "vue-router";
import { computed, onBeforeUnmount, onMounted, ref, watch } from "vue";
import { Moon, Search, Sun } from "lucide-vue-next";
import { useLighthouseStore } from "./stores/lighthouse";
import { appNavSections } from "./lib/navigation";
import AppSidebar from "./components/AppSidebar.vue";
import AgentPills from "./components/AgentPills.vue";
import LivePill from "./components/LivePill.vue";
import CommandMenu from "./components/CommandMenu.vue";
import { Toaster } from "./components/ui/sonner";
import {
  Breadcrumb,
  BreadcrumbItem,
  BreadcrumbList,
  BreadcrumbPage,
  BreadcrumbSeparator,
} from "./components/ui/breadcrumb";
import { Separator } from "./components/ui/separator";
import {
  SidebarProvider,
  SidebarInset,
  SidebarTrigger,
} from "./components/ui/sidebar";

const store = useLighthouseStore();
const route = useRoute();
const router = useRouter();
const isLogin = computed(() => route.path === "/login");
const ready = computed(() => store.state.bootstrapped);
const authenticated = computed(() => store.state.authenticated);
const pageTitle = computed(() => (route.meta?.title as string) || "Dashboard");
const pageSection = computed(() => appNavSections.find(
  (section) => section.items.some((item) => item.url === route.path)
)?.title);
const showReconnectOverlay = computed(
  () => !isLogin.value && ready.value && authenticated.value && store.state.reconnecting
);

const isDark = ref(true);
const commandOpen = ref(false);
let keydownHandler: ((event: KeyboardEvent) => void) | null = null;

const applyTheme = (value: boolean) => {
  document.documentElement.classList.toggle("dark", value);
  localStorage.setItem("theme", value ? "dark" : "light");
};

const toggleTheme = () => {
  isDark.value = !isDark.value;
  applyTheme(isDark.value);
};

onMounted(() => {
  const stored = localStorage.getItem("theme");
  const next = stored ? stored === "dark" : true;
  isDark.value = next;
  applyTheme(next);
});

onMounted(() => {
  keydownHandler = (event: KeyboardEvent) => {
    if (showReconnectOverlay.value) return;
    const target = event.target as HTMLElement | null;
    const tag = target?.tagName?.toLowerCase();
    if (tag === "input" || tag === "textarea" || tag === "select" || target?.isContentEditable) {
      return;
    }
    if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "k") {
      event.preventDefault();
      commandOpen.value = !commandOpen.value;
    }
  };
  window.addEventListener("keydown", keydownHandler);
});

onBeforeUnmount(() => {
  if (keydownHandler) {
    window.removeEventListener("keydown", keydownHandler);
  }
});

watch(
  () => store.state.authenticated,
  (authenticated) => {
    if (authenticated) {
      store.connectSocket();
    }
    if (!authenticated && route.path !== "/login") {
      commandOpen.value = false;
      router.replace({ path: "/login", query: { next: route.fullPath } });
    }
  }
);

watch(
  () => route.path,
  () => {
    commandOpen.value = false;
  }
);

watch(
  pageTitle,
  (title) => {
    document.title = `GoForj Lighthouse | ${title || "Dashboard"}`;
  },
  { immediate: true }
);

const handleLogout = async () => {
  await store.logout();
  router.replace("/login");
};

</script>

<script setup lang="ts">
import type { SidebarProps } from "./ui/sidebar";
import {
  BookOpen,
  Github,
} from "lucide-vue-next";
import NavDocuments from "./NavDocuments.vue";
import NavMain from "./NavMain.vue";
import NavUser from "./NavUser.vue";
import LighthouseMark from "./LighthouseMark.vue";
import goforjMarkDark from "../assets/goforj-mark-dark.svg";
import goforjMarkLight from "../assets/goforj-mark-light.svg";
import { appNavSections } from "../lib/navigation";
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarHeader,
  SidebarRail,
} from "./ui/sidebar";

const props = withDefaults(defineProps<SidebarProps>(), {
  collapsible: "icon",
});

const navSections = appNavSections;

const navDocuments = [
  { title: "Repository", url: "https://github.com/goforj/goforj", icon: Github, external: true },
  { title: "Documentation", url: "https://goforj.dev", icon: BookOpen, external: true },
];

const user = {
  name: "goforj",
  email: "lighthouse",
  avatarDark: goforjMarkDark,
  avatarLight: goforjMarkLight,
};

defineEmits<{
  (event: "logout"): void;
}>();
</script>

<template>
  <Sidebar v-bind="props">
    <SidebarHeader>
      <RouterLink
        to="/"
        aria-label="Lighthouse dashboard"
        class="flex items-center gap-2.5 rounded-md px-2 group-data-[collapsible=icon]:justify-center group-data-[collapsible=icon]:px-0"
      >
        <LighthouseMark class="size-7 shrink-0" aria-hidden="true" />
        <span class="font-display text-[17px] font-bold tracking-tight group-data-[collapsible=icon]:hidden">Lighthouse</span>
      </RouterLink>
    </SidebarHeader>
    <SidebarContent>
      <NavMain :sections="navSections" />
      <NavDocuments :items="navDocuments" />
    </SidebarContent>
    <SidebarFooter>
      <NavUser :user="user" @logout="$emit('logout')" />
    </SidebarFooter>
    <SidebarRail />
  </Sidebar>
</template>

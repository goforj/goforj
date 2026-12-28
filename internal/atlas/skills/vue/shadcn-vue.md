## Build from the installed kit

Start in the owning frontend. Inspect components.json, package.json, src/components/ui, src/style.css and a working view. The installed [shadcn-vue](https://www.shadcn-vue.com/) source defines the supported props, slots and variants. Use the project's package manager and dependency versions. Reuse local primitives before adding a component or building a custom control.

### Navigation

For a sidebar, start with src/components/AppSidebar.vue, NavMain.vue and src/lib/navigation.ts. Replace sample destinations with product routes. Keep SidebarProvider, Sidebar, SidebarInset, SidebarTrigger and the existing rail, header, content and footer. Compose SidebarGroup, SidebarMenu, SidebarMenuItem and SidebarMenuButton. Put RouterLink inside SidebarMenuButton with as-child. Bind is-active to the matched route. Use SidebarMenuBadge for counts.

Keep the starter's icon collapse, tooltips, keyboard shortcut and mobile sheet. Verify the active route after reload, the trigger in both layouts, sheet dismissal on navigation and focus return. Scroll long content and inspect the bottom edge for a gap. Check that an expanded sidebar, a collapsed sidebar and the inset each reserve the intended width once. A custom list of links inside the shell loses the menu behavior.

### Controls and state

- Compose forms with Field, labels, Input, Textarea, Select and visible field errors. Keep form state when saving fails. Use Dialog or Sheet for focused edits and AlertDialog for destructive confirmation. Give overlays an accessible title and return focus to the trigger.
- Use Table for comparable values, Tabs for switching panels and DropdownMenu for secondary actions. Use links for routes. Check keyboard focus separately from selected tabs. Remove duplicate borders from local overrides and keep focus-visible rings.
- Use the installed theme variables, spacing and variants. Keep feature styles local. Preserve sign-in, theme switching and existing global styles. Reach for custom behavior only where the installed components cannot express the interaction.

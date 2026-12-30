## Compose the installed React components

Inspect components.json, package.json, src/components/ui and src/style.css in the owning frontend. Follow the installed [shadcn/ui](https://ui.shadcn.com/) source for variants, imports and props. Keep the project's package manager and pinned dependencies. Check the files even if the component examples are disabled.

### Navigation and routing

Extend the routes and AppSidebar in src/App.tsx. For sidebar navigation keep SidebarProvider, Sidebar, SidebarInset, SidebarTrigger and SidebarRail. Compose SidebarGroup, SidebarMenu, SidebarMenuItem and SidebarMenuButton. Pass asChild to SidebarMenuButton, render a React Router Link inside it and derive isActive from the current location. Keep the icon tooltips, collapse shortcut, mobile sheet and dismissal on navigation. Check both sidebar states and the bottom edge after a long scroll.

Give every destination and record detail a route. Keep shareable filters, sort order and paging in useSearchParams. Verify fresh loads and reloads of nested URLs against the served App. Check Back and Forward between a filtered list and a detail. Preserve auth guards and use buttons for actions.

### Forms and data

- Use the local Field, Input, Select and Button components with visible labels and errors. Use Dialog or Sheet for focused edits and AlertDialog for destructive confirmation. Restore focus when an overlay closes.
- Keep the active record and request state in the owning component or hook. Abort or ignore stale requests when the location changes. Distinguish empty results from request failures. Preserve input on failure and prevent duplicate submissions. Confirm writes against the server after reload.
- Use Table for comparable rows and Tabs for related panels. Keep active styling separate from keyboard focus. Prefer local variants and theme tokens to global CSS overrides. Run the frontend's configured type checks and production build.

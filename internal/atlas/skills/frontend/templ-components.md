## Compose server-rendered pages

Find the owning starterui package from the App's routes.go. Inspect layout.templ, dashboard.templ, ui.templ, the shared view models and the frontend's src/shell.css and src/style.css. Reuse installed Basecoat styles and templ components. Follow the installed markup when a component example is disabled. Keep navigation, theme and authentication in the shared layout.

### Navigation and history

Extend appSidebar and appSidebarNavigation in layout.templ for workspace navigation. Preserve the sidebar trigger, active link with aria-current, keyboard access, desktop collapse and mobile dismissal. Use native links with real href destinations. Give each icon link an accessible name and a distinct icon. Put sidebar-text on expanded-only panels such as progress summaries so they disappear in the collapsed rail. Keep page identity and filters in server routes and query parameters. Verify a copied URL, refresh and history restoration.

### Forms and partial responses

- Give inputs visible labels, names and field errors. Use real form actions, preserve submitted values on failure and keep the existing CSRF and session checks. Prevent duplicate submissions and confirm a successful write survives reload.
- Render the same templ component for the initial page and the htmx fragment. Keep the target ID stable after a swap. Validate the intended target and return a complete page for direct requests and history restoration. Keep authorization identical across both paths.
- Leave usable content visible during a slow request. Check the error response actually reaches the intended region. Restore focus after a swap and announce material status changes. Verify controls still work after a second swap.
- Edit .templ sources and the owning frontend's source styles. Run the configured asset build, regenerate through GoForj and test the owning Go package. Inspect the served page and the actual fragment response in a browser.

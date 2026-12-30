## Required application behavior

Apply these requirements to every Vue feature, including the first generated screen. Match the existing architecture and scale the checks to the changed behavior.

### Give navigation real URLs

- Extend `src/router.ts` with Vue Router routes for navigable screens and record details. A selected record must have a stable path such as `/tickets/:id`. Local component state alone cannot represent a destination. Handle unknown routes and missing records with a useful recovery action.
- Direct loads, refresh and browser back/forward must restore the intended view. Derive the selected record from route params and reload its data when params change. Preserve the starter's history routing, scroll restoration and authentication guards. Verify the served App's SPA fallback with a nested URL, including the production serving path when available. Do not replace API errors or missing assets with the HTML shell.
- Keep shareable filters, sorting and pagination in the owning route's query parameters. Read and validate them on entry and history navigation. Reset pagination when filters change. Keep unrelated screens' query state separate. Keep transient dialogs and unsaved form fields local unless the task requires a URL. Keep secrets out of URLs.
- Use `RouterLink` or real anchors for navigation so copy link, open in new tab and modifier clicks work. Use buttons for actions. Do not use `href="#"` or click-only containers as navigation. Keep active navigation and page titles consistent with the current route.

### Complete the data and action states

- Implement loading, empty, error and ready states for data views. Distinguish an empty result from a failed request. Keep usable data visible during refresh. Cancel or ignore stale responses when the route or query changes.
- Forms must validate input, show field and request errors, indicate saving and prevent duplicate submissions. Preserve input on failure. Show success only after the server confirms the write. Provide a working retry or recovery action for recoverable failures. Confirm destructive actions and handle missing or forbidden records deliberately.
- Make every visible control work or omit it. Do not substitute sample data, fake counts, success toasts or local-only changes for the requested server behavior. Connect persistence through the owning App's GoForj controllers, authentication, input validation, injected services and typed ORM queries. Read the matching GoForj skills before adding backend artifacts.
- Reuse the installed components and theme tokens. Use accessible names and labels, visible keyboard focus and keyboard-operable controls. Manage dialog focus and restore it on close. Verify that narrow layouts preserve access to navigation, form errors and primary actions.

### Verify behavior before handoff

Walk through the running App at desktop and phone widths. Open a record's deep link in a fresh tab, refresh it and use browser back/forward between records and filtered lists. Confirm route params and query state restore the same view. Exercise keyboard navigation, an empty result, a failed request with retry and the main create or edit flow. Verify saved data after reload. Inspect the browser console and failed network requests.

Run the checks configured in the frontend's `package.json`, including type checking and the production build when provided. Run the owning App's GoForj build after backend or wiring changes. Add focused regression coverage for new routing and state behavior when the Project has a test harness. Fix failures and repeat affected checks. Report the observed results and any blocked checks. A screenshot alone does not establish functional correctness.

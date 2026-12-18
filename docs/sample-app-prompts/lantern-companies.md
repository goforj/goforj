# Lantern follow-up prompt

Extend the existing Lantern help desk so several companies can use it. Preserve the existing architecture, Vue frontend, and data.

Each company has its own departments, tickets, settings, and reports. A person can belong to multiple companies with a different role in each. Administrators manage only their own company.

Move existing records into a default company. Preserve account access, roles, ticket references, history, attachments, and report downloads. Verify the upgrade against a populated copy of the existing database.

Add a company switcher to Vue. After a switch, show only the selected company's navigation, permissions, and data. A late response from the previous company must never replace the current view. Handle old ticket links and revoked memberships safely.

Enforce company access on the server for every request and download. Keep search results, cached dashboards, queued work, notifications, scheduled actions, and exports separate by company.

Test with two companies and a user who is an administrator in one and a customer in the other. Try direct API requests and download links that cross company boundaries. Start an export in one company, switch companies before it finishes, and verify the result stays with the original company.

Run the original workflows and the new tests. Build both the backend and Vue frontend. Document the upgrade steps and how to demonstrate company isolation locally. Report what you verified and any remaining limitations.

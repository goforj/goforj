# Lantern sample app prompt

Build **Lantern**, an internal help desk for a company with multiple departments, in the provided GoForj project. Use the existing Vue frontend and a JSON API. I want to run it locally with SQLite and local services, without external accounts.

Follow the project's conventions. Work only in this project. Make reasonable decisions independently and finish the implementation, including the browser workflows and tests.

## Accounts and departments

Let people register, sign in, and sign out. New accounts start as customers. Administrators manage roles and department memberships.

- Customers can open tickets and access only their own tickets.
- Support agents can work on tickets in their departments. An agent can belong to several departments.
- Administrators can manage all tickets and create, edit, or archive departments. Each department has a configurable first response target. Keep existing tickets accessible when a department closes to new requests.

Enforce these permissions on the server, including searches, downloads, and dashboard results.

## Vue frontend

Build a responsive interface that uses the live API. Give each role a useful starting screen.

- Customers land on **My tickets**. Let them open a ticket with a subject, description, department, priority, and optional file attachments. Show a reference such as `TKT-000123` after submission.
- Agents land in an inbox. Support search, filters, sorting, and pagination. Preserve the inbox filters and page when an agent returns from a ticket.
- The ticket detail view shows the conversation, attachments, and permitted actions. Make **Public reply** and **Internal note** visually distinct. Customers must never receive internal notes in the UI, API, activity history, or notifications.
- Administrators can manage departments and memberships, review the dashboard, and request and download reports.

Make forms usable with a keyboard. Show validation errors beside the relevant fields. Preserve drafts when a submission fails. Give each screen useful loading, empty, and error states.

## Ticket workflow

Support low, normal, high, and urgent priorities. Tickets start open and can move through in progress, waiting on customer, and resolved. Define the allowed transitions and reject invalid changes.

Let agents assign a ticket to themselves or another agent in the ticket's department. Record who changed the assignee, priority, or status and when. Let customers reply to their tickets. A customer reply should return a waiting ticket to the active queue.

Notify the assigned agent when an assignment changes. Notify the customer when staff post a public reply. Deliver notifications in the background through a local sender. Retry failed deliveries without duplicating successful ones.

## Automation

Periodically check for unresolved tickets that have missed the department's first response target. Measure from creation to the first public staff reply. Internal notes and assignment changes do not count as responses.

Escalate each overdue ticket once and notify the department's agents. Resolve tickets that have waited more than seven days for a customer reply. Provide CLI commands to run both checks on demand.

## Dashboard and reports

Show staff ticket counts by status and priority, average first response time by department, overdue tickets, and recent activity. Cache expensive calculations and refresh affected results when tickets change.

Let administrators request a CSV export for a date range. Generate it in the background and store it locally. Show progress or failure in Vue and offer a download when the file is ready. Delete exports older than seven days.

## Demonstration and tests

Provide a CLI command to seed realistic demo accounts, departments, and tickets. Include overdue tickets and tickets ready for automatic resolution so I can try both operations immediately. Add a command that summarizes the workload by department.

Test permissions, invalid transitions, attachments, notification retries, repeated automation runs, dashboard updates, and export access. Include frontend tests. Exercise this workflow in a browser with separate customer and agent sessions.

1. Open a ticket with an attachment as a customer.
2. Find the ticket in the agent inbox, claim it, add an internal note, and post a public reply.
3. Return as the customer. Verify the reply is visible and the internal note is absent, including in the API response.
4. Sign in as an administrator, request a report, and download the completed CSV.

Add useful application logs. Document how to run the app, seed data, sign in as each role, exercise background work, and run the tests. Build the backend and frontend, run the tests, and fix failures. Report what you verified and anything you could not run.

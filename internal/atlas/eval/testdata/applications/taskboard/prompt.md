Build a small project management app in PROJECT_ROOT. Follow the project's conventions and leave it ready to build and run. Use the existing SQLite database and authentication. This is one shared workspace for all signed-in users.

- Teams own projects and projects own tasks. Store each separately. Different teams can have projects with the same name.
- `forj tasks:import <file>` imports CSV with the header `team,project,title,due_at`. Dates are RFC3339. Reject blank fields or bad dates without partially importing the file. Reimporting the same file must not duplicate tasks.
- Signed-in users can list tasks at `GET /api/v1/tasks`. Return a JSON array with numeric id, team, project, title, due_at, done and reminded. Return an empty array when there are no tasks. `POST /api/v1/tasks/{id}/complete` marks a task done. Return 404 for unknown tasks. Both endpoints must return 401 without authentication.
- Check every hour for overdue unfinished tasks. Deliver a background notification containing the task title through the configured local sender. Provide `forj tasks:remind` to run the same process on demand and wait for local delivery before exiting. Mark each successfully notified task as reminded and skip it on later runs. Never contact external services.
- Include focused tests and brief instructions. Work only in this project. Use disposable local data for testing.

# Lighthouse runtime

The framework serves the Lighthouse dashboard, API and WebSockets. The generated App connects its HTTP, jobs and scheduler processes to the framework agent.

## Migrate the local Lighthouse package

1. Save your work. Review `git status --short -- internal/lighthouse` and inspect the directory for untracked or ignored files, including compiled dashboard assets. Search for imports of your Project's `internal/lighthouse` and any scripts building `internal/lighthouse/ui`.
2. Move the whole directory to a backup outside the Go module. Use a persistent backup location for custom code. From the Project root, these commands create a sibling directory and print its name.

   ```sh
   backup=$(mktemp -d ../lighthouse-backup.XXXXXX)
   mv internal/lighthouse "$backup/"
   printf '%s\n' "$backup"
   ```

3. Update owner-written imports to `github.com/goforj/goforj/lighthouse`. Review changes to any private handlers, agent code or tests against the corresponding framework package. The framework still accepts the existing agent protocol. For a custom dashboard, copy the contents of the compiled bundle into `internal/http/lighthouse-ui/` and update your frontend build output to that path. Include `index.html` and the immediate files in `assets/`. Leave this directory absent to use the shipped dashboard.
4. Run `forj render`, `forj build` and `go test ./...`. Confirm that `internal/lighthouse` is absent and inspect the generated diff. Start the App, open `/lighthouse` and verify that your agents appear. For a custom dashboard, check a distinctive page and a referenced asset before retiring the backup.

## Connect to Lighthouse

Open `http://localhost:3000/lighthouse` on the host running the App. Use the App's HTTP port if it differs. The dashboard, sign-in, API, and all three WebSocket endpoints accept direct loopback connections by default. The rest of the App keeps its configured listener.

For a deployment with agents on other hosts, a container gateway, or an operator reverse proxy, set `LIGHTHOUSE_ALLOW_REMOTE=true` on the **App serving Lighthouse** and restart it. Keep `LIGHTHOUSE_SECRET` configured on both the server and agents. Restrict ingress to the operator network and use HTTPS and WSS. Existing remote agents receive 404 until the server opts in. Setting `LIGHTHOUSE_URL` on an agent only selects its destination.

In the default mode, use `localhost` or a loopback IP in the URL. The server checks both TCP endpoints and rejects forwarded requests. Keep public proxies from forwarding the Lighthouse path. A local relay that rewrites the host and removes all proxy headers is indistinguishable from a local client.

# Lighthouse runtime

The framework owns the console, dashboard, resource browsers and benchmarks. Each App wires its routes, resource managers, logger and inspect history into the framework.

## Migrate the local Lighthouse package

1. Save your work. Review local edits, including ignored dashboard assets, under `internal/lighthouse`, `internal/jobs`, `internal/schedules` and `internal/http/lighthouse.go`. Search for owner-written imports of the local Lighthouse package and scripts that build its UI.
2. Archive the obsolete scaffold files before rendering. From the Project root, this creates a backup alongside the module and prints its location. Projects with fewer components have fewer files to move.

   ```sh
   (
     set -e
     backup=$(mktemp -d ../lighthouse-backup.XXXXXX)
     printf 'Lighthouse backup: %s\n' "$backup"
     for old in internal/lighthouse internal/http/lighthouse.go \
       internal/jobs/lighthouse.go internal/jobs/lighthouse_queue.go \
       internal/jobs/lighthouse_benchmark.go internal/jobs/benchmark_run_cmd.go \
       internal/jobs/benchmark_system.go internal/schedules/lighthouse.go
     do
       if [ -e "$old" ] || [ -L "$old" ]; then
         mkdir -p "$backup/$(dirname "$old")"
         mv "$old" "$backup/$old"
       fi
     done
   )
   ```

   Check `app/wire/wire_gen.go` and `app/<name>/wire/wire_gen.go` for imports of the retired local Lighthouse package. Move any affected Wire-generated file into the backup before rendering. The renderer runs `go mod tidy` before rebuilding the Wire injectors, so a stale generated import can stop the upgrade.

3. Update owner-written imports to `github.com/goforj/goforj/lighthouse`. Port custom resource commands as a `lighthouse.Capability` and pass them to the corresponding process agent. Custom callers that start an agent directly pass their process logger to `Start(ctx, logger)`. The framework supplies the stock benchmark command through `benchmark.NewCommand`.
4. To keep a custom dashboard, copy its compiled `index.html` and `assets/` into `internal/http/lighthouse-ui/` and update your frontend build output to that path. Leave the directory absent to use the shipped dashboard.
5. Run `forj render`, `forj build` and `go test ./...`. Review the regenerated HTTP mount and Wire providers. Confirm that `internal/lighthouse` is absent. Start the App, open `/lighthouse`, and check that the expected agents and resources appear. For a custom dashboard, verify a distinctive page and a referenced asset.

## Connect to Lighthouse

Open `http://localhost:3000/lighthouse` on the host running the App. Use the App's HTTP port if it differs. The dashboard, sign-in, API, and all three WebSocket endpoints accept direct loopback connections by default. The rest of the App keeps its configured listener.

For a deployment with agents on other hosts, a container gateway, or an operator reverse proxy, set `LIGHTHOUSE_ALLOW_REMOTE=true` on the **App serving Lighthouse** and restart it. Keep `LIGHTHOUSE_SECRET` configured on both the server and agents. Restrict ingress to the operator network and use HTTPS and WSS. Existing remote agents receive 404 until the server opts in. Setting `LIGHTHOUSE_URL` on an agent only selects its destination.

In the default mode, use `localhost` or a loopback IP in the URL. The server checks both TCP endpoints and rejects forwarded requests. Keep public proxies from forwarding the Lighthouse path. A local relay that rewrites the host and removes all proxy headers is indistinguishable from a local client.

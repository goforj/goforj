# Ingress resource contexts

HTTP handlers, job handlers, and commands can use the current App's configured resources for work at the entry point. A typed carrier makes those resources available through the same object that represents the entry point. Services and repositories continue to declare their own dependencies through constructors.

## Package ownership

| Ingress | Carrier | Existing package | Underlying input |
| --- | --- | --- | --- |
| HTTP | `*http.Request` | `internal/http` | `web.Context` |
| Jobs | `*jobs.Context` | `internal/jobs` | The job attempt's `context.Context` |
| CLI | `*cmd.Context` | `internal/cmd` | The command's `context.Context` |

The Project defines these packages once. The default App configures them through `app/wire`. An App named `admin` configures the same packages through `app/admin/wire`. Each graph passes its own configured managers to the adapters. If one route handler is registered in both Apps, its cache accessor resolves against the App whose router invoked it. A job uses the graph of the worker that handles it.

The carriers live for one invocation and borrow long-lived managers. A carrier preserves the underlying cancellation, deadline, and context values. Adapters supply the manager references directly through typed fields. The existing App graph still owns construction and cleanup. A separate command process initializes its own graph from that App's configuration.

## First implementation

Each carrier exposes the App's existing resource accessors.

| Resource | Accessors |
| --- | --- |
| Cache | `Cache()`, `Caches()` |
| Database | `DB()` |
| Events | `Bus()`, `Events()` |
| Feature flags | `Features()` |
| Logging | `Logger()` |
| Mail | `Mail()` |
| Notifications | `Notifications()` |
| Queues | `Queue()`, `Queues()` |
| Search | `Searches()` |
| Storage | `Storage()` |

Every App has a logger. The Project emits the other accessors when it generates their resource family. If a family is available in the Project and the current App has it disabled, its accessors return nil. Each carrier returns the concrete managers that its App already builds. For example, `Queues().Exports()` uses the generated queue accessor. `Queue()` calls the manager's `Default()` method. `Cache()` returns a handle bound to the current HTTP request, job attempt, or command. That handle uses the app's existing cache store and carries cancellation and deadlines into cache operations.

An HTTP controller can adapt a typed handler to `web.Handler` when it registers a route. A job can adapt its typed handler to the queue callback at registration. The CLI binds `*cmd.Context` alongside the standard context when it runs a command. The existing callback signatures remain supported.

```go
func showProduct(r *http.Request) error {
	return renderProduct(r.Context(), r.Cache())
}

func handleExport(j *jobs.Context, message queue.Message) error {
	return processExport(j, message, j.Queues().Exports())
}

func (w *WarmCacheCommand) Run(c *cmd.Context) error {
	return w.warm(c, c.Cache())
}
```

Wire supplies `http.Resources` to route providers and `jobs.Resources` to job providers. The providers pass that value when they register typed handlers.

```go
func ProvideRoutes(resources http.Resources) []web.RouteGroup {
	return []web.RouteGroup{
		web.NewRouteGroup("/api/v1", []web.Route{
			web.NewRoute("GET", "/products", http.AdaptHandler(showProduct, resources)),
		}),
	}
}

func registerExport(manager *queues.Manager, resources jobs.Resources) {
	manager.Register("export", jobs.AdaptHandler(handleExport, resources))
}
```

The proposed carrier types depend on their respective boundary packages. A domain package that a boundary package already imports would create an import cycle if it imported the carrier. Keep typed entry points at the invocation boundary and let them call domain code. Existing handlers using library callbacks can continue to use those signatures.

The current manager import paths remain in use. [Internal resource layout](https://github.com/goforj/goforj/pull/282) covers package relocation separately.

## Acceptance criteria

- A CLI-only Project renders without cache, queue, or HTTP dependencies introduced by the carriers.
- A Project with multiple Apps supplies each invocation with the appropriate manager references, including an App with a resource disabled.
- A typed HTTP handler preserves Web context rebinding and its OpenAPI contract. A typed job handler receives its original message. A typed command receives the standard context through the CLI runner.
- Existing callback forms continue to work. Verify the generated code with the Project's pinned Wire version.
- Rerendering preserves existing application files and rejects conflicts at generated ingress paths.

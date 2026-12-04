# Ingress resource contexts

HTTP handlers, job handlers, and commands can use the current App's configured cache or queue for work at the entry point. A typed carrier makes those resources available through the same object that represents the entry point. Services and repositories continue to declare their own dependencies through constructors.

## Package ownership

| Ingress | Carrier | Existing package | Underlying input |
| --- | --- | --- | --- |
| HTTP | `*http.Request` | `internal/http` | `web.Context` |
| Jobs | `*jobs.Context` | `internal/jobs` | The job attempt's `context.Context` |
| CLI | `*cmd.Context` | `internal/cmd` | The command's `context.Context` |

The Project defines these packages once. The default App configures them through `app/wire`. An App named `admin` configures the same packages through `app/admin/wire`. Each graph passes its own configured managers to the adapters. If one route handler is registered in both Apps, its cache accessor resolves against the App whose router invoked it. A job uses the graph of the worker that handles it.

The carriers live for one invocation and borrow long-lived managers. A carrier preserves the underlying cancellation, deadline, and context values. Adapters supply the manager references directly through typed fields. The existing App graph still owns construction and cleanup. A separate command process initializes its own graph from that App's configuration.

## First implementation

Start with the existing cache and queue managers. Expose `Cache()` and `Queue()` for defaults and `Caches()` and `Queues()` for named selection. Emit an accessor family when the Project generates that family. An accessor returns nil if the Project supports that family but the current App has it disabled. An App can check the accessor before using an optional resource. Each carrier holds the concrete managers that its App already builds. The plural accessors return those managers, so a handler can use generated methods such as `Queues().Exports()`. The singular accessors call the manager's `Default()` method.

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

Wire supplies the existing managers to the App's route and job providers. Each adapter receives the managers the provider chooses to expose.

```go
route := web.NewRoute("GET", "/products", http.AdaptHandler(showProduct, http.Resources{
	Caches: cacheManager,
}))
queueManager.Register("export", jobs.AdaptHandler(handleExport, jobs.Resources{
	Queues: queueManager,
}))
```

The proposed carrier types depend on their respective boundary packages. A domain package that a boundary package already imports would create an import cycle if it imported the carrier. Keep typed entry points at the invocation boundary and let them call domain code. Existing handlers using library callbacks can continue to use those signatures.

The current manager import paths remain in use. [Internal resource layout](https://github.com/goforj/goforj/pull/282) covers package relocation separately.

## Acceptance criteria

- A CLI-only Project renders without cache, queue, or HTTP dependencies introduced by the carriers.
- A Project with multiple Apps supplies each invocation with the appropriate manager references, including an App with a resource disabled.
- A typed HTTP handler preserves access to `web.Context`. A typed job handler receives its original message. A typed command receives the standard context through the CLI runner.
- Existing callback forms continue to work. Verify the generated code with the Project's pinned Wire version.

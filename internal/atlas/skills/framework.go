package skills

import (
	"fmt"
	"strings"
	"unicode"
)

// FrameworkGuide groups related tasks into one discoverable offline skill.
type FrameworkGuide struct {
	Name, Description string
	Topics            []Topic
}

// Topic pairs the first implementation decision with an observable check and a docs section.
type Topic struct {
	Title, Path, Heading string
	Keywords             string
	Action, Check        string
}

// Matches recognizes whole words and phrases, including hyphenated spellings.
func (t Topic) Matches(task string) bool {
	words := " " + strings.Join(strings.FieldsFunc(strings.ToLower(task), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }), " ") + " "
	for _, term := range strings.Split(t.Keywords, "|") {
		if strings.Contains(words, " "+term+" ") {
			return true
		}
	}
	return false
}

// offlineSkill keeps the detailed checks available without MCP or a docs checkout.
func (g FrameworkGuide) offlineSkill() Skill {
	var out strings.Builder
	out.WriteString("Check the owning App, enabled components and versions in go.mod. Use the selected App's command help before enabling optional components. For a named App, put its name after `forj` in App commands.\n")
	for _, t := range g.Topics {
		fmt.Fprintf(&out, "\n## [%s](https://goforj.dev/%s)\n\n%s\n\n%s\n", t.Title, t.Path, t.Action, t.Check)
	}
	return skill(g.Name, g.Description, out.String())
}

// FrameworkGuides supplies the same task guidance to agent files, skills and workflow plans.
func FrameworkGuides() []FrameworkGuide {
	return []FrameworkGuide{
		{"goforj-http-handlers", "Route requests to handlers, inject services, validate input and return HTTP responses.", []Topic{
			{
				Title:    "Routing",
				Path:     "applications/routes",
				Heading:  "Route Groups",
				Keywords: "routing|route|routes|mount",
				Action:   "Declare `web.NewRoute` in the controller's Routes method. Apply the group prefix once in the App's routes.go.",
				Check:    "Compare `forj route:list` with a request to the mounted path and method.",
			},
			{
				Title:    "Handlers",
				Path:     "applications/controllers",
				Heading:  "Call a Service",
				Keywords: "handler|handlers|controller|controllers|endpoint|endpoints",
				Action:   "Use `forj make:controller users` for a new controller. Pass `ctx.Context()` to the injected service. " + HTTPHandlerDesign,
				Check:    "Exercise the registered handler and check that cancellation reaches the service.",
			},
			{
				Title:    "Application Services",
				Path:     "applications/services",
				Heading:  "Share the User Lookup",
				Keywords: "application service|application services|service layer|inject a service|shared service|dependency injection",
				Action:   "Register service constructors in `appSet` in the App's wire/inject_services_app.go. Inject the service into each adapter.",
				Check:    "Run `forj build` and exercise the same operation through the command and handler when both exist.",
			},
			{
				Title:    "Requests",
				Path:     "applications/requests",
				Heading:  "Read a Path or Query Parameter",
				Keywords: "request|requests|query parameter|query parameters|path parameter|request headers",
				Action:   "Read `ctx.Param`, `ctx.Query` and `ctx.Header` separately. Use `ctx.Request().URL.Query()` for repeated values.",
				Check:    "Test missing and repeated parameters. Keep server-owned values out of the body DTO.",
			},
			{
				Title:    "Validation",
				Path:     "applications/requests-validation",
				Heading:  "Bind and Validate",
				Keywords: "validation|validate input|validate requests|validate a request|validate the body|bindvalid|422",
				Action:   HTTPValidation,
				Check:    "Test malformed JSON (400), invalid fields (422 by default) and a valid write. Preserve existing response contracts. For PATCH, distinguish omitted fields from explicit null, zero and false.",
			},
			{
				Title:    "Responses",
				Path:     "applications/responses-errors",
				Heading:  "Response Helpers",
				Keywords: "response|responses|return json|no content|redirect",
				Action:   "Set headers with `ctx.SetHeader` before returning `ctx.JSON`, `ctx.NoContent` or `ctx.Redirect`.",
				Check:    "Assert status, headers and body together. Check Location for a redirect and an empty body for 204.",
			},
			{
				Title:    "Error Handling",
				Path:     "applications/error-handling",
				Heading:  "Unexpected Errors",
				Keywords: "error handling|handle errors|unexpected errors|404|500",
				Action:   "Map known domain errors with `errors.Is`. Return unexpected errors to the central handler.",
				Check:    "Verify a missing resource returns 404 and an internal failure returns 500 without exposing the underlying error.",
			},
		}},
		{"goforj-http-policies", "Scope middleware, sessions, cookies, CSRF protection and rate limits to the right routes.", []Topic{
			{
				Title:    "Middleware",
				Path:     "applications/middleware",
				Heading:  "Route Middleware",
				Keywords: "middleware|body limit|body size|request size",
				Action:   "Use `goforj.dev/web/middleware` on a route or scope a group with `api.With(...).Mount`.",
				Check:    "For example, pass `middleware.BodyLimit(\"16KB\")` to web.NewRoute. Check 413 for an oversized request and verify sibling routes stay unaffected.",
			},
			{
				Title:    "Session",
				Path:     "security/sessions-cookies",
				Heading:  "Read the Signed-In User",
				Keywords: "session|sessions|signed in user|current user",
				Action:   "In an auth-enabled App, mount `authService.RequireAuth` before reading `authapp.CurrentUser(ctx)` (legacy Projects use `auth.CurrentUser(ctx)`). Customize library options and select OAuth providers with `authProviders` in the App’s `wire/auth_options.go`. Authorize the operation separately.",
				Check:    "Check signed-out access returns 401 and a signed-in user cannot access another user's data.",
			},
			{
				Title:    "Cookies",
				Path:     "applications/cookies",
				Heading:  "Clear a Cookie",
				Keywords: "cookie|cookies",
				Action:   "Read preferences with `ctx.Cookie`, allowlist values and write with `ctx.SetCookie`.",
				Check:    "Test invalid values and clearing with the same Path and Domain and a negative MaxAge.",
			},
			{
				Title:    "CSRF Protection",
				Path:     "applications/csrf-protection",
				Heading:  "Add Protected Browser Routes",
				Keywords: "csrf|cross site request forgery",
				Action:   "Group the token GET and cookie-authenticated writes under the same `middleware.CSRFWithConfig` policy.",
				Check:    "Serve `ctx.Get(\"csrf\")` with Cache-Control set to no-store. Send the cookie and X-CSRF-Token together. Missing or mismatched tokens must return 403 before writes.",
			},
			{
				Title:    "Rate Limiting",
				Path:     "applications/rate-limiting",
				Heading:  "Limit the User Route",
				Keywords: "rate limiting|rate limit|rate limits|rate limiter|limit each client|limit per client|throttle|throttling|429",
				Action:   "Configure `middleware.RateLimiterWithConfig` once with a shared store and a trusted client key.",
				Check:    "For a token bucket, use `middleware.NewRateLimiterMemoryStoreWithConfig` with Rate and Burst. A strict rolling window needs different store semantics. For direct connections use the peer IP from RemoteAddr. Trust forwarding headers only behind a configured proxy. Exhaust one client's allowance and assert 429 without calling the handler. Verify a second client can still proceed.",
			},
		}},
		{"goforj-http-integrations", "Generate URLs, call external HTTP services and handle WebSocket connections.", []Topic{
			{
				Title:    "URL Generation",
				Path:     "applications/url-generation",
				Heading:  "Build a Relative Link",
				Keywords: "url generation|generate urls|build links|generate links|generate a url|absolute url|relative link|build a url|query string",
				Action:   "Escape each path ID with `url.PathEscape`, reject dot segments and use `url.Values.Encode()`. Build public links from APP_URL.",
				Check:    "Round-trip spaces, ampersands, plus signs and repeated query keys. A supplied Host header must not change the public origin.",
			},
			{
				Title:    "HTTP Client",
				Path:     "applications/http-clients",
				Heading:  "Client Shape",
				Keywords: "http client|http clients|httpclient|outbound http|external api|external service",
				Action:   "Wrap `goforj.dev/httpclient` in a typed client. Provide it through Wire, set a timeout and pass the caller's context.",
				Check:    "Set BaseURL on `httpclient.New()` and call methods such as `c.http.Get[Invoice](ctx, path)`. Use httptest to cover success, timeout and failure. Retry only safe operations.",
			},
			{
				Title:    "WebSockets",
				Path:     "applications/websockets",
				Heading:  "Add the Handler",
				Keywords: "websocket|websockets|web socket|web sockets",
				Action:   "Register `web.NewWebSocketRoute` and close the `web.WebSocketConn` when the handler exits.",
				Check:    "Test the upgrade through the mounted route, exchange a frame with ReadJSON and WriteJSON and check disconnect handling.",
			},
		}},
		{"goforj-request-telemetry", "Propagate context through structured logging and OpenTelemetry tracing.", []Topic{
			{
				Title:    "Logging",
				Path:     "operations/logging",
				Heading:  "Write a Request-Scoped Log",
				Keywords: "logging|log|logs|logger|structured logging",
				Action:   "Use the injected logger with `logger.WithContext(ctx).Info().Msg(...)`. Keep credentials and sensitive payloads out of logs.",
				Check:    "Capture a request log and check the operation and correlation fields without logging the request body.",
			},
			{
				Title:    "Tracing",
				Path:     "applications/tracing",
				Heading:  "Add a Span and a Contextual Log",
				Keywords: "tracing|trace|traces|span|spans|opentelemetry",
				Action:   "Start a span from the caller's context with `otel.Tracer(name).Start(ctx, operation)`. Defer span.End() and propagate the returned context.",
				Check:    "Use local capture to check the child span shares the request trace and contextual logs carry its identifiers.",
			},
		}},
		{"goforj-app-resources", "Use configured cache, storage, feature flags, search, mail and notification managers.", []Topic{
			{
				Title:    "Cache",
				Path:     "data/cache-patterns",
				Heading:  "Cache the Post List",
				Keywords: "cache|caching|cached|invalidate",
				Action:   "Inject the manager from `internal/resources/caches`. Use `Default().Remember(ctx, key, ttl, loader)` and invalidate after a successful write.",
				Check:    "Count loader calls across two reads. Delete the affected key after a write and confirm the next read loads fresh data.",
			},
			{
				Title:    "File Storage",
				Path:     "data/storage-patterns",
				Heading:  "Access Storage from Application Code",
				Keywords: "file storage|storage|disk|upload|download|uploads|downloads",
				Action:   "Inject the manager from `internal/resources/storages`. Use `Default().Put(ctx, key, contents)` with a server-owned key.",
				Check:    "Round-trip bytes on the local disk. Check authorization before downloads and test a missing key.",
			},
			{
				Title:    "Feature Flags",
				Path:     "applications/feature-flags",
				Heading:  "Read the Flag",
				Keywords: "feature flag|feature flags|feature toggle|rollout|rollouts",
				Action:   "Use the generated features manager's `Default().Enabled(ctx, key)`. Use a stable identity for targeted rollouts.",
				Check:    "Test enabled and disabled behavior and the fallback for a missing flag. Keep one decision consistent throughout the operation.",
			},
			{
				Title:    "Search",
				Path:     "applications/search",
				Heading:  "Provision and Query the Index",
				Keywords: "search|searchable|indexing",
				Action:   "Use `app.SearchDefinitions()` for provisioning and the generated index accessor, such as `manager.Posts()`, for queries.",
				Check:    "Provision the index, write a document and verify it becomes visible to the intended tenant only.",
			},
			{
				Title:    "Mail",
				Path:     "applications/mail",
				Heading:  "Send a Message",
				Keywords: "mail|email|mailer|emails",
				Action:   "Inject the mail manager. Start with `mailer := manager.Default()` and build the message with `mailer.Message()`. Put `To(email, name)`, `Subject(subject)`, `Text(body)` and `Send(ctx)` on separate lines.",
				Check:    "Check recipient, subject and body in local capture. Exercise delivery failure without contacting a real recipient.",
			},
			{
				Title:    "Notifications",
				Path:     "applications/notifications",
				Heading:  "Send a Local Alert",
				Keywords: "notification|notifications|notify|alert",
				Action:   "Send a `notification.Message` through the injected manager's `Default().Send(ctx, message)`. Choose fallback explicitly.",
				Check:    "Inspect local capture and test a failing sender. Verify fallback occurs only for the configured policy.",
			},
		}},
		{"goforj-work-dispatch", "Choose console commands, events, queues, jobs and task scheduling.", []Topic{
			{
				Title:    "Console Commands",
				Path:     "applications/commands",
				Heading:  "Bind Arguments and Flags",
				Keywords: "console commands|console command|command|commands|cli command|cli commands|make command|command line",
				Action:   "Run `forj make:command posts:add`. Bind cmd.Arg and cmd.Flag in Define and call the service in Run(ctx).",
				Check:    "Inspect command help, run valid input and verify invalid arguments fail before side effects.",
			},
			{
				Title:    "Jobs, Events, and Schedules",
				Path:     "async/events-vs-queues",
				Heading:  "Default Recommendation",
				Keywords: "jobs|job|background work|events versus queues|events vs queues|asynchronous work",
				Action:   "Publish facts as events, enqueue retryable work as jobs and use schedules to decide when to run.",
				Check:    "For scheduled work, enqueue an ID and verify a retry cannot duplicate the business effect.",
			},
			{
				Title:    "Events",
				Path:     "async/events",
				Heading:  "Publishing",
				Keywords: "event|events|subscriber|subscribers",
				Action:   "Run `forj make:event posts:saved`. Publish a typed event with `bus.Publish(ctx, event)` after the write succeeds.",
				Check:    "Observe the subscriber receiving the expected ID. A failed write must publish nothing.",
			},
			{
				Title:    "Queues",
				Path:     "async/queues",
				Heading:  "Generate a Named Queue",
				Keywords: "queue|queues|enqueue|worker|workers|queued job",
				Action:   "Use `forj make:queue posts --workers 2` and `forj make:job posts:count-words --queue posts` for a new named queue and job.",
				Check:    "Dispatch with the generated Enqueue helper. Run `forj worker --queue posts` and check the durable result.",
			},
			{
				Title:    "Task Scheduling",
				Path:     "async/scheduler",
				Heading:  "Generate a Schedule",
				Keywords: "task scheduling|schedule|scheduler|schedules|cron|recurring",
				Action:   "Use `forj make:schedule posts:audit --every 5s`. Inspect wire/inject_schedules_app.go. " + ScheduleDesign,
				Check:    "Run the scheduler locally and observe the expected operation on successive ticks.",
			},
		}},
	}
}

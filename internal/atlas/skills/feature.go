package skills

const featureRollouts = `
# GoForj Feature Rollouts

Use goforj.dev/feature for stable targeted rollouts, typed decisions, or file-backed flags that can refresh while the App is running. Plain configuration is sufficient for a setting that applies to everyone and changes at deployment time. Authorize the tenant separately from the rollout.

For a supported CLI, check the component selection for the owning App in .goforj.yml. When adding feature, enable it there and run forj render from the Project root to install the App's Wire providers. For a named evaluator, declare its FEATURE_<NAME>_* settings in .env or the App overlay and run forj generate --feature to update the typed accessors. The generated internal/resources/features/README.md covers file setup, startup, refresh, and cleanup. On older framework versions, inspect the Project's selected API with 'go doc goforj.dev/feature' before composing a provider.

Register the service constructor in the owning App's inject_services_app.go. Wire supplies *features.Manager. Select Default() or the named evaluator once in the constructor and retain the resulting *feature.Features. The App owns the sources and refresh workers. For a routine boolean check, bind a stable identity with flags.For(feature.Target{Key: tenantID}).Enabled(ctx, key). Enabled defaults to false. Evaluate accepts a caller-selected fallback and returns decision metadata.

With Feature v0.3.0 or later, use feature.NewMemory with fixed definitions in unit tests. Use feature.Default(false).When("role", "editor", true) for an exact string match. Keep the generated manager for live refresh.

In a generated HTTP test App with SetFlags, call 'a.SetFlags(map[string]feature.Flag{"sale": feature.Default(true)})' before making the request. Pass the evaluator name as the second argument for a named resource. Each call replaces all flags on that evaluator. Use 'app.NewWithClock(t, clock)' and advance the clock across the start and end of a scheduled rule.

When related decisions require one configuration revision and evaluation time, capture flags.Snapshot() once, handle its error, then bind the target on that snapshot. Ordinary For scopes can observe newer configurations on successive evaluations. Test that a request keeps its decisions across a refresh while a new request can see the update. Use the complete snapshot example in the generated README.
`

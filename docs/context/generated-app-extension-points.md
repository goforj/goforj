# Generated App Extension Points

This document explains where users and agents should add custom app behavior in rendered apps.

## Lifecycle Hooks

Primary extension point:

- `app/lifecycle.go`

Use this when adding:

- startup hooks
- shutdown hooks
- custom app runtime wiring

## Routes

Use the app’s route registration surfaces and generated controller wiring.

If a route registration pattern should change for all apps, fix the template/framework source rather than only the rendered app.

## Commands

Custom commands belong in the generated command surfaces, not ad hoc shell wrappers around the app.

If the command shape itself should exist for all apps, fix the template source.

## Schedules

Primary schedule extension point:

- `app/schedules.go`

Rules:

- keep the registry declarative and app-owned
- give schedules stable explicit names
- prefer direct calls into owning domain types instead of thin scheduler-owned wrapper methods

Good pattern:

- `s.Every(30).Seconds().Name("monitor:poll").Do(s.InspectTask("monitor:poll", r.monitorCheckJob.RunScheduledPoll))`

Avoid:

- accumulating many `runX` helper methods on `Scheduler`
- important anonymous callbacks that produce poor operator/debug visibility

## Lighthouse / Operator Glue

Lighthouse integration files are legitimate extension points when the concern is operator-facing rather than runtime-generic.

For scheduler specifically:

- `internal/schedules/lighthouse.go` is the right place for:
  - Lighthouse command registration
  - schedule DTO shaping for the UI
  - editor-oriented metadata such as explicit editor symbols

Do not force those operator concerns into generic runtime files just to reduce file count.

## Storage

Generated apps now have a richer storage surface than just a single default disk.

Important rules:

- default disk is required
- named disks are optional and may degrade independently
- Lighthouse storage behavior depends on the generated storage manager and discovery wiring

If a storage capability should exist across apps, the fix usually belongs in one of:

- `internal/generate/storages.go`
- `templates/internal/runtime/discovery.go.tmpl`
- the framework console in `lighthouse/` and its resource bindings in `templates/internal/http/lighthouse.go.tmpl` or `templates/internal/jobs/lighthouse.go.tmpl`

Do not patch only the rendered app if the intent is to change how disks are discovered, labeled, degraded, or surfaced in Lighthouse for all apps.

Common generated files worth inspecting during storage issues:

- `internal/resources/storages/manager_gen.go`
- `internal/runtime/discovery.go`

## Environment Policy

Project-specific env values live in the rendered app.

Framework-wide env conventions belong in GoForj templates and runtime code.

The generated environment contract has distinct ownership boundaries:

- `.env` is private local state
- `.env.example` is a safe committed inventory
- `.env.testing` is a safe committed test profile

Generation synchronizes the committed contracts from local state while blanking secret-like framework values and every newly discovered application value. A developer must explicitly place a safe application default in `.env.example` before generation propagates it to `.env.testing`; existing committed application values remain authoritative. Extensions should not create a competing `.env.test` convention. Use process environment variables for CI-only or live integration credentials because they override `goforj/env` file values, and run a repository secret scanner in addition to reviewing contract diffs.

Recent practical lesson:

- `.env` changes during `forj dev` are a supervisor/watcher concern, not just an app runtime concern
- if the bug is about stale env in build/run watchers, the fix belongs in `forj dev`, not in the generated app

## User Code vs Framework Code

A good rule:

- app-specific business behavior belongs in the rendered app
- framework/runtime shape belongs in GoForj source

If rerender should preserve the behavior, the real fix likely belongs in GoForj.

Applied to recent scheduler work:

- scheduler admin/introspection primitives belong in `scheduler/v2` when they are UI-agnostic
- Lighthouse command wiring and UI payload shaping still belong in the generated app

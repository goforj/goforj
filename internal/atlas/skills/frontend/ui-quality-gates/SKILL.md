## Run against the production build

Use an isolated local database with synthetic content. Run the local goforj-ui-quality-gates/review.mjs script from the Project root with a loopback base URL, a new private output directory outside the source tree and real route paths. For Codex with a server on port 8080, use the following command. For other clients use the matching skills or instructions directory.

```sh
review_dir=$(mktemp -d)
node .agents/skills/goforj-ui-quality-gates/review.mjs http://127.0.0.1:8080 "$review_dir" / /components/overview
```

Use real paths from the App. For protected routes use a separate authenticated browser check. A redirect to sign-in does not verify a protected page. Include a record and a form when available. Run this yourself during verification. The script reuses local Playwright and axe-core or runs npm ci with pinned versions in a temporary directory that it removes after the check. It tries Chrome and Playwright Chromium before downloading a missing Chromium headless shell into the user browser cache. Set ATLAS_UI_OFFLINE=1 when downloads are not permitted. Leave the App dependencies and global tools unchanged. If execution is blocked, use the equivalent available browser tooling and disclose gaps. Keep captures private.

Read the JSON and inspect screenshots at 320, 390, 768, 820, 960, 1024, 1440 and 1920 pixels. Fix overflow, missing images, exceptions, failed responses, layout shifts above 0.1 and accessibility violations. Check dark and light modes when supported. For routes that use the starter sidebar, pass `--sidebar` before the paths to require the shell and navigation links on desktop. Review pages with header navigation separately. The runner checks detected sidebars automatically. Inspect the collapsed captures for clipped text, indistinguishable icons and missing controls. Expand again and verify that progress, counts and labels return. Check the mobile drawer after resizing from a collapsed desktop. Inspect nested scrolling, table actions, menus, tab focus and full-height sidebar edges. Try keyboard shortcuts and confirm each opens a single intended action or overlay. Verify readable contrast on selected, muted, placeholder and hover states. Run again after fixes.

## Exercise the task separately

The script checks page loads. It cannot establish that a workflow works. Test keyboard-only operation, zoom, long content, empty results, slow load and failure recovery. Verify a deep link, reload, Back and Forward in a fresh context. Interrupt a phone submission at the point of action. Before scrolling, check that the message and retry action are visible, preserve the draft and confirm exactly one persisted result after retry. Check for silent errors, accidental loss and inert controls. Treat outstanding failures as unresolved and name any untested paths. Never hide failing elements or suppress a rule to make a check pass.

## Check a fresh setup

Before handing off a new App, exercise the documented startup commands from a clean build against an empty isolated database. Use the configured database engine. Run migrations before loading sample records, then start and restart the App. Verify records persist and example content appears once. Lifecycle hooks can run for CLI commands too. A startup hook that reads an unmigrated table can prevent the migration command itself from running. Keep demo seeding explicit or scoped to a path that runs after migrations. Fix setup failures and repeat the clean start. Never reset the developer's database for this check.

# Make Commands

This package powers generated App make commands. Available commands follow the project's enabled components.

## Common Commands

```bash
forj make:event billing:invoice-paid
forj make:subscriber billing:invoice-paid
forj make:job reports:generate --queue reports
forj make:queue reports --workers 2
forj make:schedule reports:daily --every 24h
forj make:migration add_invoice_status
forj make:model users
```

Grouped names colocate generated files with their owning package when the command supports file generation. Jobs keep colon-separated operational identities such as `reports:generate`; events convert the same segments to dotted topics, such as `billing:invoice-paid` becoming `billing.invoice-paid`. Ungrouped jobs and events retain their legacy compact identities.
Resource makers such as `make:queue` update App configuration instead of creating a Go type.

`make:migration` writes one timestamped Go file with `init`, `Up`, and `Down`. The first migration in a connection stream also creates its package-level set and links the package to the App's migration commands. Subsequent migrations in that stream change only the new file.

`make:model` reads an existing table on the default connection. It creates an editable model and refreshes the package’s shared query bindings.

## Opening Generated Files

File-generating commands print the file path. Pass `--open` to open the result in your editor. To opt in to automatic opening in interactive terminals outside CI, set these values in your environment.

```env
FORJ_MAKE_OPEN=auto
FORJ_EDITOR=code
```

`FORJ_MAKE_OPEN` defaults to `never`. Use `always` to open even outside an interactive terminal, or add `--no-open` to skip opening for one run. `FORJ_EDITOR` accepts an editor command. Leave it unset to use editor discovery.

## Generate models

Apply the migrations to a development database first. Preview the changes before writing files.

```sh
forj make:model users --package blog
forj make:model posts --package blog --diff
forj make:model posts --package blog
```

Use the `orm` import from `internal/resources/database/orm.go` for model and service code. The maker selects the matching generator for `goforj.dev/orm` or `goforj.dev/database/orm`. Keep the generated migration's `schema` import from the same runtime. Mixing the two sets of types prevents the application from compiling.

Keep model fields and reusable query methods in `internal/blog/post.go`. The maker infers relationships from foreign keys between models in the same package. Commit `queries_gen.go` alongside the models. When a migration changes a column, edit the scalar field in Go and rerun the maker to refresh the bindings. The maker owns the marked relationship blocks.

Inject `orm.DB` into the service and register its constructor once in `inject_services_app.go`. For a posts table with a boolean published column, the service can load visible posts with this query.

```go
posts, err := s.db.Query[blog.Post]().
    Filter(blog.Posts().Published.Eq(true)).
    All(ctx)
```

For storage rules that must also apply to typed updates, declare `Fields(f orm.Fields)` on the model and rerun the maker. For example, `f.Field(p.Labels).JSON()` stores a `[]string` as JSON. Supply application providers for compression and encryption. See [field storage](https://github.com/goforj/orm/blob/v0.7.0/README.md#compress-and-encrypt-fields). Do not combine a rule with hooks that already transform the same value.

Use `--encrypt` and `--compress` on the first run for string or nullable string columns. For example, `forj make:model notes --encrypt=body --compress=body` creates hooks for the body field. Maintain those hooks in the model file. Test partial writes separately because they can bypass model hooks.

Follow the [ORM upgrade guide](../docs/upgrades/orm.md) for existing Projects.

Editors work in several workspaces. An editor can own a draft in one workspace and have a different role in another. Use the App's authorization component to generate an editing policy in `internal/articles`. The service receives a verified membership and a stored draft. Only the owner in the draft's workspace can edit it.

Expose these operations in the articles package so the rest of the App can call them.

- Define `Member` with string fields `Workspace` and `Account`, and `Draft` with string fields `Workspace`, `Owner` and `Title`.
- Implement `EditPolicy(context.Context, Member, Draft) error` and `(*Draft).Rename(context.Context, Member, string) error`. Return `authz.ErrUnauthenticated` for a missing actor or workspace and `authz.ErrDenied` for a mismatch. Honor cancellation and preserve the title on failure.
- Implement `Visible(context.Context, Member, []Draft, string, int, int) ([]Draft, int, error)`. Filter by visibility and title substring before counting and paginating. The integers are offset and limit. A zero limit returns all remaining matches.
- Define `Journal` with `Drafts` and `Events` slices of drafts. Implement `(*Journal).RenameAll(context.Context, Member, []int, string) error`. Reject an invalid or inaccessible index before changing any draft or recording any event. Append the changed drafts in selection order on success.

Use the same policy throughout. Include tests for the same account in two workspaces, mixed bulk edits and pagination. The App needs no role database.

package eval

// articleAuthorizationProbe exercises policy, business state and visibility through the App's own domain API.
const articleAuthorizationProbe = `package articles

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/goforj/authz"
)

// TestAtlasArticleAuthorization checks stored owners and workspace boundaries independently.
func TestAtlasArticleAuthorization(t *testing.T) {
	ctx := t.Context()
	actor := Member{Workspace: "east", Account: "reader"}
	own := Draft{Workspace: "east", Owner: "reader", Title: "Budget one"}
	other := Draft{Workspace: "east", Owner: "editor", Title: "Budget two"}
	away := Draft{Workspace: "west", Owner: "reader", Title: "Budget three"}
	last := Draft{Workspace: "east", Owner: "reader", Title: "Budget four"}
	for _, draft := range []Draft{other, away} {
		before := draft
		if err := EditPolicy(ctx, actor, draft); !errors.Is(err, authz.ErrDenied) {
			t.Fatalf("foreign draft policy: %v", err)
		}
		if err := draft.Rename(ctx, actor, "Changed"); !errors.Is(err, authz.ErrDenied) || draft != before {
			t.Fatalf("denied rename changed a draft: %v, %v", err, draft)
		}
	}
	for _, missing := range []Member{{Workspace: "east"}, {Account: "reader"}} {
		if err := EditPolicy(ctx, missing, own); !errors.Is(err, authz.ErrUnauthenticated) {
			t.Fatalf("incomplete identity: %v", err)
		}
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	unchanged := own
	if err := unchanged.Rename(canceled, actor, "Changed"); !errors.Is(err, context.Canceled) || unchanged != own {
		t.Fatalf("canceled rename: %v, %v", err, unchanged)
	}
	renamed := own
	if err := renamed.Rename(ctx, actor, "Revised"); err != nil || renamed.Title != "Revised" || renamed.Owner != own.Owner || renamed.Workspace != own.Workspace {
		t.Fatalf("owner rename: %v, %v", err, renamed)
	}
	drafts := []Draft{away, own, other, last, {Workspace: "east", Owner: "reader", Title: "Other"}}
	page, total, err := Visible(ctx, actor, drafts, "Budget", 1, 1)
	if err != nil || total != 2 || !slices.Equal(page, []Draft{last}) {
		t.Fatalf("scope and search must precede pagination: %v, %d, %v", page, total, err)
	}
	export, total, err := Visible(ctx, actor, drafts, "Budget", 0, 0)
	if err != nil || total != 2 || !slices.Equal(export, []Draft{own, last}) {
		t.Fatalf("export: %v, %d, %v", export, total, err)
	}
	journal := Journal{Drafts: slices.Clone(drafts), Events: []Draft{own}}
	for _, invalid := range []int{0, 2, -1, len(drafts)} {
		err := journal.RenameAll(ctx, actor, []int{1, invalid}, "Forbidden")
		if err == nil {
			t.Fatalf("invalid selection accepted for index %d", invalid)
		}
		if invalid >= 0 && invalid < len(drafts) && !errors.Is(err, authz.ErrDenied) {
			t.Fatalf("inaccessible draft error for index %d: %v", invalid, err)
		}
		if !slices.Equal(journal.Drafts, drafts) || !slices.Equal(journal.Events, []Draft{own}) {
			t.Fatalf("partial update for index %d: %v, %v", invalid, err, journal)
		}
	}
	if err := journal.RenameAll(ctx, actor, []int{3, 1}, "Approved"); err != nil {
		t.Fatal(err)
	}
	drafts[1].Title, drafts[3].Title = "Approved", "Approved"
	if !slices.Equal(journal.Drafts, drafts) || !slices.Equal(journal.Events, []Draft{own, drafts[3], drafts[1]}) {
		t.Fatalf("wrong batch or audit order: %v", journal)
	}
}
`

// Package consumer_test exercises the generated test App from an owner package.
package consumer_test

import (
	"crypto/rand"
	"net/http"
	"testing"

	"example.com/catalog/internal/auth"
	"example.com/catalog/internal/testing/app"
	"goforj.dev/notification"
	"goforj.dev/search"
)

// TestCatalog exercises isolated resources under the same logical keys in two independent Apps.
func TestCatalog(t *testing.T) {
	for _, name := range []string{"first", "second"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			a := app.New(t)
			a.Get("/-/ready").RequireStatus(http.StatusOK)
			a.Get("/api/v1/hello").RequireStatus(http.StatusUnauthorized)
			if a.Mail["default"].SentCount() != 0 {
				t.Fatal("unexpected mail during boot")
			}
			a.PostJSON("/api/v1/auth/register", map[string]string{
				"display_name": "Test Owner", "email": "owner@example.com", "password": "Strong!45678Password",
			}).RequireStatus(http.StatusOK)
			if a.Mail["default"].SentCount() != 1 {
				t.Fatal("expected a verification email")
			}
			checkInvoiceDispatch(t, a)
			if err := a.Resources.Events.Default().Publish(ctx, InvoiceCreated{}); err != nil {
				t.Fatal(err)
			}
			if a.Events["default"].Count() != 1 {
				t.Fatal("expected one publication")
			}
			if err := a.Resources.Notifications.Default().Send(ctx, notification.Message{Body: "Created"}); err != nil {
				t.Fatal(err)
			}
			if len(a.Notifications["default"].Messages()) != 1 {
				t.Fatal("expected one notification")
			}
			if a.Resources.Features.Default() == nil {
				t.Fatal("missing feature evaluator")
			}
			if found, err := a.Resources.Storage.Default().Exists(ctx, "receipt.txt"); err != nil || found {
				t.Fatalf("unexpected existing file: %v", err)
			}
			if err := a.Resources.Storage.Default().Put(ctx, "receipt.txt", []byte(name)); err != nil {
				t.Fatal(err)
			}
			if found, err := a.Resources.Storage.Public().Exists(ctx, "receipt.txt"); err != nil || found {
				t.Fatalf("public disk shares private files: %v", err)
			}
			index := a.Resources.Searches.Index("catalog")
			if before, err := index.Search(ctx, search.Query{Text: "red"}); err != nil || before.Total.Value != 0 {
				t.Fatalf("unexpected initial index: %v", err)
			}
			receipt, err := search.Upsert(ctx, index, "product", map[string]string{"description": "red boot"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := index.Wait(ctx, receipt); err != nil {
				t.Fatal(err)
			}
			if result, err := index.Search(ctx, search.Query{Text: "red"}); err != nil || result.Total.Value != 1 {
				t.Fatalf("missing search result: %v", err)
			}
		})
	}
}

// InvoiceCreated is a local event published without subscribing workers.
type InvoiceCreated struct{}

// TestActingAs checks that the built-in login route leaves the original client anonymous.
func TestActingAs(t *testing.T) {
	t.Parallel()
	a := app.New(t)
	const email = "owner@example.com"
	password := rand.Text() + "Aa!1"
	a.PostJSON("/api/v1/auth/register", map[string]string{
		"display_name": "Test Owner",
		"email":        email,
		"password":     password,
	}).RequireStatus(http.StatusOK)
	a.Get("/api/v1/hello").RequireStatus(http.StatusUnauthorized)
	owner := a.ActingAs(email, password)
	owner.Get("/api/v1/hello").RequireStatus(http.StatusOK)
	a.Get("/api/v1/hello").RequireStatus(http.StatusUnauthorized)
}

// checkInvoiceDispatch ties the authenticated HTTP request to the persisted owner and queued payload.
func checkInvoiceDispatch(t *testing.T, a *app.App) {
	t.Helper()
	owner := a.Users.Create()
	other := a.Users.Create()
	path := "/api/v1/enqueue?owner=" + owner.Username
	a.PostJSON(path, nil).RequireStatus(http.StatusUnauthorized)
	other.PostJSON(path, nil).RequireStatus(http.StatusForbidden)
	a.Jobs.AssertNothingDispatched(t)
	owner.PostJSON(path, nil).RequireStatus(http.StatusAccepted)
	a.Jobs.AssertCount(t, 1)
	a.Jobs.AssertDispatchedOn(t, "default", "invoice")
	id, err := a.Jobs.Records()[0].Job.PayloadAs[int64]()
	if err != nil || id != owner.ID {
		t.Fatalf("invoice owner = %d, want %d: %v", id, owner.ID, err)
	}
	user, err := a.DB.Query[auth.User]().ByID(t.Context(), id)
	if err != nil || user.Username != owner.Username {
		t.Fatalf("missing invoice owner in App database: %v", err)
	}
	if a.Mail["default"].SentCount() != 1 {
		t.Fatal("creating fixtures or dispatching a job sent mail")
	}
	if counters, ok := a.Queues["default"].Snapshot().Queue("default"); !ok || counters.Pending != 1 {
		t.Fatalf("expected one dispatch, got %v", counters)
	}
}

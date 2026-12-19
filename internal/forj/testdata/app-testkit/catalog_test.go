// Package consumer_test exercises the generated test App from an owner package.
package consumer_test

import (
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	"example.com/catalog/internal/auth"
	"example.com/catalog/internal/billing"
	"example.com/catalog/internal/jobs"
	"example.com/catalog/internal/testing/app"
	"goforj.dev/feature"
	"goforj.dev/mail"
	"goforj.dev/notification"
	"goforj.dev/search"
)

// TestCatalog exercises isolated resources under the same logical keys in two independent Apps.
func TestCatalog(t *testing.T) {
	for _, name := range []string{"first", "second"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			clock := &businessClock{at: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
			a := app.NewWithClock(t, clock)
			clock.at = clock.at.Add(time.Hour)
			a.Get("/-/ready").RequireStatus(http.StatusOK)
			a.Get("/api/v1/hello").RequireStatus(http.StatusUnauthorized)
			a.Outbox().RequireCount(0)
			a.PostJSON("/api/v1/auth/register", map[string]string{
				"display_name": "Test Owner", "email": "owner@example.com", "password": "Strong!45678Password",
			}).RequireStatus(http.StatusOK)
			a.Outbox().RequireCount(1).RequireSentTo("owner@example.com")
			checkInvoiceDispatch(t, a, clock.Now())
			checkScheduledFlags(t, a, clock)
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
func checkInvoiceDispatch(t *testing.T, a *app.App, now time.Time) {
	t.Helper()
	outbox := a.Mail["default"]
	outbox.Reset()
	owner := a.Users.Create()
	if !owner.CreatedAt.Equal(now) || !owner.UpdatedAt.Equal(now) ||
		owner.EmailVerifiedAt == nil || !owner.EmailVerifiedAt.Equal(now) {
		t.Fatal("test account timestamps must use the current App clock")
	}
	other := a.Users.Create()
	pool, _, err := a.Resources.DB.DefaultSQL()
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	if _, err := pool.ExecContext(ctx, "CREATE TABLE invoice_requests (owner_id INTEGER PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.ExecContext(ctx, "INSERT INTO invoice_requests VALUES (?)", other.ID); err != nil {
		t.Fatal(err)
	}
	checkRows := func(want int) {
		t.Helper()
		var total, owned, retained int
		err := pool.QueryRowContext(ctx,
			"SELECT COUNT(*), SUM(owner_id = ?), SUM(owner_id = ?) FROM invoice_requests",
			owner.ID, other.ID,
		).Scan(&total, &owned, &retained)
		if err != nil || total != want || owned != want-1 || retained != 1 {
			t.Fatalf("requests = %d, owner = %d, unrelated = %d, want %d, %d, 1: %v",
				total, owned, retained, want, want-1, err)
		}
	}
	path := "/api/v1/enqueue?owner=" + owner.Username
	a.PostJSON(path, nil).RequireStatus(http.StatusUnauthorized)
	other.PostJSON(path, nil).RequireStatus(http.StatusForbidden)
	a.Jobs.AssertNothingDispatched(t)
	a.Disk().RequireMissing("receipt.txt")
	a.Notifier().RequireCount(0)
	a.Jobs.FailNext(errors.New("queue unavailable"))
	owner.PostJSON(path, nil).RequireStatus(http.StatusServiceUnavailable)
	checkRows(1)
	a.Jobs.AssertNothingDispatched(t)
	a.Outbox().RequireCount(0)
	a.Notifier().RequireCount(0)
	a.Disk().RequireMissing("receipt.txt")
	if a.Events["default"].Count() != 0 {
		t.Fatal("failed request published an event")
	}

	owner.PostJSON(path, nil).RequireStatus(http.StatusAccepted)
	checkRows(2)
	records := a.Events["default"].Records()
	if len(records) != 1 || records[0].Event != (billing.InvoiceQueued{OwnerID: owner.ID}) {
		t.Fatal("missing committed invoice event")
	}
	a.Jobs.AssertCount(t, 1)
	a.Jobs.AssertDispatchedOn(t, "default", "invoice")
	a.Outbox().RequireCount(0)
	id := a.Jobs.RequirePayload(t, jobs.InvoiceJob)
	if id != owner.ID {
		t.Fatalf("invoice owner = %d, want %d", id, owner.ID)
	}
	offline := errors.New("offline")
	outbox.SetError(offline)
	if err := a.Jobs.Run(t.Context(), 0); !errors.Is(err, offline) {
		t.Fatalf("invoice delivery = %v, want offline", err)
	}
	a.Outbox().RequireCount(0)
	outbox.SetError(nil)
	if err := a.Jobs.Run(t.Context(), 0); err != nil {
		t.Fatal(err)
	}
	a.Jobs.AssertCount(t, 1)
	outbox.RequireMessage(t, func(sent mail.Message) bool {
		return sent.Subject == fmt.Sprintf("Invoice for account %d", owner.ID) &&
			len(sent.To) == 1 && sent.To[0].Email == "owner@example.com"
	})
	user, err := a.DB.Query[auth.User]().ByID(t.Context(), id)
	if err != nil || user.Username != owner.Username {
		t.Fatalf("missing invoice owner in App database: %v", err)
	}
	if !user.CreatedAt.Equal(now) || user.EmailVerifiedAt == nil || !user.EmailVerifiedAt.Equal(now) {
		t.Fatal("persisted account timestamps differ from the App clock")
	}
	a.Outbox().RequireCount(1)
	a.Notifier().RequireCount(1).RequireRecorded(notification.Message{Body: "Created"})
	a.Disk().RequireExists("receipt.txt").
		RequireContent("receipt.txt", []byte("2026-01-01T01:00:00Z"))
	a.Disk("public").RequireMissing("receipt.txt")
	if counters, ok := a.Queues["default"].Snapshot().Queue("default"); !ok || counters.Pending != 1 {
		t.Fatalf("expected one dispatch, got %v", counters)
	}
}

// businessClock lets the fixture exercise injection with an older published framework module.
type businessClock struct{ at time.Time }

// Now returns the instant selected after App construction.
func (c *businessClock) Now() time.Time { return c.at }

// TestFailedSends distinguishes accepted mail from attempted notifications.
func TestFailedSends(t *testing.T) {
	t.Parallel()
	a := app.New(t)
	offline := errors.New("offline")
	a.Mail["default"].SetError(offline)
	message := mail.Message{
		From:    &mail.Recipient{Email: "billing@example.com"},
		To:      []mail.Recipient{{Email: "owner@example.com"}},
		Subject: "Invoice",
		Text:    "Created",
	}
	if err := a.Resources.Mail.Default().Send(t.Context(), message); !errors.Is(err, offline) {
		t.Fatalf("mail failure = %v", err)
	}
	a.Outbox("default").RequireCount(0)
	outbox := a.Mail["default"]
	outbox.SetError(nil)
	if err := a.Resources.Mail.Default().Send(t.Context(), message); err != nil {
		t.Fatal(err)
	}
	outbox.RequireMessage(t, func(sent mail.Message) bool {
		return sent.Subject == message.Subject && len(sent.To) == 1 && sent.To[0] == message.To[0]
	})

	a.Notifications["default"].RespondNext(offline)
	alert := notification.Message{Title: "Invoice", Body: "Created"}
	if err := a.Resources.Notifications.Default().Send(t.Context(), alert); !errors.Is(err, offline) {
		t.Fatalf("notification failure = %v", err)
	}
	a.Notifier("default").RequireCount(1).RequireRecorded(alert)
	if err := a.Resources.Notifications.Default().Send(t.Context(), alert); err != nil {
		t.Fatal(err)
	}
	a.Notifier().RequireCount(2)
	attempts := a.Notifications["default"].Attempts()
	if !errors.Is(attempts[0].Err, offline) || attempts[1].Err != nil {
		t.Fatal("unexpected notification retry history")
	}
}

// checkScheduledFlags exercises the same evaluator across both activation boundaries.
func checkScheduledFlags(t *testing.T, a *app.App, clock *businessClock) {
	t.Helper()
	start := clock.Now().Add(time.Hour)
	end := start.Add(time.Hour)
	flags := a.Resources.Features.Default()
	a.SetFlags(map[string]feature.Flag{"sale": feature.Default(true)}, "checkout")
	if !a.Resources.Features.Checkout().Enabled(t.Context(), "sale") || flags.Enabled(t.Context(), "sale") {
		t.Fatal("named evaluator must be independent of default")
	}
	a.SetFlags(map[string]feature.Flag{
		"sale": {
			Default: false,
			Rules:   []feature.Rule{{Start: &start, End: &end, Value: true}},
		},
	})
	if flags.Enabled(t.Context(), "sale") {
		t.Fatal("sale enabled before start")
	}
	clock.at = start
	if !flags.Enabled(t.Context(), "sale") {
		t.Fatal("sale disabled at start")
	}
	clock.at = end
	if flags.Enabled(t.Context(), "sale") {
		t.Fatal("sale enabled at end")
	}
	a.SetFlags(map[string]feature.Flag{"sale": feature.Default(true)}, "default")
	if !flags.Enabled(t.Context(), "sale") {
		t.Fatal("replacement did not reach existing evaluator")
	}
	a.SetFlags(map[string]feature.Flag{})
	if flags.Enabled(t.Context(), "sale") {
		t.Fatal("cleared flag still enabled")
	}
	if !a.Resources.Features.Checkout().Enabled(t.Context(), "sale") {
		t.Fatal("clearing default changed checkout")
	}
}

// TestResendHandoff distinguishes an attempted publish from an accepted job.
func TestResendHandoff(t *testing.T) {
	t.Parallel()
	a := app.New(t)
	ctx := t.Context()
	event := billing.ResendRequested{OwnerID: 42}
	bus := a.Resources.Events.Default()
	offline := errors.New("offline")
	a.Jobs.FailNext(offline)
	if err := bus.Publish(ctx, event); !errors.Is(err, offline) {
		t.Fatalf("subscriber returned %v, want queue failure", err)
	}
	if a.Events["default"].Count() != 1 {
		t.Fatal("failed publication was not recorded")
	}
	a.Jobs.AssertNothingDispatched(t)
	a.Outbox().RequireCount(0)
	if err := bus.Publish(ctx, event); err != nil {
		t.Fatal(err)
	}
	a.Jobs.AssertCount(t, 1)
	if id := a.Jobs.RequirePayload(t, jobs.InvoiceJob); id != event.OwnerID {
		t.Fatalf("queued owner = %d, want %d", id, event.OwnerID)
	}
	a.Outbox().RequireCount(0)
	if err := a.Jobs.Run(ctx, 0); err != nil {
		t.Fatal(err)
	}
	a.Outbox().RequireCount(1).RequireSentTo("owner@example.com")
}

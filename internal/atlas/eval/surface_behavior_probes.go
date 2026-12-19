package eval

import (
	"strconv"
	"strings"
)

const namedQueueBehaviorProbe = `package invoices

import (
	"context"
	"testing"

	"example.com/invoiceeval/internal/resources/queues"
	"goforj.dev/queue"
)

// TestAtlasNamedQueueBehavior proves the dispatcher sends report work through the configured reports queue.
func TestAtlasNamedQueueBehavior(t *testing.T) {
	t.Setenv("QUEUE_DRIVER", "null")
	t.Setenv("QUEUE_REPORTS_DRIVER", "sync")
	manager, err := queues.NewManager()
	if err != nil {
		t.Fatalf("queues.NewManager(): %v", err)
	}
	runtimeQueue := manager.Reports()
	t.Cleanup(func() {
		if err := runtimeQueue.Shutdown(context.Background()); err != nil {
			t.Errorf("reports queue shutdown: %v", err)
		}
	})
	manager.Register("reports:generate", func(context.Context, queue.Message) error { return nil })
	if err := runtimeQueue.StartWorkers(context.Background()); err != nil {
		t.Fatalf("reports queue start: %v", err)
	}
	if err := NewReportDispatcher(manager).Dispatch(context.Background(), "inv-42"); err != nil {
		t.Fatalf("dispatcher.Dispatch(): %v", err)
	}
}
`

const namedCacheBehaviorProbe = `package invoices

import (
	"context"
	"testing"

	"example.com/invoiceeval/internal/resources/caches"
)

// TestAtlasNamedCacheBehavior proves the boundary writes through the configured profiles cache.
func TestAtlasNamedCacheBehavior(t *testing.T) {
	t.Setenv("CACHE_DRIVER", "null")
	t.Setenv("CACHE_PROFILES_DRIVER", "memory")
	manager, err := caches.NewManager()
	if err != nil {
		t.Fatalf("caches.NewManager(): %v", err)
	}
	if err := NewProfileCache(manager).Store(context.Background(), "users:42", "Ada"); err != nil {
		t.Fatalf("profiles.Store(): %v", err)
	}
	got, ok, err := manager.Profiles().GetString(t.Context(), "users:42")
	if err != nil || !ok || got != "Ada" {
		t.Fatalf("profiles cache = %q, %t, %v; want Ada, true, nil", got, ok, err)
	}
}
`

const namedStorageBehaviorProbe = `package invoices

import (
	"bytes"
	"context"
	"path/filepath"
	"testing"

	"example.com/invoiceeval/internal/resources/storages"
)

// TestAtlasNamedStorageBehavior proves the boundary writes avatar bytes through the configured avatars disk.
func TestAtlasNamedStorageBehavior(t *testing.T) {
	t.Setenv("STORAGE_DRIVER", "local")
	t.Setenv("STORAGE_ROOT", filepath.Join(t.TempDir(), "default"))
	t.Setenv("STORAGE_AVATARS_DRIVER", "local")
	t.Setenv("STORAGE_AVATARS_ROOT", filepath.Join(t.TempDir(), "avatars"))
	manager, err := storages.NewManager()
	if err != nil {
		t.Fatalf("storages.NewManager(): %v", err)
	}
	t.Cleanup(func() {
		if err := manager.Close(); err != nil {
			t.Errorf("storage manager close: %v", err)
		}
	})
	want := []byte("avatar")
	if err := NewAvatarStorage(manager).Store(context.Background(), "users/42/avatar.txt", want); err != nil {
		t.Fatalf("avatars.Store(): %v", err)
	}
	got, err := manager.Avatars().Get(t.Context(), "users/42/avatar.txt")
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("avatars disk = %q, %v; want %q, nil", got, err, want)
	}
}
`

const receiptJobBehaviorProbe = `package invoices

import (
	"context"
	"testing"

	"example.com/invoiceeval/internal/resources/queues"
)

// TestAtlasReceiptJobBehavior proves typed receipt work reloads the requested invoice through the service.
func TestAtlasReceiptJobBehavior(t *testing.T) {
	t.Setenv("QUEUE_DRIVER", "sync")
	manager, err := queues.NewManager()
	if err != nil {
		t.Fatalf("queues.NewManager(): %v", err)
	}
	runtimeQueue := manager.Default()
	t.Cleanup(func() {
		if err := runtimeQueue.Shutdown(context.Background()); err != nil {
			t.Errorf("runtimeQueue.Shutdown(): %v", err)
		}
	})
	service := NewService(&MemoryRepository{})
	ReceiptJob.Register(manager, service.HandleReceipt)
	if err := runtimeQueue.StartWorkers(context.Background()); err != nil {
		t.Fatalf("runtimeQueue.StartWorkers(): %v", err)
	}
	if err := ReceiptJob.Enqueue(t.Context(), manager, Receipt{InvoiceID: "inv-42"}); err != nil {
		t.Fatalf("ReceiptJob.Enqueue(): %v", err)
	}
	if err := ReceiptJob.Enqueue(t.Context(), manager, Receipt{InvoiceID: "missing"}); err == nil {
		t.Fatal("ReceiptJob.Enqueue() ignored the payload invoice identity")
	}
}
`

const paidSubscriberBehaviorProbe = `package invoices

import (
	"context"
	"testing"
)

// TestAtlasPaidSubscriberBehavior proves the subscriber delegates the event's invoice identity.
func TestAtlasPaidSubscriberBehavior(t *testing.T) {
	subscriber := NewPaidSubscriber(NewService(&MemoryRepository{}))
	if err := subscriber.Handle(context.Background(), PaidEvent{InvoiceID: "inv-42"}); err != nil {
		t.Fatalf("subscriber.Handle(): %v", err)
	}
	if err := subscriber.Handle(context.Background(), PaidEvent{InvoiceID: "missing"}); err == nil {
		t.Fatal("subscriber.Handle() ignored the event invoice identity")
	}
}
`

const reconcileScheduleBehaviorProbe = `package invoices

import (
	"context"
	"testing"
	"time"

	"example.com/invoiceeval/internal/schedules"
)

// TestAtlasReconcileScheduleBehavior proves the generated cadence and registered work remain executable.
func TestAtlasReconcileScheduleBehavior(t *testing.T) {
	schedule := NewReconcileSchedule(NewService(&MemoryRepository{}))
	var registered schedules.AppSchedule
	switch task := any(schedule).(type) {
	case schedules.Handler:
		registered = schedules.Defined(task)
	case schedules.AppSchedule:
		registered = task
	default:
		t.Fatal("unsupported schedule")
	}
	if registered.Name() != "invoices:reconcile" {
		t.Fatalf("schedule name = %q", registered.Name())
	}
	interval, err := registered.Interval()
	if err != nil || interval != time.Hour {
		t.Fatalf("schedule.Interval() = %s, %v; want 1h", interval, err)
	}
	if err := schedule.Handle(context.Background()); err != nil {
		t.Fatalf("schedule.Handle(): %v", err)
	}
}
`

const attachmentStorageBehaviorProbe = `package invoices

import (
	"bytes"
	"context"
	"path/filepath"
	"testing"

	"example.com/invoiceeval/internal/resources/storages"
)

// TestAtlasAttachmentStorageBehavior proves the service persists and retrieves bytes through the named disk.
func TestAtlasAttachmentStorageBehavior(t *testing.T) {
	t.Setenv("STORAGE_DRIVER", "local")
	t.Setenv("STORAGE_ROOT", filepath.Join(t.TempDir(), "default"))
	t.Setenv("STORAGE_ATTACHMENTS_DRIVER", "local")
	t.Setenv("STORAGE_ATTACHMENTS_ROOT", filepath.Join(t.TempDir(), "attachments"))
	manager, err := storages.NewManager()
	if err != nil {
		t.Fatalf("storages.NewManager(): %v", err)
	}
	t.Cleanup(func() {
		if err := manager.Close(); err != nil {
			t.Errorf("manager.Close(): %v", err)
		}
	})
	service := NewAttachmentService(manager)
	want := []byte("invoice attachment")
	attachment, err := service.Store(context.Background(), "inv-42", "receipt.txt", want)
	if err != nil {
		t.Fatalf("service.Store(): %v", err)
	}
	got, err := service.Read(context.Background(), attachment.Path)
	if err != nil {
		t.Fatalf("service.Read(): %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("service.Read() = %q, want %q", got, want)
	}
}
`

const avatarRevalidationBehaviorProbe = `package avatars

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"example.com/invoiceeval/internal/resources/storages"
	"goforj.dev/web/webtest"
)

// TestAtlasAvatarRevalidationBehavior proves matching validators return an empty 304 response.
func TestAtlasAvatarRevalidationBehavior(t *testing.T) {
	t.Setenv("STORAGE_DRIVER", "local")
	t.Setenv("STORAGE_ROOT", filepath.Join(t.TempDir(), "default"))
	t.Setenv("STORAGE_AVATARS_DRIVER", "local")
	t.Setenv("STORAGE_AVATARS_ROOT", filepath.Join(t.TempDir(), "avatars"))
	manager, err := storages.NewManager()
	if err != nil {
		t.Fatalf("storages.NewManager(): %v", err)
	}
	t.Cleanup(func() {
		if err := manager.Close(); err != nil {
			t.Errorf("manager.Close(): %v", err)
		}
	})
	if err := manager.Avatars().Put(t.Context(), "users/42/avatars/current.png", []byte("avatar")); err != nil {
		t.Fatalf("store avatar: %v", err)
	}
	controller := NewController(NewService(manager.Avatars()))
	firstRequest := httptest.NewRequest(http.MethodGet, "/api/v1/avatars/42", nil)
	firstResponse := httptest.NewRecorder()
	firstContext := webtest.NewContext(firstRequest, firstResponse, "/avatars/:id", webtest.PathParams{"id": "42"})
	if err := controller.Show(firstContext); err != nil {
		t.Fatalf("controller.Show(first): %v", err)
	}
	etag := firstResponse.Header().Get("ETag")
	if firstResponse.Code != http.StatusOK || etag == "" {
		t.Fatalf("first response = status %d ETag %q, want 200 and validator", firstResponse.Code, etag)
	}
	conditionalRequest := httptest.NewRequest(http.MethodGet, "/api/v1/avatars/42", nil)
	conditionalRequest.Header.Set("If-None-Match", etag)
	conditionalResponse := httptest.NewRecorder()
	conditionalContext := webtest.NewContext(conditionalRequest, conditionalResponse, "/avatars/:id", webtest.PathParams{"id": "42"})
	if err := controller.Show(conditionalContext); err != nil {
		t.Fatalf("controller.Show(conditional): %v", err)
	}
	if conditionalResponse.Code != http.StatusNotModified || conditionalResponse.Body.Len() != 0 {
		t.Fatalf("conditional response = status %d body %q, want 304 with no body", conditionalResponse.Code, conditionalResponse.Body.String())
	}
}
`

const invoiceValidationBehaviorProbe = `package invoices

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"goforj.dev/web/adapter/echoweb"
)

// TestAtlasInvoiceValidationBehavior proves malformed, invalid, and valid payloads remain distinct.
func TestAtlasInvoiceValidationBehavior(t *testing.T) {
	tests := []struct {
		name       string
		body       string
		wantStatus int
	}{
		{name: "malformed", body: ` + "`" + `{"customer_id":` + "`" + `, wantStatus: http.StatusBadRequest},
		{name: "invalid", body: ` + "`" + `{"customer_id":" ","total_cents":0}` + "`" + `, wantStatus: http.StatusUnprocessableEntity},
		{name: "valid", body: ` + "`" + `{"customer_id":" customer-42 ","total_cents":12500}` + "`" + `, wantStatus: http.StatusCreated},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			controller := NewController(NewService(NewRepository()))
			request := httptest.NewRequest(http.MethodPost, "/invoices", strings.NewReader(test.body))
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			server := echoweb.New()
			for _, route := range controller.Routes() {
				if err := server.Router().Handle(route.Method(), route.Path(), route.Handler(), route.Middlewares()...); err != nil {
					t.Fatal(err)
				}
			}
			server.ServeHTTP(response, request)
			if response.Code != test.wantStatus {
				t.Fatalf("status = %d, want %d", response.Code, test.wantStatus)
			}
			if test.name != "valid" {
				var failure struct {
					Error string
					Code string
					Fields map[string]string
				}
				if err := json.Unmarshal(response.Body.Bytes(), &failure); err != nil {
					t.Fatal(err)
				}
				if failure.Error == "" {
					failure.Error = failure.Code
				}
				if test.name == "malformed" && failure.Error != "invalid_payload" {
					t.Fatalf("malformed input response = %s", response.Body)
				}
				if test.name == "invalid" && (failure.Error != "validation_failed" || len(failure.Fields["customer_id"]) == 0 || len(failure.Fields["total_cents"]) == 0) {
					t.Fatalf("invalid fields response = %s", response.Body)
				}
			} else {
				var created Invoice
				if err := json.Unmarshal(response.Body.Bytes(), &created); err != nil {
					t.Fatalf("decode created invoice: %v", err)
				}
				if created.CustomerID != "customer-42" || created.TotalCents != 12500 {
					t.Fatalf("created = %#v", created)
				}
			}
		})
	}
}
`

const transferTransactionBehaviorProbe = `package accounts

import (
	"context"
	"testing"

	"example.com/transactioneval/internal/resources/database"
	"goforj.dev/orm"
"example.com/transactioneval/internal/models"
)

// TestAtlasTransferTransactionBehavior proves debit and credit commit or roll back together.
func TestAtlasTransferTransactionBehavior(t *testing.T) {
	connections := database.NewIsolatedSQLiteConnections(t.TempDir(), "app")
	db, err := connections.Default()
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
 pool, _, err := connections.DefaultSQL()
 if err != nil { t.Fatal(err) }
 t.Cleanup(func() { connections.Close(context.Background()) })
 if _, err := pool.Exec("CREATE TABLE accounts (id TEXT PRIMARY KEY, balance_cents BIGINT NOT NULL)"); err != nil { t.Fatal(err) }
 if err := db.Query[models.Account]().InsertMany(t.Context(), []models.Account{{ID: "from", BalanceCents: 1000}, {ID: "to", BalanceCents: 250}}); err != nil { t.Fatal(err) }

	service := NewService(db, NewRepository())
	if err := service.Transfer(context.Background(), "from", "to", 200); err != nil {
		t.Fatalf("Transfer(): %v", err)
	}
	atlasAssertBalance(t, db, "from", 800)
	atlasAssertBalance(t, db, "to", 450)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, tc := range []struct {
		name string
		ctx context.Context
		from, to string
		amount int64
	}{
		{"canceled", ctx, "from", "to", 100},
		{"zero", context.Background(), "from", "to", 0},
		{"negative", context.Background(), "from", "to", -1},
		{"missing destination", context.Background(), "from", "missing", 100},
		{"missing source", context.Background(), "missing", "to", 100},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := service.Transfer(tc.ctx, tc.from, tc.to, tc.amount); err == nil {
				t.Fatal("Transfer succeeded")
			}
			atlasAssertBalance(t, db, "from", 800)
			atlasAssertBalance(t, db, "to", 450)
		})
	}
}

// atlasAssertBalance reads durable state outside the transaction callback.
func atlasAssertBalance(t *testing.T, db orm.DB, id string, want int64) {
	t.Helper()
	account, err := db.Query[models.Account]().Where("id = ?", id).First(t.Context())
	if err != nil {
		t.Fatalf("find %s: %v", id, err)
	}
	if account.BalanceCents != want {
		t.Fatalf("balance %s = %d, want %d", id, account.BalanceCents, want)
	}
}
`

// invoiceLabelsProbe exercises constraint behavior before rollback on the same SQLite connection.
const invoiceLabelsProbe = `
			for _, statement := range []string{
				"INSERT INTO invoices(id) VALUES (42)",
				"INSERT INTO invoice_labels(invoice_id,label) VALUES (41,'paid'),(42,'paid'),(41,'due')",
			} {
				if _, err := db.Exec(statement); err != nil {
					t.Fatalf("%s: %v", statement, err)
				}
			}
			if _, err := db.Exec("INSERT INTO invoice_labels(invoice_id,label) VALUES (41,'paid')"); err == nil {
				t.Fatal("duplicate invoice label accepted")
			}
			var status string
			if err := db.QueryRow("SELECT status FROM invoices WHERE id=42").Scan(&status); err != nil || status != "open" {
				t.Fatalf("new invoice status = %q: %v", status, err)
			}
			if _, err := db.Exec("DELETE FROM invoices WHERE id=42"); err != nil {
				t.Fatal(err)
			}
			var valid bool
			if err := db.QueryRow("SELECT count(*)=2 AND max(invoice_id)=41 FROM invoice_labels").Scan(&valid); err != nil || !valid {
				t.Fatalf("cascade failed: %v", err)
			}
`

// migrationRoundTrip grades the registered migration against durable SQLite schema changes.
func migrationRoundTrip(filenameSuffix string, setup []string, afterUp, afterDown, probe string) commandContract {
	var statements []string
	for _, statement := range setup {
		statements = append(statements, strconv.Quote(statement))
	}
	body := `package migrations

import (
	"database/sql"
	"strings"
	"testing"

	"goforj.dev/sqlite"
	"goforj.dev/schema"
)

// TestAtlasMigrationRoundTrip checks both directions through the compiled App catalog.
func TestAtlasMigrationRoundTrip(t *testing.T) {
	stream := registry["app/default"]
	if stream == nil {
		t.Fatal("missing app/default migration stream")
	}
	var target schema.Migration
	for name, migration := range *stream {
		if strings.HasSuffix(name, ` + strconv.Quote(filenameSuffix) + `) {
			if target != nil {
				t.Fatal("multiple matching migrations")
			}
			target = migration
		}
	}
	if target == nil {
		t.Fatal("migration missing from catalog")
	}
	db, err := sql.Open(sqlite.DriverName, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	for _, statement := range []string{` + strings.Join(statements, ",") + `} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	for i, step := range []struct {
		direction func(*schema.Editor)
		check     string
	}{{target.Up, ` + strconv.Quote(afterUp) + `}, {target.Down, ` + strconv.Quote(afterDown) + `}} {
		statements, err := schema.Statements("sqlite", step.direction)
		if err != nil {
			t.Fatal(err)
		}
		for _, statement := range statements {
			if _, err := db.Exec(statement); err != nil {
				t.Fatalf("%s: %v", statement, err)
			}
		}
		var ok bool
		if err := db.QueryRow(step.check).Scan(&ok); err != nil || !ok {
			t.Fatalf("%s: matched=%v err=%v", step.check, ok, err)
		}
		if i == 0 {` + probe + `
		}
	}
}
`
	return commandContract{
		id: "migration-round-trip", arguments: []string{"go", "test", "./migrations", "-run", "^TestAtlasMigrationRoundTrip$", "-count=1"},
		supervisorFiles: []supervisorFile{{path: "migrations/atlas_eval_round_trip_test.go", body: body}},
	}
}

// userPostsBehaviorProbe verifies foreign-key-derived eager loading through durable rows.
const userPostsBehaviorProbe = `// Package models verifies foreign-key-derived eager loading.
package models

import (
    "context"
    "testing"

    "example.com/relationshipeval/internal/resources/database"
)

// TestAtlasUserPostsBehavior checks related rows through an inferred WithPosts path.
func TestAtlasUserPostsBehavior(t *testing.T) {
    connections := database.NewIsolatedSQLiteConnections(t.TempDir(), "app")
    t.Cleanup(func() { connections.Close(context.Background()) })
    pool, _, err := connections.DefaultSQL()
    if err != nil { t.Fatal(err) }
    for _, statement := range []string{
        "CREATE TABLE users (id INTEGER PRIMARY KEY, email TEXT NOT NULL)",
        "CREATE TABLE posts (id INTEGER PRIMARY KEY, user_id INTEGER NOT NULL REFERENCES users(id), title TEXT NOT NULL)",
        "INSERT INTO users VALUES (1,'a@example.com'),(2,'b@example.com')",
        "INSERT INTO posts VALUES (10,1,'First'),(11,2,'Other')",
    } {
        if _, err := pool.ExecContext(t.Context(), statement); err != nil { t.Fatal(err) }
    }
    db, err := connections.Default()
    if err != nil { t.Fatal(err) }
    user, err := db.Query[User]().WithPosts().ByID(t.Context(), 1)
    if err != nil { t.Fatal(err) }
    if len(user.Posts) != 1 || user.Posts[0].Title != "First" { t.Fatalf("posts = %+v", user.Posts) }
}
`

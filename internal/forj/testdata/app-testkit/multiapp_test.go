// Package app_test exercises both rendered Apps with the generated test API.
package app_test

import (
	"database/sql"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"

	"example.com/app-testkit/internal/testing/admin"
	"example.com/app-testkit/internal/testing/admin/testdb"
	"example.com/app-testkit/internal/testing/app"
)

// TestAppTestkit proves route ownership, middleware, cookies, and migration isolation.
func TestAppTestkit(t *testing.T) {
	t.Parallel()
	for _, title := range []string{"budget", "forecast"} {
		t.Run(title, func(t *testing.T) {
			t.Parallel()
			public := app.New(t)
			admin := adminapp.New(t)

			public.Get("/api/v1/hello").RequireStatus(http.StatusOK)
			public.Get("/reports").RequireStatus(http.StatusNotFound)
			admin.Get("/api/v1/hello").RequireStatus(http.StatusNotFound)
			var ready map[string]string
			admin.Get("/-/ready").RequireStatus(http.StatusOK).RequireJSON(&ready)
			if ready["app"] != "admin" {
				t.Fatalf("readiness identified App %q, want admin", ready["app"])
			}

			admin.PostJSON("/reports", map[string]string{"title": title}).RequireStatus(http.StatusCreated)
			response := admin.Get("/reports?title=hello%20world").RequireStatus(http.StatusOK)
			if got := response.Header().Get("X-Admin"); got != "reports" {
				t.Fatalf("middleware header = %q", got)
			}
			var state struct {
				Titles  []string
				Created bool
			}
			response.RequireJSON(&state)
			if !slices.Equal(state.Titles, []string{title}) || !state.Created {
				t.Fatalf("unexpected state after create: %+v", state)
			}

			fresh := adminapp.New(t)
			fresh.Get("/reports").RequireStatus(http.StatusOK).RequireJSON(&state)
			if len(state.Titles) != 0 || state.Created {
				t.Fatalf("new App inherited state: %+v", state)
			}

			large := admin.Get("/reports/large").RequireStatus(http.StatusOK)
			if !large.Truncated() || len(large.Body()) != 1<<20 {
				t.Fatalf("large response: captured %d bytes, truncated = %t", len(large.Body()), large.Truncated())
			}
			metrics := string(admin.Get("/metrics").RequireStatus(http.StatusOK).Body())
			if !strings.Contains(metrics, `app="admin"`) || strings.Contains(metrics, `app="app"`) {
				t.Fatal("named App metrics did not use a private registry labeled admin")
			}
		})
	}
}

// TestAppTestkitBootFailure lets the parent process verify cleanup after a fatal boot.
func TestAppTestkitBootFailure(t *testing.T) {
	if os.Getenv("TESTKIT_REJECT_BOOT") != "1" {
		t.Skip("run by the boot failure check")
	}
	adminapp.New(t)
}

// TestAppTestkitResponseFailure lets the parent process inspect assertion output safely.
func TestAppTestkitResponseFailure(t *testing.T) {
	if os.Getenv("TESTKIT_REJECT_RESPONSE") != "1" {
		t.Skip("run by the response failure check")
	}
	a := app.New(t)
	t.Run("status", func(t *testing.T) {
		app.New(t).Get("/api/v1/hello?token=fixture-confidential").RequireStatus(http.StatusCreated)
	})
	t.Run("url", func(t *testing.T) {
		app.New(t).Get("https://example.test/fixture-confidential")
	})
	t.Run("unescaped whitespace", func(t *testing.T) {
		app.New(t).Get("/api/v1/hello?token=fixture confidential")
	})
	t.Run("encoding", func(t *testing.T) {
		app.New(t).PostJSON("/reports", make(chan string))
	})
	t.Run("decoding", func(t *testing.T) {
		var value map[string]string
		app.New(t).Get("/api/v1/hello").RequireJSON(&value)
	})
	t.Run("truncated", func(t *testing.T) {
		var value map[string]string
		adminapp.New(t).Get("/reports/large").RequireJSON(&value)
	})
	a.Get("/-/health").RequireStatus(http.StatusOK)
}

// TestServiceDatabase checks migration selection without constructing an HTTP App.
func TestServiceDatabase(t *testing.T) {
	db := testdb.New(t)
	err := db.Raw(t.Context(), "SELECT count(*) FROM reports", func(rows *sql.Rows) error {
		if !rows.Next() {
			t.Fatal("expected a report count")
		}
		var count int
		if err := rows.Scan(&count); err != nil {
			return err
		}
		if count != 0 {
			t.Fatalf("new database contains %d reports", count)
		}
		return rows.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
}

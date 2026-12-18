// Package adminapp supplies the rendered integration fixture's named App routes.
package adminapp

import (
	"errors"
	"net/http"
	"os"
	"strings"

	"database/sql"
	apphttp "example.com/app-testkit/internal/http"
	"example.com/app-testkit/internal/resources/database"
	"goforj.dev/web"
)

// Reports owns the App's migrated database.
type Reports struct {
	db *sql.DB
}

// NewReports resolves the App's database through ordinary dependency injection.
func NewReports(connections *database.Connections) (*Reports, error) {
	db, _, err := connections.DefaultSQL()
	if err != nil {
		return nil, err
	}
	var table string
	if err := db.QueryRow("SELECT group_concat(name) FROM sqlite_schema WHERE type='table' AND name IN ('reports','wrong_app')").Scan(&table); err != nil || table != "reports" {
		return nil, errors.New("incorrect migration streams applied")
	}
	if os.Getenv("TESTKIT_REJECT_BOOT") == "1" {
		return nil, errors.New("fixture provider rejected boot")
	}
	return &Reports{db: db}, nil
}

// ProvideRoutes registers admin-only routes and middleware.
func ProvideRoutes(reports *Reports, resources apphttp.Resources) ([]web.RouteGroup, error) {
	if resources.Logger == nil || resources.DB == nil {
		return nil, errors.New("test App resources are missing")
	}
	db, _, err := resources.DB.DefaultSQL()
	if err != nil {
		return nil, err
	}
	if db != reports.db {
		return nil, errors.New("route resources do not share the controller's test database")
	}
	return []web.RouteGroup{web.NewRouteGroup("/reports", []web.Route{
		web.NewRoute(http.MethodPost, "", reports.create),
		web.NewRoute(http.MethodGet, "", reports.list),
		web.NewRoute(http.MethodGet, "/large", large),
	}, testHeader)}, nil
}

// testHeader lets the fixture check that the App's registered middleware ran.
func testHeader(next web.Handler) web.Handler {
	return func(ctx web.Context) error {
		ctx.Response().Header().Set("X-Admin", "reports")
		return next(ctx)
	}
}

// create binds the JSON payload and writes a report through the migrated database.
func (r *Reports) create(ctx web.Context) error {
	var input struct {
		Title string `json:"title"`
	}
	if err := ctx.Bind(&input); err != nil {
		return err
	}
	if _, err := r.db.ExecContext(ctx.Context(), "INSERT INTO reports (title) VALUES (?)", input.Title); err != nil {
		return err
	}
	ctx.SetCookie(&http.Cookie{Name: "report", Value: "created", Path: "/", Secure: true})
	return ctx.NoContent(http.StatusCreated)
}

// list returns stored titles and whether the request retained its session cookie.
func (r *Reports) list(ctx web.Context) error {
	titles := []string{}
	rows, err := r.db.QueryContext(ctx.Context(), "SELECT title FROM reports ORDER BY id")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var title string
		if err := rows.Scan(&title); err != nil {
			return err
		}
		titles = append(titles, title)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	cookie, err := ctx.Cookie("report")
	return ctx.JSON(http.StatusOK, map[string]any{"titles": titles, "created": err == nil && cookie.Value == "created"})
}

// large produces an oversized response to exercise bounded capture.
func large(ctx web.Context) error {
	return ctx.Text(http.StatusOK, strings.Repeat("a", 2<<20))
}

// Package adminapp supplies the rendered integration fixture's named App routes.
package adminapp

import (
	"errors"
	"net/http"
	"os"
	"strings"

	"example.com/app-testkit/internal/resources/database"
	apphttp "example.com/app-testkit/internal/http"
	"github.com/goforj/web"
	"gorm.io/gorm"
)

// Reports owns the App's migrated database.
type Reports struct {
	db *gorm.DB
}

// NewReports resolves the App's database through ordinary dependency injection.
func NewReports(connections *database.Connections) (*Reports, error) {
	db, err := connections.Default()
	if err != nil {
		return nil, err
	}
	if !db.Migrator().HasTable("reports") || db.Migrator().HasTable("wrong_app") {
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
	db, err := resources.DB.Default()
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
	if err := r.db.WithContext(ctx.Context()).Exec("INSERT INTO reports (title) VALUES (?)", input.Title).Error; err != nil {
		return err
	}
	ctx.SetCookie(&http.Cookie{Name: "report", Value: "created", Path: "/", Secure: true})
	return ctx.NoContent(http.StatusCreated)
}

// list returns stored titles and whether the request retained its session cookie.
func (r *Reports) list(ctx web.Context) error {
	titles := []string{}
	if err := r.db.WithContext(ctx.Context()).Table("reports").Order("id").Pluck("title", &titles).Error; err != nil {
		return err
	}
	cookie, err := ctx.Cookie("report")
	return ctx.JSON(http.StatusOK, map[string]any{"titles": titles, "created": err == nil && cookie.Value == "created"})
}

// large produces an oversized response to exercise bounded capture.
func large(ctx web.Context) error {
	return ctx.Text(http.StatusOK, strings.Repeat("a", 2<<20))
}

// Package openapiui serves GoForj's embedded, read-only OpenAPI reference.
package openapiui

import (
	"embed"
	"io/fs"
	"net/http"
	"strings"

	"github.com/goforj/web"
)

// files contains every resource the reference needs on an offline deployment.
//
//go:embed assets/*
var files embed.FS

// index is shared by the canonical page and its bookmarked aliases.
//
//go:embed index.html
var index string

// Routes serves the reference at /openapi and its /swagger alias. The App supplies the document handler.
func Routes(document web.Handler) []web.RouteGroup {
	routes := []web.Route{
		web.NewRoute(http.MethodGet, "/openapi/assets/:name", asset),
	}
	for _, prefix := range []string{"/openapi", "/swagger"} {
		routes = append(routes,
			web.NewRoute(http.MethodGet, prefix, page),
			web.NewRoute(http.MethodGet, prefix+"/", page),
			web.NewRoute(http.MethodGet, prefix+"/doc.json", document),
		)
	}
	return []web.RouteGroup{web.NewRouteGroup("", routes)}
}

// page keeps scripts, fonts, and contract requests local even when displaying an overridden document.
func page(ctx web.Context) error {
	w := ctx.ResponseWriter()
	w.Header().Add("Content-Security-Policy", "default-src 'none'; style-src 'self'; script-src 'self'; font-src 'self'; img-src 'self'; connect-src 'self'; base-uri 'none'")
	return ctx.HTML(http.StatusOK, index)
}

// asset limits the public asset route to regular files in the embedded asset directory.
func asset(ctx web.Context) error {
	name := ctx.Param("name")
	if name == "." || !fs.ValidPath(name) || strings.Contains(name, "/") {
		http.NotFound(ctx.ResponseWriter(), ctx.Request())
		return nil
	}
	http.ServeFileFS(ctx.ResponseWriter(), ctx.Request(), files, "assets/"+name)
	return nil
}

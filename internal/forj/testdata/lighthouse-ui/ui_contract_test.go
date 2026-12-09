// Package lighthouse verifies dashboard delivery through a rendered App's HTTP routes.
package lighthouse

import (
	"bytes"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/goforj/goforj/lighthouseui"
	"github.com/goforj/web"
	"github.com/goforj/web/adapter/echoweb"
)

// TestUIResponses checks the actual router for both the stock and local dashboards.
func TestUIResponses(t *testing.T) {
	t.Setenv("LIGHTHOUSE_ENABLED", "true")
	server, err := echoweb.NewServer(echoweb.ServerConfig{Mounts: []web.RouterMount{func(r web.Router) error {
		Attach(r, NewHub(), ServerConfig{Secret: "console-test"})
		r.GET("/*", func(c web.Context) error { return c.Text(200, "App frontend") })
		return nil
	}}})
	if err != nil {
		t.Fatal(err)
	}
	read := lighthouseui.ReadAsset
	if _, err := os.Stat("ui/dist"); err == nil {
		read = func(name string) ([]byte, error) { return os.ReadFile("ui/dist/" + name) }
	}
	index, err := read("index.html")
	if err != nil {
		t.Fatal(err)
	}
	check := func(path string, status int, want []byte) string {
		t.Helper()
		w := httptest.NewRecorder()
		server.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != status || !bytes.Equal(w.Body.Bytes(), want) {
			t.Fatalf("%s: status %d, body size %d", path, w.Code, w.Body.Len())
		}
		return w.Header().Get("Content-Type")
	}
	for _, path := range []string{"/lighthouse", "/lighthouse/", "/lighthouse/routes"} {
		if got := check(path, 200, index); got != "text/html; charset=utf-8" {
			t.Fatalf("HTML content type %q", got)
		}
	}
	for _, match := range regexp.MustCompile(`/lighthouse/(assets/[^"'\s<>]+)`).FindAllStringSubmatch(string(index), -1) {
		want, err := read(match[1])
		if err != nil {
			t.Fatal(err)
		}
		got := check(match[0], 200, want)
		if (strings.HasSuffix(match[1], ".css") && got != "text/css") || (strings.HasSuffix(match[1], ".js") && got != "text/javascript") {
			t.Fatalf("%s content type %q", match[1], got)
		}
	}
	for _, path := range []string{"/lighthouse/assets/missing.js", "/lighthouse/assets/nested/private.txt", "/lighthouse/assets/nested/.private"} {
		check(path, 404, nil)
	}
	check("/lighthouse/api/agents", 401, nil)
	check("/billing", 200, []byte("App frontend"))
}

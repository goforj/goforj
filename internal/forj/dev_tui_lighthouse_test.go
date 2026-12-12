package forj

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"goforj.dev/lighthouse"
	"goforj.dev/web"
	"goforj.dev/web/adapter/echoweb"
)

// TestDevLighthouseShortcuts verifies both shortcuts against the console's actual single-use login flow.
func TestDevLighthouseShortcuts(t *testing.T) {
	t.Setenv("APP_ENV", "local")
	t.Setenv("LIGHTHOUSE_ENABLED", "true")
	t.Setenv("LIGHTHOUSE_SECRET", "console-test")
	server, err := echoweb.NewServer(echoweb.ServerConfig{Mounts: []web.RouterMount{func(r web.Router) error {
		lighthouse.Attach(r, lighthouse.NewHub(), lighthouse.ServerConfig{Secret: "console-test"})
		return nil
	}}})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(server)
	defer ts.Close()
	target := ts.URL + "/lighthouse"
	m := devBubbleModel{lighthouseURL: target, tools: []devToolLink{{Label: "App", URL: ts.URL}, {Label: "Lighthouse", URL: target}}}
	client := ts.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	for _, key := range "2o" {
		_, cmd := m.Update(tea.KeyPressMsg{Code: key, Text: string(key)})
		if cmd == nil {
			t.Fatalf("%c skipped login", key)
		}
		link := string(cmd().(devLighthouseOpenMsg))
		if !strings.HasPrefix(link, target+"/auth/dev/") || strings.Contains(link, "console-test") {
			t.Fatalf("%c failed to get a one-time link", key)
		}
		resp, err := client.Get(link)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/lighthouse" || len(resp.Cookies()) != 1 || !resp.Cookies()[0].HttpOnly {
			t.Fatalf("%c failed to establish a browser session", key)
		}
	}
}

// TestLighthouseBrowserFallback keeps manual login available when the console cannot issue a safe link.
func TestLighthouseBrowserFallback(t *testing.T) {
	for _, target := range []string{"https://example.org/lighthouse", "ftp://localhost/lighthouse", "://bad", "http://user@localhost/lighthouse"} {
		if lighthouseBrowserURL(target, "secret") != target {
			t.Fatal("unexpected login target")
		}
	}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Header.Get("Authorization") {
		case "Bearer redirect":
			http.Redirect(w, r, "/unexpected", http.StatusTemporaryRedirect)
		case "Bearer external":
			_, _ = w.Write([]byte(`{"url":"https://example.org/lighthouse/auth/dev/code"}`))
		case "Bearer invalid":
			_, _ = w.Write([]byte("invalid"))
		case "Bearer rejected":
			w.WriteHeader(http.StatusUnauthorized)
		default:
			t.Error("unexpected request")
		}
		if r.URL.Path != "/lighthouse/auth/dev-session" {
			t.Error("followed redirect")
		}
	}))
	defer ts.Close()
	target := ts.URL + "/lighthouse"
	for _, secret := range []string{"", "redirect", "external", "invalid", "rejected"} {
		if lighthouseBrowserURL(target, secret) != target {
			t.Errorf("failed fallback for %q", secret)
		}
	}
	ts.Close()
	if lighthouseBrowserURL(target, "offline") != target {
		t.Error("failed offline fallback")
	}
}

package lighthouse

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"path"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/goforj/goforj/lighthouseui"
	"github.com/goforj/web"
	"github.com/goforj/web/adapter/echoweb"
	"github.com/gorilla/websocket"
)

// TestUIResponses checks the actual router for both the stock and local dashboards.
func TestUIResponses(t *testing.T) {
	t.Setenv("LIGHTHOUSE_ENABLED", "true")
	t.Setenv("LIGHTHOUSE_ALLOW_REMOTE", "")
	server, err := echoweb.NewServer(echoweb.ServerConfig{Mounts: []web.RouterMount{func(r web.Router) error {
		Attach(r, NewHub(), ServerConfig{Secret: "console-test"})
		r.GET("/*", func(c web.Context) error { return c.Text(200, "App frontend") })
		return nil
	}}})
	if err != nil {
		t.Fatal(err)
	}
	listener := httptest.NewServer(server)
	defer listener.Close()
	read := lighthouseui.ReadAsset
	index, err := read("index.html")
	if err != nil {
		t.Fatal(err)
	}
	check := func(path string, status int, want []byte) string {
		t.Helper()
		resp, err := listener.Client().Get(listener.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != status || !bytes.Equal(body, want) {
			t.Fatalf("%s: status %d, body size %d, err %v", path, resp.StatusCode, len(body), err)
		}
		return resp.Header.Get("Content-Type")
	}
	for _, path := range []string{"/lighthouse", "/lighthouse/", "/lighthouse/routes"} {
		if got := check(path, 200, index); got != "text/html; charset=utf-8" {
			t.Fatalf("HTML content type %q", got)
		}
	}
	contentTypes := map[string]string{".js": "text/javascript", ".css": "text/css"}
	seen := make(map[string]bool)
	for _, match := range regexp.MustCompile(`/lighthouse/(assets/[^"'\s<>]+)`).FindAllStringSubmatch(string(index), -1) {
		want, err := read(match[1])
		if err != nil {
			t.Fatal(err)
		}
		got := check(match[0], 200, want)
		ext := path.Ext(match[1])
		if expected, ok := contentTypes[ext]; ok && expected != got {
			t.Fatalf("%s content type %q, want %q", match[1], got, expected)
		}
		seen[ext] = true
	}
	for ext := range contentTypes {
		if !seen[ext] {
			t.Errorf("dashboard HTML did not reference any %s assets", ext)
		}
	}
	for _, path := range []string{"/lighthouse/assets/missing.js", "/lighthouse/assets/nested/private.txt"} {
		check(path, 404, nil)
	}
	check("/lighthouse/api/agents", 401, nil)
	check("/billing", 200, []byte("App frontend"))
}

// TestConsoleNetworkAccess checks group policy before authentication and WebSocket upgrades.
func TestConsoleNetworkAccess(t *testing.T) {
	t.Setenv("LIGHTHOUSE_ENABLED", "true")
	for _, allowRemote := range []bool{false, true} {
		t.Setenv("LIGHTHOUSE_ALLOW_REMOTE", strconv.FormatBool(allowRemote))
		server, err := echoweb.NewServer(echoweb.ServerConfig{Mounts: []web.RouterMount{func(r web.Router) error {
			Attach(r, NewHub(), ServerConfig{Secret: "console-test"})
			r.GET("/app", func(c web.Context) error { return c.NoContent(200) })
			return nil
		}}})
		if err != nil {
			t.Fatal(err)
		}
		if !allowRemote {
			listener := httptest.NewServer(server)
			t.Cleanup(listener.Close)
			header := http.Header{"Authorization": {"Bearer console-test"}}
			conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(listener.URL, "http")+"/lighthouse/ws/agent", header)
			if err != nil {
				t.Fatalf("local agent upgrade: %v", err)
			}
			conn.Close()
		}
		// An operator proxy connects to the backend over a real loopback socket.
		proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			req.Header.Set("Forwarded", "for=192.0.2.1")
			server.ServeHTTP(w, req)
		}))
		header := http.Header{"Authorization": {"Bearer console-test"}}
		conn, resp, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(proxy.URL, "http")+"/lighthouse/ws/agent", header)
		if allowRemote {
			if err != nil {
				proxy.Close()
				t.Fatalf("opted-in agent upgrade: %v", err)
			}
			conn.Close()
		} else if err == nil || resp == nil || resp.StatusCode != 404 {
			proxy.Close()
			t.Fatalf("default agent upgrade: response=%v, err=%v", resp, err)
		}
		proxy.Close()
		for _, tc := range []struct {
			method, path string
			remoteStatus int
		}{
			{"GET", "/lighthouse", 200}, {"GET", "/lighthouse/routes", 200}, {"POST", "/lighthouse/auth", 401},
			{"GET", "/lighthouse/api/agents", 401}, {"GET", "/lighthouse/ws/agent", 401},
			{"GET", "/lighthouse/ws/console", 401}, {"GET", "/lighthouse/ws/devwatch", 401}, {"GET", "/app", 200},
		} {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			rec := httptest.NewRecorder()
			server.ServeHTTP(rec, req)
			want := tc.remoteStatus
			if !allowRemote && tc.path != "/app" {
				want = 404
			}
			if rec.Code != want {
				t.Fatalf("allowRemote=%t %s %s: got %d want %d", allowRemote, tc.method, tc.path, rec.Code, want)
			}
		}
	}
}

// TestDevSessionScope ensures a browser sign-in code belongs to one console and can be redeemed only once.
func TestDevSessionScope(t *testing.T) {
	issuer := devSessions{expires: make(map[string]time.Time)}
	other := devSessions{expires: make(map[string]time.Time)}
	issuer.store("code", time.Now().Add(time.Minute))
	if other.consume("code") || !issuer.consume("code") || issuer.consume("code") {
		t.Fatal("unexpected sign-in code lifetime or console scope")
	}
	issuer.store("expired", time.Now().Add(-time.Second))
	if issuer.consume("expired") {
		t.Fatal("expired sign-in code accepted")
	}
}

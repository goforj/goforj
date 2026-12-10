package openapiui

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/goforj/web/webtest"
)

// TestAssetsServeOffline checks the response bytes and browser MIME types of the embedded resources.
func TestAssetsServeOffline(t *testing.T) {
	entries, err := fs.ReadDir(files, "assets")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		name := entry.Name()
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/openapi/assets/"+name, nil)
		ctx := webtest.NewContext(req, w, "", webtest.PathParams{"name": name})
		if err := asset(ctx); err != nil {
			t.Fatal(err)
		}
		if w.Code != http.StatusOK || w.Body.Len() == 0 {
			t.Fatalf("%s returned %d (%d bytes)", name, w.Code, w.Body.Len())
		}
		if strings.HasSuffix(name, ".js") || strings.HasSuffix(name, ".mjs") {
			if !strings.Contains(w.Header().Get("Content-Type"), "javascript") {
				t.Fatalf("browser cannot import %s as %s", name, w.Header().Get("Content-Type"))
			}
		}
	}
}

// TestAssetRejectsNonFiles keeps the document, parent directories, and unknown resources out of the asset route.
func TestAssetRejectsNonFiles(t *testing.T) {
	for _, name := range []string{".", "../index.html", "nested/file", "missing"} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/openapi/assets/probe", nil)
		if err := asset(webtest.NewContext(req, w, "", webtest.PathParams{"name": name})); err != nil {
			t.Fatal(err)
		}
		if w.Code != http.StatusNotFound {
			t.Errorf("asset %q returned %d", name, w.Code)
		}
	}
}

// TestPagePreservesAppPolicy keeps the App's middleware policy in force alongside the viewer's offline policy.
func TestPagePreservesAppPolicy(t *testing.T) {
	w := httptest.NewRecorder()
	const appPolicy = "frame-ancestors 'none'"
	w.Header().Set("Content-Security-Policy", appPolicy)
	req := httptest.NewRequest(http.MethodGet, "/openapi", nil)
	if err := page(webtest.NewContext(req, w, "", nil)); err != nil {
		t.Fatal(err)
	}
	policies := w.Result().Header.Values("Content-Security-Policy")
	if len(policies) != 2 || policies[0] != appPolicy || !strings.Contains(policies[1], "script-src 'self'") {
		t.Fatalf("unexpected content security policies: %q", policies)
	}
}

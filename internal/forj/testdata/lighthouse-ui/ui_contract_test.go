// Package lighthouse verifies dashboard delivery through a rendered App's HTTP routes.
package lighthouse

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/goforj/web"
	"github.com/goforj/web/adapter/echoweb"
	"github.com/goforj/web/webtest"
)

// TestUIResponses preserves compiled assets, MIME types, and missing-asset responses.
func TestUIResponses(t *testing.T) {
	assertUIResponses(t)
}

// assertUIResponses checks the same serving contract for shared and App-owned bundles.
func assertUIResponses(t *testing.T) {
	t.Helper()
	index, err := lookupUIAsset("index.html")
	if err != nil {
		t.Fatal(err)
	}
	var body bytes.Buffer
	if _, err := index.WriteTo(&body); err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	ctx := webtest.NewContext(nil, recorder, "/lighthouse", nil)
	if err := serveIndex(ctx, ServerConfig{}); err != nil {
		t.Fatal(err)
	}
	if recorder.Code != http.StatusOK || recorder.Header().Get("Content-Type") != "text/html; charset=utf-8" || !bytes.Equal(recorder.Body.Bytes(), body.Bytes()) {
		t.Fatal("index response differs from compiled HTML")
	}
	for _, match := range regexp.MustCompile(`/lighthouse/assets/([^"'\s<>]+)`).FindAllStringSubmatch(body.String(), -1) {
		name := match[1]
		recorder := httptest.NewRecorder()
		ctx := webtest.NewContext(nil, recorder, "/lighthouse/assets/*", webtest.PathParams{"*": name})
		if err := serveAssets(ctx); err != nil {
			t.Fatal(err)
		}
		contentType := ""
		if strings.HasSuffix(name, ".css") {
			contentType = "text/css"
		} else if strings.HasSuffix(name, ".js") {
			contentType = "text/javascript"
		}
		if recorder.Code != http.StatusOK || recorder.Header().Get("Content-Type") != contentType {
			t.Fatalf("asset %s response = %d, %s", name, recorder.Code, recorder.Header().Get("Content-Type"))
		}
		asset, err := lookupUIAsset("assets/" + name)
		if err != nil {
			t.Fatal(err)
		}
		var want bytes.Buffer
		if _, err := asset.WriteTo(&want); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(recorder.Body.Bytes(), want.Bytes()) {
			t.Fatalf("asset %s response changed", name)
		}
	}
	recorder = httptest.NewRecorder()
	recorder.Header().Set("Content-Type", "application/custom")
	ctx = webtest.NewContext(nil, recorder, "/lighthouse", nil)
	if err := serveIndex(ctx, ServerConfig{}); err != nil {
		t.Fatal(err)
	}
	if recorder.Header().Get("Content-Type") != "application/custom" {
		t.Fatal("asset replaced an existing response content type")
	}

	for _, name := range []string{"", "missing.js", "../index.html"} {
		recorder := httptest.NewRecorder()
		ctx := webtest.NewContext(nil, recorder, "/lighthouse/assets/*", webtest.PathParams{"*": name})
		if err := serveAssets(ctx); err != nil {
			t.Fatal(err)
		}
		if recorder.Code != http.StatusNotFound || recorder.Body.Len() != 0 {
			t.Fatalf("missing asset %q response = %d", name, recorder.Code)
		}
	}
	assertUIRouterResponses(t, body.String())
}

// TestUICustomBundle allows App-owned assets to survive framework rerenders.
func TestUICustomBundle(t *testing.T) {
	original := lookupUIAsset
	defer func() { lookupUIAsset = original }()
	custom := map[string]string{
		"index.html":          `<html><head><script src='/lighthouse/assets/custom.js'></script><link rel="stylesheet" href="/lighthouse/assets/custom.css"><link rel="preload" href='/lighthouse/assets/custom.woff2'><link rel="icon" href="/lighthouse/assets/custom.png"></head><body>custom UI</body></html>`,
		"assets/custom.js":    "window.customUI = true;",
		"assets/custom.css":   "body { color: red; }",
		"assets/custom.woff2": "custom font",
		"assets/custom.png":   "custom image",
	}
	lookupUIAsset = func(name string) (io.WriterTo, error) {
		data, ok := custom[name]
		if !ok {
			return nil, fmt.Errorf("missing custom asset %s", name)
		}
		return strings.NewReader(data), nil
	}
	assertUIResponses(t)
}

// assertUIRouterResponses checks the real web adapter against direct handler responses.
func assertUIRouterResponses(t *testing.T, index string) {
	t.Helper()
	t.Setenv("LIGHTHOUSE_ENABLED", "true")
	server, err := echoweb.NewServer(echoweb.ServerConfig{
		Mounts: []web.RouterMount{func(router web.Router) error {
			Attach(router, NewHub(), ServerConfig{})
			return nil
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	paths := []string{"/lighthouse", "/lighthouse/assets/missing-ui-parity-test.js"}
	for _, match := range regexp.MustCompile(`/lighthouse/assets/([^"'\s<>]+)`).FindAllStringSubmatch(index, -1) {
		paths = append(paths, "/lighthouse/assets/"+match[1])
	}
	for _, path := range paths {
		want := httptest.NewRecorder()
		if path == "/lighthouse" {
			err = serveIndex(webtest.NewContext(nil, want, path, nil), ServerConfig{})
		} else {
			name := strings.TrimPrefix(path, "/lighthouse/assets/")
			err = serveAssets(webtest.NewContext(nil, want, "/lighthouse/assets/*", webtest.PathParams{"*": name}))
		}
		if err != nil {
			t.Fatal(err)
		}
		got := httptest.NewRecorder()
		server.ServeHTTP(got, httptest.NewRequest(http.MethodGet, path, nil))
		if got.Code != want.Code || got.Header().Get("Content-Type") != want.Header().Get("Content-Type") || !bytes.Equal(got.Body.Bytes(), want.Body.Bytes()) {
			t.Fatalf("routed UI response %s differs: status=%d, type=%q", path, got.Code, got.Header().Get("Content-Type"))
		}
	}
}

// TestUIOverrideCanReadBaseAsset keeps byte-oriented owner adapters independent of the selected lookup.
func TestUIOverrideCanReadBaseAsset(t *testing.T) {
	base, err := readAsset("index.html")
	if err != nil {
		t.Fatal(err)
	}
	original := lookupUIAsset
	defer func() { lookupUIAsset = original }()
	lookupUIAsset = func(name string) (io.WriterTo, error) {
		if name != "index.html" {
			return original(name)
		}
		data, err := readAsset(name)
		if err != nil {
			return nil, err
		}
		return bytes.NewReader(data), nil
	}
	recorder := httptest.NewRecorder()
	if err := serveIndex(webtest.NewContext(nil, recorder, "/lighthouse", nil), ServerConfig{}); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(recorder.Body.Bytes(), base) {
		t.Fatal("owner adapter could not read the base bundle")
	}
}

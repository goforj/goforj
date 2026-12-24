package openapiui

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// TestBrowserRendersParameterContracts exercises the embedded modules together, including their initial response selection.
func TestBrowserRendersParameterContracts(t *testing.T) {
	chrome := os.Getenv("OPENAPIUI_TEST_CHROME")
	if chrome == "" {
		t.Skip("set OPENAPIUI_TEST_CHROME to the Chrome executable to run the browser test")
	}

	const document = `{
		"openapi":"3.0.3","info":{"title":"Review","version":"1"},
		"paths":{"/projects":{"get":{
			"parameters":[
				{"name":"state","in":"query","schema":{"type":"string","enum":["waiting","shipped"]},"example":"waiting"},
				{"name":"filter","in":"query","content":{"application/json":{"schema":{"$ref":"#/components/schemas/Filter"}}}}
			],
			"responses":{"x-owner":"projects","default":{"description":"Unexpected response","headers":{"Retry-After":{"schema":{"type":"integer"}}}}}
		}}},
		"components":{"schemas":{"Filter":{"type":"object","properties":{"active":{"type":"boolean"}}}}}
	}`
	mux := http.NewServeMux()
	mux.HandleFunc("GET /openapi", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(index))
	})
	mux.HandleFunc("GET /openapi/doc.json", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(document))
	})
	mux.Handle("GET /openapi/assets/", http.StripPrefix("/openapi", http.FileServerFS(files)))
	server := httptest.NewServer(mux)
	defer server.Close()

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, chrome, "--headless", "--disable-gpu", "--disable-dev-shm-usage", "--user-data-dir="+t.TempDir(),
		"--virtual-time-budget=5000", "--dump-dom", server.URL+"/openapi")
	var diagnostics bytes.Buffer
	cmd.Stderr = &diagnostics
	output, err := cmd.Output()
	if err != nil {
		t.Fatalf("render reference in Chrome: %v (context: %v)\n%s", err, ctx.Err(), diagnostics.String())
	}
	_, main, ok := strings.Cut(string(output), `<main id="content"`)
	if !ok {
		t.Fatal("reference page missing")
	}
	for _, want := range []string{`Allowed values: "waiting", "shipped"`, `Example: "waiting"`, "Retry-After", "query · application/json", `href="#schema/Filter"`, "Unexpected response"} {
		if !strings.Contains(main, want) {
			t.Errorf("rendered reference is missing %q", want)
		}
	}
	if strings.Contains(main, "x-owner") {
		t.Error("response picker displayed extension metadata")
	}
}

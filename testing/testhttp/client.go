// Package testhttp runs requests through an App's in-process HTTP handler.
package testhttp

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

const resultLimit = 1 << 20

// Client owns the request context and cookies for one test.
type Client struct {
	t       testing.TB
	handler http.Handler
	cookies *cookiejar.Jar
}

// New creates an in-process client with a fresh cookie jar.
func New(t testing.TB, handler http.Handler) *Client {
	cookies, _ := cookiejar.New(nil)
	return &Client{t: t, handler: handler, cookies: cookies}
}

// Get sends a GET request to an App route.
func (c *Client) Get(target string) *Response {
	c.t.Helper()
	return c.request(http.MethodGet, target, nil)
}

// PostJSON sends a JSON body to an App route.
func (c *Client) PostJSON(target string, value any) *Response {
	c.t.Helper()
	body, err := json.Marshal(value)
	if err != nil {
		c.t.Fatal("encode HTTP request as JSON")
	}
	return c.request(http.MethodPost, target, bytes.NewReader(body))
}

// request dispatches a local route and records a bounded response.
func (c *Client) request(method, target string, body io.Reader) *Response {
	c.t.Helper()
	if strings.ContainsAny(target, " \t\r\n") {
		c.t.Fatal("HTTP test request paths and queries must escape whitespace")
	}
	u, err := url.ParseRequestURI(target)
	if err != nil || !strings.HasPrefix(target, "/") || strings.HasPrefix(target, "//") || u.IsAbs() {
		c.t.Fatal("HTTP test requests require a local path beginning with /")
	}
	if c.t.Context().Err() != nil {
		c.t.Fatal("HTTP test request started after the test context ended")
	}
	ctx, cancel := context.WithCancel(c.t.Context())
	defer cancel()
	req := httptest.NewRequestWithContext(ctx, method, "https://app.test"+target, body)
	// The jar needs an absolute URL, while handlers receive an origin-form HTTPS request.
	cookieURL := req.URL
	req.URL = u
	req.RequestURI = target
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for _, cookie := range c.cookies.Cookies(cookieURL) {
		req.AddCookie(cookie)
	}

	writer := &boundedRecorder{ResponseRecorder: httptest.NewRecorder()}
	c.handler.ServeHTTP(writer, req)
	raw := writer.Result()
	_ = raw.Body.Close()
	c.cookies.SetCookies(cookieURL, raw.Cookies())
	return &Response{t: c.t, method: method, code: raw.StatusCode, header: raw.Header, body: writer.Body.Bytes(), truncated: writer.truncated}
}

// boundedRecorder limits captured bytes while leaving the handler's writes successful.
type boundedRecorder struct {
	*httptest.ResponseRecorder
	truncated bool
}

// WriteHeader leaves informational responses provisional, as a real HTTP server would.
func (r *boundedRecorder) WriteHeader(code int) {
	if code < 100 || code >= 200 || code == http.StatusSwitchingProtocols {
		r.ResponseRecorder.WriteHeader(code)
	}
}

// Write records up to the capture limit while reporting the original write size.
func (r *boundedRecorder) Write(data []byte) (int, error) {
	size := len(data)
	if remaining := resultLimit - r.Body.Len(); remaining < size {
		data = data[:remaining]
		r.truncated = true
	}
	_, err := r.ResponseRecorder.Write(data)
	return size, err
}

// WriteString also enforces the bound for handlers that use io.StringWriter.
func (r *boundedRecorder) WriteString(data string) (int, error) {
	size := len(data)
	if remaining := resultLimit - r.Body.Len(); remaining < size {
		data = data[:remaining]
		r.truncated = true
	}
	_, err := r.ResponseRecorder.WriteString(data)
	return size, err
}

// Response represents one HTTP result. Diagnostics omit request data, headers, and body.
type Response struct {
	t         testing.TB
	method    string
	code      int
	header    http.Header
	body      []byte
	truncated bool
}

// StatusCode returns the recorded HTTP status.
func (r *Response) StatusCode() int {
	return r.code
}

// Header returns a copy of the response headers.
func (r *Response) Header() http.Header {
	return r.header.Clone()
}

// Body returns a copy of the captured bytes. Truncated reports whether the limit was exceeded.
func (r *Response) Body() []byte {
	return bytes.Clone(r.body)
}

// Truncated reports whether Body is a partial response.
func (r *Response) Truncated() bool {
	return r.truncated
}

// RequireStatus fails the test if the response has a different status.
func (r *Response) RequireStatus(want int) *Response {
	r.t.Helper()
	if r.code != want {
		r.t.Fatalf("%s response status: got %d, want %d", r.method, r.code, want)
	}
	return r
}

// RequireJSON decodes a complete response body or fails the test.
func (r *Response) RequireJSON(dest any) *Response {
	r.t.Helper()
	if r.truncated {
		r.t.Fatalf("%s response exceeded the %d byte capture limit", r.method, resultLimit)
	}
	if err := json.Unmarshal(r.body, dest); err != nil {
		r.t.Fatalf("%s response could not be decoded as %T", r.method, dest)
	}
	return r
}

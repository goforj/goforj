// Package testhttp runs requests through an App's in-process HTTP handler.
package testhttp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strconv"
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

// NewClient creates a separate browser session against the same handler and resources.
func (c *Client) NewClient() *Client {
	c.t.Helper()
	return New(c.t, c.handler)
}

// Delete sends a DELETE request without a body.
func (c *Client) Delete(target string) *Response {
	c.t.Helper()
	return c.request(http.MethodDelete, target, nil)
}

// Get sends a GET request to an App route.
func (c *Client) Get(target string) *Response {
	c.t.Helper()
	return c.request(http.MethodGet, target, nil)
}

// PostJSON sends a JSON body to an App route.
func (c *Client) PostJSON(target string, value any) *Response {
	c.t.Helper()
	return c.jsonRequest(http.MethodPost, target, value)
}

// PutJSON replaces a resource using a JSON request.
func (c *Client) PutJSON(target string, value any) *Response {
	c.t.Helper()
	return c.jsonRequest(http.MethodPut, target, value)
}

// PatchJSON updates selected fields using a JSON request.
func (c *Client) PatchJSON(target string, value any) *Response {
	c.t.Helper()
	return c.jsonRequest(http.MethodPatch, target, value)
}

// jsonRequest keeps encoding errors out of handler assertions.
func (c *Client) jsonRequest(method, target string, value any) *Response {
	c.t.Helper()
	body, err := json.Marshal(value)
	if err != nil {
		c.t.Fatal("encode HTTP request as JSON")
	}
	return c.request(method, target, bytes.NewReader(body))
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

// RequireOK requires HTTP 200.
func (r *Response) RequireOK() *Response {
	r.t.Helper()
	return r.RequireStatus(http.StatusOK)
}

// RequireCreated requires HTTP 201.
func (r *Response) RequireCreated() *Response {
	r.t.Helper()
	return r.RequireStatus(http.StatusCreated)
}

// RequireNoContent requires HTTP 204.
func (r *Response) RequireNoContent() *Response {
	r.t.Helper()
	return r.RequireStatus(http.StatusNoContent)
}

// RequireUnauthorized requires HTTP 401.
func (r *Response) RequireUnauthorized() *Response {
	r.t.Helper()
	return r.RequireStatus(http.StatusUnauthorized)
}

// RequireForbidden requires HTTP 403.
func (r *Response) RequireForbidden() *Response {
	r.t.Helper()
	return r.RequireStatus(http.StatusForbidden)
}

// RequireNotFound requires HTTP 404.
func (r *Response) RequireNotFound() *Response {
	r.t.Helper()
	return r.RequireStatus(http.StatusNotFound)
}

// RequireUnprocessableEntity requires HTTP 422.
func (r *Response) RequireUnprocessableEntity() *Response {
	r.t.Helper()
	return r.RequireStatus(http.StatusUnprocessableEntity)
}

// RequireValidationError checks the 422 response returned by web.BindValid.
// Each requested field must have a nonempty error code. Extra fields are allowed.
func (r *Response) RequireValidationError(field string, others ...string) *Response {
	r.t.Helper()
	var result struct {
		Code   string            `json:"error"`
		Fields map[string]string `json:"fields"`
	}
	r.RequireUnprocessableEntity().RequireJSON(&result)
	if result.Code != "validation_failed" {
		r.t.Fatalf("%s response expected validation_failed", r.method)
	}
	for _, name := range append([]string{field}, others...) {
		if name == "" || result.Fields[name] == "" {
			r.t.Fatalf("%s response missing validation error for field %q", r.method, name)
		}
	}
	return r
}

// RequireHeader checks the first response header value without printing its contents.
func (r *Response) RequireHeader(key, want string) *Response {
	r.t.Helper()
	if values := r.header.Values(key); len(values) == 0 || values[0] != want {
		r.t.Fatalf("%s response header %q missing or different", r.method, key)
	}
	return r
}

// RequireJSONPath compares a dot-separated field or zero-based array index to
// the JSON encoding of want. Use RequireJSON for keys containing periods.
func (r *Response) RequireJSONPath(path string, want any) *Response {
	r.t.Helper()
	if r.truncated {
		r.t.Fatalf("%s response exceeded the %d byte capture limit", r.method, resultLimit)
	}
	actual, err := decodeValue(r.body)
	if err != nil {
		r.t.Fatalf("%s response is not a single JSON value", r.method)
	}
	for _, part := range strings.Split(path, ".") {
		var found bool
		switch v := actual.(type) {
		case map[string]any:
			actual, found = v[part]
		case []any:
			index, err := strconv.Atoi(part)
			if err == nil && index >= 0 && index < len(v) {
				actual, found = v[index], true
			}
		}
		if !found || part == "" {
			r.t.Fatalf("%s response JSON path %q missing", r.method, path)
		}
	}
	body, err := json.Marshal(want)
	if err != nil {
		r.t.Fatal("encode expected value as JSON")
	}
	expected, _ := decodeValue(body)
	if !reflect.DeepEqual(actual, expected) {
		r.t.Fatalf("%s response JSON path %q differs from expected value", r.method, path)
	}
	return r
}

// decodeValue preserves integers beyond the exact range of float64.
func decodeValue(body []byte) (any, error) {
	if !json.Valid(body) {
		return nil, fmt.Errorf("invalid JSON")
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	var value any
	err := decoder.Decode(&value)
	return value, err
}

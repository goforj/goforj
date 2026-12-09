package testhttp

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// TestClientRequests proves JSON encoding, cookies, context lifetime, and copied response data.
func TestClientRequests(t *testing.T) {
	var requestContext context.Context
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestContext = r.Context()
		if r.Context().Err() != nil {
			t.Fatal("request context already ended")
		}
		if r.URL.Path == "/create" {
			body, err := io.ReadAll(r.Body)
			if err != nil || string(body) != `{"title":"budget"}` || r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" {
				t.Fatalf("JSON request: %s %s %v", r.Method, body, err)
			}
			http.SetCookie(w, &http.Cookie{Name: "session", Value: "created", Path: "/", Secure: true})
			w.WriteHeader(http.StatusCreated)
			return
		}
		if r.URL.Query().Get("title") != "hello world" || r.Method != http.MethodGet {
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL)
		}
		cookie, err := r.Cookie("session")
		if err != nil || cookie.Value != "created" {
			t.Fatalf("cookie missing: %v", err)
		}
		w.Header().Set("X-Result", "original")
		_, _ = io.WriteString(w, `{"ok":true}`)
	})
	client := New(t, handler)
	client.PostJSON("/create", map[string]string{"title": "budget"}).RequireStatus(http.StatusCreated)
	if requestContext.Err() != context.Canceled {
		t.Fatal("request context remains live after dispatch")
	}
	response := client.Get("/read?title=hello%20world").RequireStatus(http.StatusOK)
	var result struct{ OK bool }
	if response.RequireJSON(&result) != response || !result.OK {
		t.Fatal("JSON result did not decode")
	}
	header := response.Header()
	header.Set("X-Result", "changed")
	body := response.Body()
	body[0] = '!'
	if response.Header().Get("X-Result") != "original" || !bytes.Equal(response.Body(), []byte(`{"ok":true}`)) || response.Truncated() {
		t.Fatal("response data was mutated through a returned copy")
	}
}

// TestClientCookieIsolation ensures each client starts with its own session.
func TestClientCookieIsolation(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(r.Cookies()) != 0 {
			t.Fatal("fresh client inherited cookies")
		}
		http.SetCookie(w, &http.Cookie{Name: "session", Value: "created"})
	})
	New(t, handler).Get("/")
	New(t, handler).Get("/")
}

// TestClientCaptureLimit preserves successful writes while limiting both writer interfaces.
func TestClientCaptureLimit(t *testing.T) {
	for _, stringWriter := range []bool{false, true} {
		for _, size := range []int{resultLimit, resultLimit + 1} {
			client := New(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusEarlyHints)
				w.WriteHeader(http.StatusAccepted)
				var n int
				var err error
				if stringWriter {
					n, err = io.WriteString(w, strings.Repeat("x", size))
				} else {
					n, err = w.Write(bytes.Repeat([]byte("x"), size))
				}
				if n != size || err != nil {
					t.Fatalf("handler write = %d, %v", n, err)
				}
			}))
			response := client.Get("/").RequireStatus(http.StatusAccepted)
			if len(response.Body()) != resultLimit || response.Truncated() != (size > resultLimit) {
				t.Fatalf("capture size %d: len=%d truncated=%t", size, len(response.Body()), response.Truncated())
			}
		}
	}
}

// TestClientFailures verifies fatal diagnostics without making the parent test fail.
func TestClientFailures(t *testing.T) {
	for _, test := range []struct{ name, diagnosis string }{
		{"absolute", "HTTP test requests require a local path beginning with /"},
		{"authority", "HTTP test requests require a local path beginning with /"},
		{"relative", "HTTP test requests require a local path beginning with /"},
		{"invalid", "HTTP test requests require a local path beginning with /"},
		{"whitespace", "HTTP test request paths and queries must escape whitespace"},
		{"encoding", "encode HTTP request as JSON"},
		{"ended", "HTTP test request started after the test context ended"},
		{"status", "GET response status: got 200, want 201"},
		{"decoding", "GET response could not be decoded as *map[string]string"},
		{"truncated", "GET response exceeded the 1048576 byte capture limit"},
	} {
		t.Run(test.name, func(t *testing.T) {
			cmd := exec.Command(os.Args[0], "-test.run=^TestClientFailureFixture$")
			cmd.Env = append(os.Environ(), "TESTHTTP_FAILURE="+test.name)
			output, err := cmd.CombinedOutput()
			if err == nil || !strings.Contains(string(output), test.diagnosis) || strings.Contains(string(output), "private-secret") || strings.Contains(string(output), "panic:") {
				t.Fatalf("unexpected failure result %v:\n%s", err, output)
			}
		})
	}
}

// endedTest supplies an ended test context to exercise the dispatch lifetime check.
type endedTest struct {
	testing.TB
	ctx context.Context
}

// Context returns the canceled context used by the failure fixture.
func (t endedTest) Context() context.Context { return t.ctx }

// TestClientFailureFixture runs only in subprocesses so Fatal can retain normal testing semantics.
func TestClientFailureFixture(t *testing.T) {
	failure := os.Getenv("TESTHTTP_FAILURE")
	if failure == "" {
		t.Skip("run by TestClientFailures")
	}
	client := New(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Private", "private-secret")
		if failure == "truncated" {
			_, _ = io.WriteString(w, strings.Repeat("x", resultLimit+1))
			return
		}
		_, _ = io.WriteString(w, "private-secret")
	}))
	switch failure {
	case "absolute":
		client.Get("https://private-secret.test/")
	case "authority":
		client.Get("//private-secret.test/")
	case "relative":
		client.Get("private-secret")
	case "invalid":
		client.Get("/%private-secret")
	case "whitespace":
		client.Get("/private-secret hello")
	case "encoding":
		client.PostJSON("/", make(chan string))
	case "ended":
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		New(endedTest{TB: t, ctx: ctx}, client.handler).Get("/")
	case "status":
		client.Get("/private-secret").RequireStatus(http.StatusCreated)
	case "decoding", "truncated":
		var value map[string]string
		client.Get("/private-secret").RequireJSON(&value)
	default:
		t.Fatalf("unknown failure fixture %q", failure)
	}
}

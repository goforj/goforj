package otlp

import (
	"compress/gzip"
	"context"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/sdk/log"
	"go.opentelemetry.io/otel/sdk/trace"
	logs "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	traces "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/protobuf/proto"
)

// cleanEnv prevents tests from exporting to developer-configured collectors.
func cleanEnv(t *testing.T) {
	t.Helper()
	for _, signal := range []string{"", "LOGS_", "TRACES_"} {
		for _, key := range []string{"PROTOCOL", "INSECURE", "ENDPOINT", "HEADERS", "TIMEOUT", "COMPRESSION", "CERTIFICATE", "CLIENT_CERTIFICATE", "CLIENT_KEY"} {
			t.Setenv("OTEL_EXPORTER_OTLP_"+signal+key, "")
		}
	}
}

// TestHTTPSettings checks each signal with a real TLS receiver and gzip.
func TestHTTPSettings(t *testing.T) {
	cleanEnv(t)
	var count atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		if r.Method != "POST" || r.Header.Get("Content-Type") != "application/x-protobuf" || r.Header.Get("Content-Encoding") != "gzip" {
			t.Error("wrong request metadata")
		}
		reader, err := gzip.NewReader(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		defer reader.Close()
		data, err := io.ReadAll(reader)
		if err != nil {
			t.Error(err)
			return
		}
		switch r.URL.RequestURI() {
		case "/base/v1/traces?x=1":
			var req traces.ExportTraceServiceRequest
			if r.Header.Get("X-Auth") != "aa+b,c" || proto.Unmarshal(data, &req) != nil || len(req.ResourceSpans) != 1 {
				t.Error("trace headers or payload")
			}
		case "/custom":
			var req logs.ExportLogsServiceRequest
			if r.Header.Get("X-Auth") != "logs" || proto.Unmarshal(data, &req) != nil || len(req.ResourceLogs) != 1 {
				t.Error("log headers or payload")
			}
		default:
			t.Errorf("unexpected endpoint %s", r.URL)
		}
	}))
	defer srv.Close()
	ca := t.TempDir() + "/test.crt"
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OTEL_EXPORTER_OTLP_CERTIFICATE", ca)
	// An explicit TLS requirement must win even if the base URL says HTTP.
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", strings.Replace(srv.URL, "https:", "http:", 1)+"/base/?x=1")
	t.Setenv("OTEL_EXPORTER_OTLP_INSECURE", "true")
	t.Setenv("OTEL_EXPORTER_OTLP_TRACES_INSECURE", "false")
	t.Setenv("OTEL_EXPORTER_OTLP_LOGS_ENDPOINT", srv.URL+"/custom")
	t.Setenv("OTEL_EXPORTER_OTLP_HEADERS", "X-Auth=aa+b%2Cc")
	t.Setenv("OTEL_EXPORTER_OTLP_LOGS_HEADERS", "X-Auth=logs")
	t.Setenv("OTEL_EXPORTER_OTLP_COMPRESSION", "gzip")
	ctx := t.Context()
	tr, err := NewTraceExporter(ctx, WithFallbackEndpoint("http://unused.invalid"))
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Shutdown(ctx)
	if err := tr.ExportSpans(ctx, []trace.ReadOnlySpan{sampleSpan().Snapshot()}); err != nil {
		t.Fatal(err)
	}
	l, err := NewLogExporter(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Export(ctx, []log.Record{{}}); err != nil {
		t.Fatal(err)
	}
	if l.Export(ctx, nil) != nil || l.ForceFlush(ctx) != nil || count.Load() != 2 {
		t.Fatal("unexpected extra request")
	}
	if l.Shutdown(ctx) != nil || l.Shutdown(ctx) != nil || l.ForceFlush(ctx) != nil || !errors.Is(l.Export(ctx, nil), log.ErrExporterShutdown) {
		t.Fatal("log lifecycle")
	}
}

// TestInvalidConfiguration checks startup errors without leaking credentials.
func TestInvalidConfiguration(t *testing.T) {
	cleanEnv(t)
	for k, v := range map[string]string{"INSECURE": "secret", "ENDPOINT": "http://secret/%zz", "PROTOCOL": "secret", "TIMEOUT": "secret", "COMPRESSION": "secret", "CERTIFICATE": "secret", "CLIENT_CERTIFICATE": "secret", "CLIENT_KEY": "secret", "HEADERS": "X=secret%0d%0a"} {
		t.Run(k, func(t *testing.T) {
			t.Setenv("OTEL_EXPORTER_OTLP_"+k, v)
			if e, err := NewTraceExporter(t.Context()); e != nil || err == nil || strings.Contains(err.Error(), "secret") {
				t.Fatalf("unexpected trace configuration result %v", err)
			}
			if e, err := NewLogExporter(t.Context()); e != nil || err == nil || strings.Contains(err.Error(), "secret") {
				t.Fatalf("unexpected log configuration result %v", err)
			}
		})
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := NewTraceExporter(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

// TestGRPCSelection ensures a missing transport never falls back to HTTP.
func TestGRPCSelection(t *testing.T) {
	cleanEnv(t)
	t.Setenv("OTEL_EXPORTER_OTLP_PROTOCOL", "grpc")
	ctx := t.Context()
	base := WithFallbackEndpoint("http://127.0.0.1:4317")
	tr, err := NewTraceExporter(ctx, base)
	l, logErr := NewLogExporter(ctx, base)
	if !GRPCEnabled {
		if !errors.Is(err, ErrGRPCDisabled) || !errors.Is(logErr, ErrGRPCDisabled) {
			t.Fatal(err, logErr)
		}
		return
	}
	if err != nil || logErr != nil {
		t.Fatal(err, logErr)
	}
	tr.Shutdown(ctx)
	l.Shutdown(ctx)
}

// TestHTTPRetry checks the retry table, redaction and optional Retry-After.
func TestHTTPRetry(t *testing.T) {
	cleanEnv(t)
	var requests atomic.Int32
	var code atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) > 1 {
			return
		}
		w.Header().Set("Location", "/redirected")
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(int(code.Load()))
		io.WriteString(w, "secret")
	}))
	defer srv.Close()
	e, err := newHTTP("LOGS", srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Shutdown(t.Context())
	for _, status := range []int{302, 400, 401, 429, 500, 502, 503, 504} {
		code.Store(int32(status))
		requests.Store(0)
		retry, after, err := e.post(t.Context(), []byte{1})
		want := status == 429 || status == 502 || status == 503 || status == 504
		var rejected *HTTPError
		if retry != want || want && after != time.Minute || !errors.As(err, &rejected) || rejected.StatusCode != status || strings.Contains(err.Error(), "secret") || rejected.ResponseBody() != "secret" || requests.Load() != 1 {
			t.Fatal(status, retry, after, err)
		}
	}
	requests.Store(0)
	if err := e.send(t.Context(), []byte{1}); err == nil || requests.Load() != 1 {
		t.Fatal("retry exceeded budget")
	}
	if retryAfter(time.Now().Add(time.Minute).UTC().Format(http.TimeFormat)) <= 0 || retryAfter("bad") != 0 {
		t.Fatal("Retry-After")
	}
}

// TestRetryAndPartialSuccess verifies only the transient rejection is replayed.
func TestRetryAndPartialSuccess(t *testing.T) {
	cleanEnv(t)
	var requests atomic.Int32
	previous := otel.GetErrorHandler()
	defer otel.SetErrorHandler(previous)
	var diagnostic error
	otel.SetErrorHandler(otel.ErrorHandlerFunc(func(err error) { diagnostic = err }))
	data, err := proto.Marshal(&logs.ExportLogsServiceResponse{PartialSuccess: &logs.ExportLogsPartialSuccess{RejectedLogRecords: 2, ErrorMessage: "secret"}})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 1 {
			w.WriteHeader(503)
			return
		}
		w.Write(data)
	}))
	defer srv.Close()
	e, err := NewLogExporter(t.Context(), WithFallbackEndpoint(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	defer e.Shutdown(t.Context())
	if err := e.Export(t.Context(), []log.Record{{}}); err != nil || requests.Load() != 2 || diagnostic == nil || strings.Contains(diagnostic.Error(), "secret") || !strings.Contains(diagnostic.Error(), "2 rejected") {
		t.Fatal(err, diagnostic, requests.Load())
	}
	for _, invalid := range [][]byte{{0xff}, {8, 1}, {10, 1, 0xff}, {10, 2, 10, 0}, {10, 2, 16, 0}} {
		if !errors.Is(checkResponse(invalid), errResponse) {
			t.Fatal(invalid)
		}
	}
}

// TestShutdownCancelsExport checks that a slow receiver cannot hold a worker after shutdown.
func TestShutdownCancelsExport(t *testing.T) {
	cleanEnv(t)
	started := make(chan struct{})
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { close(started); <-release }))
	defer srv.Close()
	defer close(release)
	e, err := NewLogExporter(t.Context(), WithFallbackEndpoint(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- e.Export(t.Context(), []log.Record{{}}) }()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("request missing")
	}
	if err := e.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("worker remained blocked")
	}
}

// TestDeliveryFailures keeps timeouts and transport diagnostics safe for automatic logging.
func TestDeliveryFailures(t *testing.T) {
	cleanEnv(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	e, err := newHTTP("LOGS", "")
	if err != nil {
		t.Fatal(err)
	}
	defer e.Shutdown(t.Context())
	if e.endpoint != "https://localhost:4318/v1/logs" {
		t.Fatal(e.endpoint)
	}
	if !errors.Is(e.Export(ctx, nil), context.Canceled) || !errors.Is(e.ExportSpans(ctx, nil), context.Canceled) {
		t.Fatal("ignored cancellation")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(make([]byte, 65537)) }))
	defer srv.Close()
	t.Setenv("OTEL_EXPORTER_OTLP_TIMEOUT", "123")
	tr, err := newHTTP("TRACES", srv.URL+"/secret")
	if err != nil {
		t.Fatal(err)
	}
	if tr.timeout != 123*time.Millisecond {
		t.Fatal(tr.timeout)
	}
	if _, _, err := tr.post(t.Context(), []byte{1}); err == nil {
		t.Fatal("accepted oversized response")
	}
	tr.client.CloseIdleConnections()
	// A closed httptest listener can reuse a stale connection or an ephemeral port.
	tr.client.Transport = &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
		return nil, syscall.ECONNREFUSED
	}}
	retry, _, err := tr.post(t.Context(), []byte{1})
	if retry || !IsUnavailable(err) || strings.Contains(err.Error(), "secret") {
		t.Fatal("unsafe or unclassified network error")
	}
	tr.Shutdown(t.Context())
	if tr.ExportSpans(t.Context(), nil) == nil {
		t.Fatal("export accepted after shutdown")
	}
}

// TestOfflineCollector avoids sleeping through the retry budget when local services are down.
func TestOfflineCollector(t *testing.T) {
	cleanEnv(t)
	for _, signal := range []string{"TRACES", "LOGS"} {
		for _, key := range []string{"", "ENDPOINT", signal + "_ENDPOINT"} {
			t.Run(signal+"/"+key, func(t *testing.T) {
				if key != "" {
					t.Setenv("OTEL_EXPORTER_OTLP_"+key, "http://explicit.example")
				}
				e, err := newHTTP(signal, "http://local.example")
				if err != nil {
					t.Fatal(err)
				}
				defer e.Shutdown(t.Context())
				var calls atomic.Int32
				e.client.Transport = &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
					if calls.Add(1) > 1 {
						return nil, errors.New("unexpected second dial")
					}
					return nil, syscall.ECONNREFUSED
				}}
				if key == "" {
					err = e.send(t.Context(), []byte{1})
					if !errors.Is(err, syscall.ECONNREFUSED) || calls.Load() != 1 {
						t.Fatalf("fallback dialed %d times, got %v", calls.Load(), err)
					}
					return
				}
				retry, _, err := e.post(t.Context(), []byte{1})
				if !retry || !errors.Is(err, syscall.ECONNREFUSED) {
					t.Fatal("explicit destination lost retry policy")
				}
			})
		}
	}
}

// TestCollectorTransport covers shared settings, signal overrides and local fallback URLs.
func TestCollectorTransport(t *testing.T) {
	cleanEnv(t)
	for _, signal := range []string{"TRACES", "LOGS"} {
		for _, tc := range []struct{ name, raw, shared, override, scheme string }{
			{"default", "", "", "", "https"},
			{"insecure default", "", "true", "", "http"},
			{"local fallback", "http://localhost:14318", "", "", "http"},
			{"secure shared", "http://collector:4318", "false", "", "https"},
			{"secure override", "http://collector:4318", "true", "false", "https"},
			{"plaintext override", "http://collector:4318", "false", "true", "http"},
			{"preserve HTTPS", "https://collector:4318", "true", "", "https"},
		} {
			t.Run(signal+"/"+tc.name, func(t *testing.T) {
				t.Setenv("OTEL_EXPORTER_OTLP_INSECURE", tc.shared)
				t.Setenv("OTEL_EXPORTER_OTLP_"+signal+"_INSECURE", tc.override)
				u, err := collectorURL(signal, tc.raw)
				if err != nil || u.Scheme != tc.scheme {
					t.Fatalf("got %v, %v, want %s", u, err, tc.scheme)
				}
			})
		}
	}
}

// TestRejectPlaintextCredentials prevents accidental cleartext delivery before loading a key.
func TestRejectPlaintextCredentials(t *testing.T) {
	cleanEnv(t)
	for _, signal := range []string{"TRACES", "LOGS"} {
		for _, key := range []string{"CERTIFICATE", "CLIENT_CERTIFICATE", "CLIENT_KEY"} {
			for _, prefix := range []string{"", signal + "_"} {
				t.Run(signal+"/"+prefix+key, func(t *testing.T) {
					t.Setenv("OTEL_EXPORTER_OTLP_"+prefix+key, "secret-path")
					t.Setenv("OTEL_EXPORTER_OTLP_"+signal+"_ENDPOINT", "http://collector:4318")
					e, err := newHTTP(signal, "")
					if e != nil || err == nil || err.Error() != "OTLP certificates and keys require HTTPS" {
						t.Fatalf("unexpected configuration result %v", err)
					}
				})
			}
		}
	}
}

// sizeTransport records whether an oversized export reached the network boundary.
type sizeTransport struct{ calls int }

// RoundTrip avoids transferring a full limit-sized test body over loopback.
func (s *sizeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	s.calls++
	req.Body.Close()
	return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
}

// TestRequestSizeLimit checks the exact wire limit before gzip and retries.
func TestRequestSizeLimit(t *testing.T) {
	cleanEnv(t)
	body := make([]byte, (64<<20)+1)
	for _, signal := range []string{"LOGS", "TRACES"} {
		e, err := newHTTP(signal, "")
		if err != nil {
			t.Fatal(err)
		}
		transport := new(sizeTransport)
		e.client.Transport = transport
		if err = e.send(t.Context(), body[:len(body)-1]); err != nil || transport.calls != 1 {
			t.Fatalf("limit-sized %s request failed: %v", signal, err)
		}
		for _, encoding := range []string{"", "gzip"} {
			e.headers.Set("Content-Encoding", encoding)
			if err = e.send(t.Context(), body); !errors.Is(err, errRequestTooLarge) || transport.calls != 1 {
				t.Fatalf("oversized %s %s request: %v, calls=%d", signal, encoding, err, transport.calls)
			}
		}
		e.Shutdown(t.Context())
	}
}

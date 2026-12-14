package otlp

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/http/httpguts"
)

// maxRequestSize limits the serialized protobuf payload before compression.
const maxRequestSize = 64 << 20

var errRequestTooLarge = errors.New("OTLP request exceeds 64 MiB before compression")

// exporter owns a single signal destination and an independent connection pool.
type exporter struct {
	client   *http.Client
	endpoint string
	fallback bool
	headers  http.Header
	timeout  time.Duration
	lifetime context.Context
	stop     context.CancelFunc
}

// newHTTP gives each exporter its own connection pool and shutdown boundary.
func newHTTP(signal, base string) (*exporter, error) {
	raw := strings.TrimSpace(os.Getenv("OTEL_EXPORTER_OTLP_" + signal + "_ENDPOINT"))
	specific := raw != ""
	if !specific {
		raw = setting(signal, "ENDPOINT")
	}
	fallback := raw == "" && base != ""
	if fallback {
		raw = base
	}
	u, err := collectorURL(signal, raw)
	if err != nil {
		return nil, err
	}
	if !specific {
		u = u.JoinPath("v1", strings.ToLower(signal))
	}
	timeout := 10 * time.Second
	if s := setting(signal, "TIMEOUT"); s != "" {
		ms, err := strconv.ParseUint(s, 10, 63)
		if err != nil || ms == 0 || ms > uint64((1<<63-1)/time.Millisecond) {
			return nil, errors.New("invalid OTLP timeout in milliseconds")
		}
		timeout = time.Duration(ms) * time.Millisecond
	}
	headers := make(http.Header)
	if raw := setting(signal, "HEADERS"); raw != "" {
		for pair := range strings.SplitSeq(raw, ",") {
			k, v, ok := strings.Cut(pair, "=")
			k = strings.TrimSpace(k)
			v, err = url.PathUnescape(strings.TrimSpace(v))
			if !ok || err != nil || !httpguts.ValidHeaderFieldName(k) || !httpguts.ValidHeaderFieldValue(v) {
				return nil, errors.New("invalid OTLP headers")
			}
			headers.Set(k, v)
		}
	}
	headers.Set("Content-Type", "application/x-protobuf")
	headers.Del("Content-Encoding")
	switch setting(signal, "COMPRESSION") {
	case "", "none":
	case "gzip":
		headers.Set("Content-Encoding", "gzip")
	default:
		return nil, errors.New("unsupported OTLP compression")
	}
	tc, err := credentials(signal)
	if err != nil {
		return nil, err
	}
	transport := &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		ForceAttemptHTTP2:   true,
		TLSClientConfig:     tc,
		IdleConnTimeout:     90 * time.Second,
		TLSHandshakeTimeout: 10 * time.Second,
		DialContext:         (&net.Dialer{Timeout: timeout, KeepAlive: 30 * time.Second}).DialContext,
	}
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	lifetime, stop := context.WithCancel(context.Background())
	return &exporter{
		client: client, endpoint: u.String(), fallback: fallback,
		headers: headers, timeout: timeout, lifetime: lifetime, stop: stop,
	}, nil
}

// collectorURL allows plaintext only for HTTP destinations or an explicit
// insecure default. A shared insecure setting must never downgrade an HTTPS URL.
func collectorURL(signal, raw string) (*url.URL, error) {
	flag := setting(signal, "INSECURE")
	var insecure bool
	if flag != "" {
		var err error
		insecure, err = strconv.ParseBool(flag)
		if err != nil {
			return nil, errors.New("OTLP insecure setting must be a boolean")
		}
	}
	if raw == "" {
		raw = "https://localhost:4318"
		if insecure {
			raw = "http://localhost:4318"
		}
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || u.Fragment != "" {
		return nil, errors.New("invalid OTLP HTTP endpoint")
	}
	if flag != "" && !insecure {
		u.Scheme = "https"
	}
	if u.Scheme == "http" && (setting(signal, "CERTIFICATE") != "" || setting(signal, "CLIENT_CERTIFICATE") != "" || setting(signal, "CLIENT_KEY") != "") {
		return nil, errors.New("OTLP certificates and keys require HTTPS")
	}
	return u, nil
}

// credentials prevents misconfigured mTLS destinations from silently using default credentials.
func credentials(signal string) (*tls.Config, error) {
	c := &tls.Config{MinVersion: tls.VersionTLS12}
	if file := setting(signal, "CERTIFICATE"); file != "" {
		data, err := os.ReadFile(file)
		c.RootCAs = x509.NewCertPool()
		if err != nil || !c.RootCAs.AppendCertsFromPEM(data) {
			return nil, errors.New("invalid OTLP CA certificate")
		}
	}
	cert, key := setting(signal, "CLIENT_CERTIFICATE"), setting(signal, "CLIENT_KEY")
	if cert != "" || key != "" {
		pair, err := tls.LoadX509KeyPair(cert, key)
		if err != nil {
			return nil, errors.New("invalid OTLP client certificate or key")
		}
		c.Certificates = []tls.Certificate{pair}
	}
	return c, nil
}

// send bounds all attempts by one deadline and never retries a partial acceptance.
func (e *exporter) send(parent context.Context, body []byte) error {
	if e.lifetime.Err() != nil {
		return errors.New("OTLP exporter is shut down")
	}
	if len(body) == 0 {
		return nil
	}
	if len(body) > maxRequestSize {
		return errRequestTooLarge
	}
	ctx, cancel := context.WithTimeout(parent, e.timeout)
	defer cancel()
	detach := context.AfterFunc(e.lifetime, cancel)
	defer detach()
	if e.headers.Get("Content-Encoding") == "gzip" {
		var buf bytes.Buffer
		w := gzip.NewWriter(&buf)
		_, _ = w.Write(body)
		_ = w.Close()
		body = buf.Bytes()
	}
	for delay := 200 * time.Millisecond; ; delay = min(2*delay, 5*time.Second) {
		retry, after, err := e.post(ctx, body)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !retry {
			return err
		}
		wait := max(after, delay/2+rand.N(delay))
		if deadline, _ := ctx.Deadline(); time.Until(deadline) <= wait {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
}

// transportError preserves network errors for errors.Is without logging URLs.
type transportError struct{ cause error }

// Error keeps endpoint credentials out of SDK diagnostics.
func (transportError) Error() string { return "OTLP connection failed" }

// Unwrap supports classifying local Collector startup failures.
func (e transportError) Unwrap() error { return e.cause }

// post follows the OTLP/HTTP retry table and limits untrusted response data.
func (e *exporter) post(ctx context.Context, body []byte) (bool, time.Duration, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.endpoint, bytes.NewReader(body))
	if err != nil {
		return false, 0, errors.New("invalid OTLP request")
	}
	req.Header = e.headers.Clone()
	resp, err := e.client.Do(req)
	if err != nil {
		// A missing local Collector should not hold short-lived commands open.
		// The SDK will try the next batch when the Collector becomes available.
		if e.fallback && IsUnavailable(err) {
			return false, 0, transportError{err}
		}
		var network net.Error
		retry := IsUnavailable(err) || errors.Is(err, io.ErrUnexpectedEOF) || (errors.As(err, &network) && network.Timeout())
		return retry, 0, transportError{err}
	}
	defer resp.Body.Close()
	const limit = 64 << 10
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if resp.StatusCode == http.StatusOK {
		if err != nil || len(data) > limit {
			return false, 0, errors.New("invalid OTLP response body")
		}
		return false, 0, checkResponse(data)
	}
	rejection := &HTTPError{StatusCode: resp.StatusCode, body: string(data[:min(len(data), limit)])}
	switch resp.StatusCode {
	case http.StatusTooManyRequests, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true, retryAfter(resp.Header.Get("Retry-After")), rejection
	default:
		return false, 0, rejection
	}
}

// retryAfter accepts both HTTP dates and delta seconds.
func retryAfter(raw string) time.Duration {
	if seconds, err := strconv.ParseUint(raw, 10, 32); err == nil {
		return time.Duration(seconds) * time.Second
	}
	if at, err := http.ParseTime(raw); err == nil {
		return time.Until(at)
	}
	return 0
}

// HTTPError describes a rejected export without printing sensitive response data.
type HTTPError struct {
	// StatusCode is the status returned by the Collector.
	StatusCode int
	body       string
}

// Error omits credentials that a Collector may echo in its response.
func (e *HTTPError) Error() string {
	return fmt.Sprintf("OTLP collector returned HTTP %d", e.StatusCode)
}

// ResponseBody returns up to 64 KiB for explicit inspection. It may contain secrets.
func (e *HTTPError) ResponseBody() string { return e.body }

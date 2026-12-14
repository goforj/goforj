// Package otlp exports OpenTelemetry SDK traces and logs over HTTP/protobuf.
// The SDK owns batching and sampling. Build with -tags otlpgrpc to also
// support the official gRPC exporters.
package otlp

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"strings"
	"syscall"

	"go.opentelemetry.io/otel/sdk/log"
	"go.opentelemetry.io/otel/sdk/trace"
)

// ErrGRPCDisabled indicates that an explicit gRPC destination needs a different build.
var ErrGRPCDisabled = errors.New("OTLP gRPC requires building with -tags otlpgrpc")

// Option configures a trace or log exporter.
type Option func(*config)

// config holds caller-supplied defaults before resolving signal overrides.
type config struct{ fallback string }

// WithFallbackEndpoint sets the base URL when neither OTLP endpoint is configured.
// HTTP exports fail fast if the fallback Collector is unavailable during local startup.
func WithFallbackEndpoint(base string) Option {
	return func(c *config) { c.fallback = base }
}

// setting gives signal-specific configuration precedence over shared settings.
func setting(signal, key string) string {
	if v := strings.TrimSpace(os.Getenv("OTEL_EXPORTER_OTLP_" + signal + "_" + key)); v != "" {
		return v
	}
	return strings.TrimSpace(os.Getenv("OTEL_EXPORTER_OTLP_" + key))
}

// configure keeps explicit destinations authoritative over local discovery.
func configure(ctx context.Context, signal string, opts []Option) (string, string, error) {
	if err := ctx.Err(); err != nil {
		return "", "", err
	}
	var c config
	for _, opt := range opts {
		opt(&c)
	}
	if setting(signal, "ENDPOINT") != "" {
		c.fallback = ""
	}
	protocol := setting(signal, "PROTOCOL")
	switch protocol {
	case "", "http/protobuf", "grpc":
		return protocol, c.fallback, nil
	default:
		return "", "", errors.New("unsupported OTLP protocol, use http/protobuf or grpc")
	}
}

// NewTraceExporter reads OTEL_EXPORTER_OTLP settings and their TRACES overrides.
func NewTraceExporter(ctx context.Context, opts ...Option) (trace.SpanExporter, error) {
	protocol, base, err := configure(ctx, "TRACES", opts)
	if err != nil {
		return nil, err
	}
	if protocol == "grpc" {
		return grpcTraces(ctx, base)
	}
	e, err := newHTTP("TRACES", base)
	if err != nil {
		return nil, err
	}
	return e, nil
}

// NewLogExporter reads OTEL_EXPORTER_OTLP settings and their LOGS overrides.
func NewLogExporter(ctx context.Context, opts ...Option) (log.Exporter, error) {
	protocol, base, err := configure(ctx, "LOGS", opts)
	if err != nil {
		return nil, err
	}
	if protocol == "grpc" {
		return grpcLogs(ctx, base)
	}
	e, err := newHTTP("LOGS", base)
	if err != nil {
		return nil, err
	}
	return e, nil
}

// IsUnavailable identifies connection errors during local Collector startup.
func IsUnavailable(err error) bool {
	var dns *net.DNSError
	return errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, io.EOF) || errors.As(err, &dns) || grpcUnavailable(err)
}

// ExportSpans encodes the batch before the SDK releases its snapshots.
func (e *exporter) ExportSpans(ctx context.Context, spans []trace.ReadOnlySpan) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var b batch
	for _, s := range spans {
		b.span(s)
	}
	return e.send(ctx, b.finish())
}

// Export delivers records synchronously so no SDK-owned buffers escape.
func (e *exporter) Export(ctx context.Context, records []log.Record) error {
	if e.lifetime.Err() != nil {
		return log.ErrExporterShutdown
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	var b batch
	for i := range records {
		b.record(&records[i])
	}
	return e.send(ctx, b.finish())
}

// ForceFlush has no work because only the SDK buffers records.
func (e *exporter) ForceFlush(ctx context.Context) error {
	if e.lifetime.Err() != nil {
		return nil
	}
	return ctx.Err()
}

// Shutdown cancels outstanding requests and releases this exporter's connections.
func (e *exporter) Shutdown(ctx context.Context) error {
	if e.lifetime.Err() != nil {
		return nil
	}
	e.stop()
	e.client.CloseIdleConnections()
	return ctx.Err()
}

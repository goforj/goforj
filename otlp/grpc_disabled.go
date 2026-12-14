//go:build !otlpgrpc

package otlp

import (
	"context"

	"go.opentelemetry.io/otel/sdk/log"
	"go.opentelemetry.io/otel/sdk/trace"
)

// GRPCEnabled reports whether this binary includes the gRPC transport.
const GRPCEnabled = false

// grpcTraces prevents sending explicitly configured gRPC data over HTTP.
func grpcTraces(context.Context, string) (trace.SpanExporter, error) { return nil, ErrGRPCDisabled }

// grpcLogs prevents sending explicitly configured gRPC data over HTTP.
func grpcLogs(context.Context, string) (log.Exporter, error) { return nil, ErrGRPCDisabled }

// grpcUnavailable keeps gRPC status decoding out of HTTP-only binaries.
func grpcUnavailable(error) bool { return false }

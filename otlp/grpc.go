//go:build otlpgrpc

package otlp

import (
	"context"

	"go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploggrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/sdk/log"
	"go.opentelemetry.io/otel/sdk/trace"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// GRPCEnabled reports whether this binary includes the gRPC transport.
const GRPCEnabled = true

// grpcTraces leaves explicit endpoint configuration to the SDK.
func grpcTraces(ctx context.Context, base string) (trace.SpanExporter, error) {
	if base != "" {
		return otlptracegrpc.New(ctx, otlptracegrpc.WithEndpointURL(base))
	}
	return otlptracegrpc.New(ctx)
}

// grpcLogs leaves explicit endpoint configuration to the SDK.
func grpcLogs(ctx context.Context, base string) (log.Exporter, error) {
	if base != "" {
		return otlploggrpc.New(ctx, otlploggrpc.WithEndpointURL(base))
	}
	return otlploggrpc.New(ctx)
}

// grpcUnavailable distinguishes an offline Collector from a rejected request.
func grpcUnavailable(err error) bool { return status.Code(err) == codes.Unavailable }

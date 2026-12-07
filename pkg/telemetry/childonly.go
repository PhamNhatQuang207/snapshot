package telemetry

import (
	"context"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/embedded"
)

// ChildSpansOnly is a TracerProvider for client libraries (AWS SDK, Redis) that records a span
// only when the call is part of an existing trace. Calls made outside any request or message,
// such as the SQS long poll or the Redis ping behind /readyz, would otherwise each become a
// one-span trace and bury the real ones in Tempo.
func ChildSpansOnly() trace.TracerProvider { return childOnlyProvider{} }

type childOnlyProvider struct{ embedded.TracerProvider }

func (childOnlyProvider) Tracer(name string, opts ...trace.TracerOption) trace.Tracer {
	return childOnlyTracer{name: name, opts: opts}
}

type childOnlyTracer struct {
	embedded.Tracer
	name string
	opts []trace.TracerOption
}

func (t childOnlyTracer) Start(ctx context.Context, spanName string, opts ...trace.SpanStartOption) (context.Context, trace.Span) {
	if !trace.SpanContextFromContext(ctx).IsValid() {
		return ctx, trace.SpanFromContext(ctx) // a no-op span: nothing is recorded or exported
	}
	// Looked up on every call, so the real provider installed by Setup is always used.
	return otel.GetTracerProvider().Tracer(t.name, t.opts...).Start(ctx, spanName, opts...)
}

package feed

import (
	"context"
	"testing"

	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func useTestTracer(t *testing.T) *tracetest.SpanRecorder {
	t.Helper()
	prev := otel.GetTracerProvider()
	rec := tracetest.NewSpanRecorder()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec)))
	t.Cleanup(func() { otel.SetTracerProvider(prev) })
	return rec
}

// /readyz is not traced, but it pings Redis (every few seconds, from kubelet and the ALB). That
// ping must not start a trace of its own. No Redis is needed: the span would start before the
// connection fails.
func TestRedisPingOutsideATraceRecordsNoSpans(t *testing.T) {
	rec := useTestTracer(t)
	store := NewRedisStore("127.0.0.1:1", false)
	t.Cleanup(func() { _ = store.Close() })

	_ = store.Ping(context.Background())
	if n := len(rec.Ended()); n != 0 {
		t.Fatalf("got %d spans for a ping outside any trace, want 0", n)
	}

	ctx, parent := otel.Tracer("test").Start(context.Background(), "post.created process")
	_ = store.Ping(ctx)
	parent.End()
	found := false
	for _, s := range rec.Ended() {
		if s.Name() == "ping" && s.Parent().SpanID() == parent.SpanContext().SpanID() {
			found = true
		}
	}
	if !found {
		t.Fatalf("Redis commands inside a trace must still be traced; spans: %d", len(rec.Ended()))
	}
}

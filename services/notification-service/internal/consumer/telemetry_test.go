package consumer

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/PhamNhatQuang207/snapshot/pkg/telemetry"
	"github.com/aws/aws-sdk-go-v2/service/sqs/types"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

// useTestTelemetry records spans and metrics in memory for one test.
func useTestTelemetry(t *testing.T) (*tracetest.SpanRecorder, *sdkmetric.ManualReader) {
	t.Helper()
	prevTP, prevMP, prevProp := otel.GetTracerProvider(), otel.GetMeterProvider(), otel.GetTextMapPropagator()
	rec := tracetest.NewSpanRecorder()
	reader := sdkmetric.NewManualReader()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec)))
	otel.SetMeterProvider(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)))
	otel.SetTextMapPropagator(propagation.TraceContext{})
	t.Cleanup(func() {
		otel.SetTracerProvider(prevTP)
		otel.SetMeterProvider(prevMP)
		otel.SetTextMapPropagator(prevProp)
	})
	return rec, reader
}

// sqsAttrs returns the message attributes a traced publish of ctx would deliver to SQS.
func sqsAttrs(ctx context.Context) map[string]types.MessageAttributeValue {
	attrs := map[string]types.MessageAttributeValue{}
	for k, v := range telemetry.Carrier(ctx) {
		v := v
		attrs[k] = types.MessageAttributeValue{DataType: strPtr("String"), StringValue: &v}
	}
	return attrs
}

func strPtr(s string) *string { return &s }

func TestConsumerRequestsMessageAttributes(t *testing.T) {
	client := newFakeSQS(receiveResult{body: testBody})
	_, stop := start(t, client, func(context.Context, []byte) error { return nil }, discardLogger())
	wait(t, client.idle, "the message to be handled")
	stop()
	if got := client.receives[0].MessageAttributeNames; !slices.Equal(got, []string{"All"}) {
		t.Errorf("MessageAttributeNames = %v, want [All] (otherwise SQS drops traceparent)", got)
	}
}

func TestConsumerContinuesTrace(t *testing.T) {
	rec, _ := useTestTelemetry(t)
	pubCtx, pubSpan := otel.Tracer("test").Start(context.Background(), "post.created publish")
	pubSpan.End()

	client := newFakeSQS(receiveResult{body: testBody, attrs: sqsAttrs(pubCtx)})
	var handlerSpan trace.SpanContext
	_, stop := start(t, client, func(ctx context.Context, _ []byte) error {
		handlerSpan = trace.SpanContextFromContext(ctx)
		return nil
	}, discardLogger())
	wait(t, client.idle, "the message to be handled")
	stop()

	if handlerSpan.TraceID() != pubSpan.SpanContext().TraceID() {
		t.Fatalf("handler trace = %s, want the publisher's %s", handlerSpan.TraceID(), pubSpan.SpanContext().TraceID())
	}
	span := findSpan(t, rec, handlerSpan.SpanID())
	if span.Name() != "post.created process" || span.SpanKind() != trace.SpanKindConsumer {
		t.Errorf("span = %q kind %v, want %q kind Consumer", span.Name(), span.SpanKind(), "post.created process")
	}
	if span.Parent().SpanID() != pubSpan.SpanContext().SpanID() {
		t.Errorf("parent = %s, want the publish span %s", span.Parent().SpanID(), pubSpan.SpanContext().SpanID())
	}
}

func TestConsumerWithoutTraceAttributes(t *testing.T) {
	rec, _ := useTestTelemetry(t)
	client := newFakeSQS(receiveResult{body: testBody})
	var handlerSpan trace.SpanContext
	_, stop := start(t, client, func(ctx context.Context, _ []byte) error {
		handlerSpan = trace.SpanContextFromContext(ctx)
		return nil
	}, discardLogger())
	wait(t, client.idle, "the message to be handled")
	stop()

	if !handlerSpan.IsValid() {
		t.Fatal("handler ran without a span")
	}
	if span := findSpan(t, rec, handlerSpan.SpanID()); span.Parent().IsValid() {
		t.Errorf("span has parent %v, want a new root trace", span.Parent())
	}
	if !slices.Equal(client.deleted, []string{"r1"}) {
		t.Errorf("deleted = %v, want [r1]", client.deleted)
	}
}

func TestConsumerCountsResults(t *testing.T) {
	rec, reader := useTestTelemetry(t)
	client := newFakeSQS(receiveResult{body: `{"type":"post.created"}`}, receiveResult{body: "bad"})
	_, stop := start(t, client, func(_ context.Context, body []byte) error {
		if string(body) == "bad" {
			return errors.New("redis down")
		}
		return nil
	}, discardLogger())
	wait(t, client.idle, "both messages to be handled")
	stop()

	counts := map[string]int64{}
	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatal(err)
	}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name != "snapshot.events.handled" {
				continue
			}
			for _, dp := range m.Data.(metricdata.Sum[int64]).DataPoints {
				result, _ := dp.Attributes.Value(attribute.Key("result"))
				counts[result.AsString()] += dp.Value
			}
		}
	}
	if counts["ok"] != 1 || counts["error"] != 1 {
		t.Errorf("snapshot.events.handled = %v, want ok=1 error=1", counts)
	}

	var errored int
	for _, s := range rec.Ended() {
		if s.Status().Code == codes.Error {
			errored++
		}
	}
	if errored != 1 {
		t.Errorf("spans with error status = %d, want 1", errored)
	}
}

func findSpan(t *testing.T, rec *tracetest.SpanRecorder, id trace.SpanID) sdktrace.ReadOnlySpan {
	t.Helper()
	for _, s := range rec.Ended() {
		if s.SpanContext().SpanID() == id {
			return s
		}
	}
	t.Fatalf("no ended span with ID %s", id)
	return nil
}

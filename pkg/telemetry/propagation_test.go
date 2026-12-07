package telemetry

import (
	"context"
	"regexp"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	snstypes "github.com/aws/aws-sdk-go-v2/service/sns/types"
	sqstypes "github.com/aws/aws-sdk-go-v2/service/sqs/types"
	"go.opentelemetry.io/otel/trace"
)

var traceparentRE = regexp.MustCompile(`^00-([0-9a-f]{32})-[0-9a-f]{16}-0[01]$`)

func TestCarrierRoundTrip(t *testing.T) {
	useTestProviders(t)
	ctx, span := Tracer().Start(context.Background(), "op")
	defer span.End()

	got := trace.SpanContextFromContext(FromCarrier(context.Background(), Carrier(ctx)))
	want := span.SpanContext()
	if got.TraceID() != want.TraceID() || got.SpanID() != want.SpanID() {
		t.Fatalf("round trip = %s/%s, want %s/%s", got.TraceID(), got.SpanID(), want.TraceID(), want.SpanID())
	}
	if !got.IsRemote() {
		t.Error("extracted span context should be remote")
	}
}

func TestCarrierWithoutSpanIsEmpty(t *testing.T) {
	useTestProviders(t)
	if c := Carrier(context.Background()); len(c) != 0 {
		t.Fatalf("Carrier without span = %v, want empty", c)
	}
}

func TestSNSAttributesAddsTraceparent(t *testing.T) {
	useTestProviders(t)
	ctx, span := Tracer().Start(context.Background(), "op")
	defer span.End()

	attrs := map[string]snstypes.MessageAttributeValue{
		"event_type": {DataType: aws.String("String"), StringValue: aws.String("post.created")},
	}
	SNSAttributes(ctx, attrs)

	if aws.ToString(attrs["event_type"].StringValue) != "post.created" {
		t.Errorf("event_type changed: %v", attrs["event_type"])
	}
	tp, ok := attrs["traceparent"]
	if !ok {
		t.Fatalf("no traceparent attribute in %v", attrs)
	}
	if aws.ToString(tp.DataType) != "String" {
		t.Errorf("traceparent DataType = %q, want String", aws.ToString(tp.DataType))
	}
	m := traceparentRE.FindStringSubmatch(aws.ToString(tp.StringValue))
	if m == nil {
		t.Fatalf("traceparent %q is not W3C format", aws.ToString(tp.StringValue))
	}
	if m[1] != span.SpanContext().TraceID().String() {
		t.Errorf("traceparent trace ID = %s, want %s", m[1], span.SpanContext().TraceID())
	}
}

func TestSNSAttributesWithoutSpanAddsNothing(t *testing.T) {
	useTestProviders(t)
	attrs := map[string]snstypes.MessageAttributeValue{}
	SNSAttributes(context.Background(), attrs)
	if len(attrs) != 0 {
		t.Fatalf("attrs = %v, want empty", attrs)
	}
}

func TestContextFromSQSRoundTrip(t *testing.T) {
	useTestProviders(t)
	ctx, span := Tracer().Start(context.Background(), "op")
	defer span.End()

	snsAttrs := map[string]snstypes.MessageAttributeValue{}
	SNSAttributes(ctx, snsAttrs)
	// With raw message delivery, SNS copies each attribute to SQS unchanged.
	sqsAttrs := map[string]sqstypes.MessageAttributeValue{}
	for k, v := range snsAttrs {
		sqsAttrs[k] = sqstypes.MessageAttributeValue{DataType: v.DataType, StringValue: v.StringValue}
	}

	got := trace.SpanContextFromContext(ContextFromSQS(context.Background(), sqsAttrs))
	if got.TraceID() != span.SpanContext().TraceID() {
		t.Fatalf("trace ID = %s, want %s", got.TraceID(), span.SpanContext().TraceID())
	}
}

func TestContextFromSQSWithoutAttributes(t *testing.T) {
	useTestProviders(t)
	for name, attrs := range map[string]map[string]sqstypes.MessageAttributeValue{
		"nil":             nil,
		"event_type only": {"event_type": {DataType: aws.String("String"), StringValue: aws.String("post.created")}},
	} {
		if sc := trace.SpanContextFromContext(ContextFromSQS(context.Background(), attrs)); sc.IsValid() {
			t.Errorf("%s: got valid span context %v, want none", name, sc)
		}
	}
}

package telemetry

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/aws"
	snstypes "github.com/aws/aws-sdk-go-v2/service/sns/types"
	sqstypes "github.com/aws/aws-sdk-go-v2/service/sqs/types"
	"go.opentelemetry.io/otel/propagation"
)

// gRPC carries trace context in call metadata automatically. Events don't: an event can wait in
// the outbox and then in a queue, so its trace context is written down next to it by hand.

// Carrier returns ctx's trace context as header-style key/values ("traceparent", ...). It is
// empty when ctx holds no span. post-service saves it with each outbox event.
func Carrier(ctx context.Context) map[string]string {
	c := propagation.MapCarrier{}
	propagator.Inject(ctx, c)
	return c
}

// FromCarrier returns ctx continuing the trace saved in c. Without trace keys, ctx is unchanged.
func FromCarrier(ctx context.Context, c map[string]string) context.Context {
	return propagator.Extract(ctx, propagation.MapCarrier(c))
}

// SNSAttributes adds ctx's trace context to attrs as String message attributes. Other attributes
// are left as they are. With raw message delivery, SNS copies them to the SQS message unchanged.
func SNSAttributes(ctx context.Context, attrs map[string]snstypes.MessageAttributeValue) {
	for k, v := range Carrier(ctx) {
		attrs[k] = snstypes.MessageAttributeValue{DataType: aws.String("String"), StringValue: aws.String(v)}
	}
}

// ContextFromSQS returns ctx continuing the trace in an SQS message's attributes. A message
// without them (sent before tracing existed, or by a sender that doesn't add them) starts a new trace.
func ContextFromSQS(ctx context.Context, attrs map[string]sqstypes.MessageAttributeValue) context.Context {
	c := map[string]string{}
	for k, v := range attrs {
		if v.StringValue != nil {
			c[k] = *v.StringValue
		}
	}
	return FromCarrier(ctx, c)
}

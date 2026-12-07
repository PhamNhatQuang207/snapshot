package posts

import (
	"context"
	"fmt"
	"github.com/PhamNhatQuang207/snapshot/pkg/telemetry"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sns"
	"github.com/aws/aws-sdk-go-v2/service/sns/types"
)

// SNSAPI is the part of the SNS client we use.
type SNSAPI interface {
	Publish(ctx context.Context, in *sns.PublishInput, opts ...func(*sns.Options)) (*sns.PublishOutput, error)
}

// NewSNSPublisher returns a PublishFunc that sends events to topicARN. Each queue's subscription
// filters on the event_type attribute.
func NewSNSPublisher(client SNSAPI, topicARN string) PublishFunc {
	return func(ctx context.Context, m OutboxMessage) error {
		attrs := map[string]types.MessageAttributeValue{
			"event_type": {DataType: aws.String("String"), StringValue: aws.String(m.Type)},
		}
		// traceparent lets the consumers continue this trace.
		telemetry.SNSAttributes(ctx, attrs)
		_, err := client.Publish(ctx, &sns.PublishInput{
			TopicArn:          aws.String(topicARN),
			Message:           aws.String(m.Payload),
			MessageAttributes: attrs,
		})
		if err != nil {
			return fmt.Errorf("publish to SNS: %w", err)
		}
		return nil
	}
}

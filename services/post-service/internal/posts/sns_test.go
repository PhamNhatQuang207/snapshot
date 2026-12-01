package posts

import (
	"context"
	"errors"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sns"
)

type fakeSNS struct {
	in  *sns.PublishInput
	err error
}

func (f *fakeSNS) Publish(_ context.Context, in *sns.PublishInput, _ ...func(*sns.Options)) (*sns.PublishOutput, error) {
	f.in = in
	return &sns.PublishOutput{}, f.err
}

func TestSNSPublisher_SendsPayloadAndType(t *testing.T) {
	const topic = "arn:aws:sns:ap-southeast-1:123456789012:snapshot-events"
	client := &fakeSNS{}
	m := OutboxMessage{ID: "event-1", Type: EventPostCreated, Payload: `{"id":"event-1"}`}
	if err := NewSNSPublisher(client, topic)(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	if got := aws.ToString(client.in.TopicArn); got != topic {
		t.Errorf("TopicArn = %q, want %q", got, topic)
	}
	if got := aws.ToString(client.in.Message); got != m.Payload {
		t.Errorf("Message = %q, want the payload unchanged: %q", got, m.Payload)
	}
	// SNS filters on this attribute, not on the body, so without it no queue gets the event.
	attr := client.in.MessageAttributes["event_type"]
	if aws.ToString(attr.DataType) != "String" || aws.ToString(attr.StringValue) != EventPostCreated {
		t.Errorf("event_type attribute = %+v, want String %q", attr, EventPostCreated)
	}

	client.err = errors.New("sns down")
	if err := NewSNSPublisher(client, topic)(context.Background(), m); !errors.Is(err, client.err) {
		t.Errorf("err = %v, want %v", err, client.err)
	}
}

package users

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/PhamNhatQuang207/snapshot/pkg/telemetry"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sns"
)

// The example file is shared with notification-service's tests, so if publisher and consumer
// disagree, a test fails.
func TestUserFollowed_MatchesExample(t *testing.T) {
	createdAt := time.Date(2026, 12, 1, 16, 15, 0, 500000000, time.FixedZone("UTC+7", 7*60*60))
	body, err := json.Marshal(NewUserFollowed(
		"c2a7e0d4-8b1f-4c39-b6a5-7e9d2f4a1b22",
		"22222222-2222-2222-2222-222222222222",
		"11111111-1111-1111-1111-111111111111",
		createdAt,
	))
	if err != nil {
		t.Fatal(err)
	}
	example, err := os.ReadFile("../../../../events/user-followed.json")
	if err != nil {
		t.Fatal(err)
	}
	var got, want map[string]any
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(example, &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("event = %v, want %v", got, want)
	}
}

type fakeSNS struct {
	in  *sns.PublishInput
	err error
}

func (f *fakeSNS) Publish(_ context.Context, in *sns.PublishInput, _ ...func(*sns.Options)) (*sns.PublishOutput, error) {
	f.in = in
	return &sns.PublishOutput{}, f.err
}

func TestSNSPublisher_SendsEventAndType(t *testing.T) {
	const topic = "arn:aws:sns:ap-southeast-1:123456789012:snapshot-events"
	client := &fakeSNS{}
	pub := NewSNSPublisher(client, topic)
	ev := NewUserFollowed(
		"c2a7e0d4-8b1f-4c39-b6a5-7e9d2f4a1b22",
		"22222222-2222-2222-2222-222222222222",
		"11111111-1111-1111-1111-111111111111",
		time.Date(2026, 12, 1, 9, 15, 0, 500000000, time.UTC),
	)
	if err := pub.Publish(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
	if got := aws.ToString(client.in.TopicArn); got != topic {
		t.Errorf("TopicArn = %q, want %q", got, topic)
	}
	var decoded Event
	if err := json.Unmarshal([]byte(aws.ToString(client.in.Message)), &decoded); err != nil {
		t.Fatalf("decode Message: %v", err)
	}
	if !reflect.DeepEqual(decoded, ev) {
		t.Errorf("decoded Message = %+v, want %+v", decoded, ev)
	}
	attr := client.in.MessageAttributes["event_type"]
	if aws.ToString(attr.DataType) != "String" || aws.ToString(attr.StringValue) != EventUserFollowed {
		t.Errorf("event_type attribute = %+v, want String %q", attr, EventUserFollowed)
	}

	client.err = errors.New("sns down")
	if err := pub.Publish(context.Background(), ev); !errors.Is(err, client.err) {
		t.Errorf("err = %v, want %v", err, client.err)
	}
}

func TestSNSPublisherSendsTraceparent(t *testing.T) {
	useTestTracer(t)
	ctx, span := telemetry.Tracer().Start(context.Background(), "POST /api/users/{id}/follow")
	defer span.End()
	client := &fakeSNS{}
	e := NewUserFollowed("event-1", bobID, aliceID, time.Now())
	if err := NewSNSPublisher(client, "arn:aws:sns:ap-southeast-1:123456789012:snapshot-events").Publish(ctx, e); err != nil {
		t.Fatal(err)
	}
	if _, ok := client.in.MessageAttributes["event_type"]; !ok {
		t.Error("event_type attribute missing")
	}
	tp := aws.ToString(client.in.MessageAttributes["traceparent"].StringValue)
	if !strings.Contains(tp, span.SpanContext().TraceID().String()) {
		t.Errorf("traceparent = %q, want it to carry trace %s", tp, span.SpanContext().TraceID())
	}
}

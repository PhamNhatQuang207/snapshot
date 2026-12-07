package users

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/PhamNhatQuang207/snapshot/pkg/telemetry"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sns"
	"github.com/aws/aws-sdk-go-v2/service/sns/types"
)

// EventUserFollowed announces a newly created follow edge.
const EventUserFollowed = "user.followed"

// UserFollowedData carries the IDs involved in a follow event.
type UserFollowedData struct {
	FollowerID string `json:"follower_id"`
	FolloweeID string `json:"followee_id"`
}

// Event is the JSON sent through SNS and SQS. events/user-followed.json is its shared example.
type Event struct {
	ID         string           `json:"id"`
	Type       string           `json:"type"`
	OccurredAt time.Time        `json:"occurred_at"`
	Data       UserFollowedData `json:"data"`
}

// NewUserFollowed builds the user.followed event with OccurredAt normalized to UTC.
func NewUserFollowed(eventID, followerID, followeeID string, createdAt time.Time) Event {
	return Event{
		ID:         eventID,
		Type:       EventUserFollowed,
		OccurredAt: createdAt.UTC(),
		Data:       UserFollowedData{FollowerID: followerID, FolloweeID: followeeID},
	}
}

// EventPublisher announces domain events.
type EventPublisher interface {
	Publish(ctx context.Context, e Event) error
}

// SNSAPI is the part of the SNS client we use.
type SNSAPI interface {
	Publish(ctx context.Context, in *sns.PublishInput, opts ...func(*sns.Options)) (*sns.PublishOutput, error)
}

type snsPublisher struct {
	client   SNSAPI
	topicARN string
}

// NewSNSPublisher returns an EventPublisher that publishes JSON events to topicARN with an
// event_type message attribute for SNS subscription filtering.
func NewSNSPublisher(client SNSAPI, topicARN string) EventPublisher {
	return &snsPublisher{client: client, topicARN: topicARN}
}

func (p *snsPublisher) Publish(ctx context.Context, e Event) error {
	body, err := json.Marshal(e)
	if err != nil {
		return fmt.Errorf("marshal event: %w", err)
	}
	attrs := map[string]types.MessageAttributeValue{
		"event_type": {DataType: aws.String("String"), StringValue: aws.String(e.Type)},
	}
	// traceparent lets the consumers continue the follow request's trace.
	telemetry.SNSAttributes(ctx, attrs)
	_, err = p.client.Publish(ctx, &sns.PublishInput{
		TopicArn:          aws.String(p.topicARN),
		Message:           aws.String(string(body)),
		MessageAttributes: attrs,
	})
	if err != nil {
		return fmt.Errorf("publish to SNS: %w", err)
	}
	return nil
}

package feed

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

const eventPostCreated = "post.created"

// postCreatedEvent is post-service's event. events/post-created.json is its shared example.
type postCreatedEvent struct {
	ID         string    `json:"id"`
	Type       string    `json:"type"`
	OccurredAt time.Time `json:"occurred_at"` // when the post was created
	Data       struct {
		PostID   string `json:"post_id"`
		AuthorID string `json:"author_id"`
	} `json:"data"`
}

func (e postCreatedEvent) validate() error {
	switch {
	case e.Type != eventPostCreated:
		return fmt.Errorf("unexpected event type %q", e.Type)
	case e.ID == "", e.OccurredAt.IsZero(), e.Data.PostID == "", e.Data.AuthorID == "":
		return errors.New("event is missing a required field")
	}
	return nil
}

// NewEventHandler returns a function that adds a new post to each follower's feed. It is safe to
// repeat. Any error leaves the message in the queue, so SQS retries it and eventually moves it
// to the DLQ.
func NewEventHandler(store Store, followers FollowerFetcher) func(ctx context.Context, body []byte) error {
	return func(ctx context.Context, body []byte) error {
		var event postCreatedEvent
		if err := json.Unmarshal(body, &event); err != nil {
			return fmt.Errorf("decode event: %w", err)
		}
		if err := event.validate(); err != nil {
			return err
		}
		followerIDs, err := followers.GetFollowers(ctx, event.Data.AuthorID)
		if err != nil {
			return fmt.Errorf("get followers: %w", err)
		}
		return store.AddToFeeds(ctx, followerIDs, event.Data.PostID, event.OccurredAt, MaxFeedLen)
	}
}

package notifications

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

const eventUserFollowed = "user.followed"

type userFollowedEvent struct {
	ID         string    `json:"id"`
	Type       string    `json:"type"`
	OccurredAt time.Time `json:"occurred_at"`
	Data       struct {
		FollowerID string `json:"follower_id"`
		FolloweeID string `json:"followee_id"`
	} `json:"data"`
}

func (e userFollowedEvent) validate() error {
	switch {
	case e.Type != eventUserFollowed:
		return fmt.Errorf("unexpected event type %q", e.Type)
	case e.ID == "", e.OccurredAt.IsZero(), e.Data.FollowerID == "", e.Data.FolloweeID == "":
		return errors.New("event is missing a required field")
	}
	return nil
}

// NewEventHandler returns a function that stores a user.followed event in the followee's inbox.
// It is safe to repeat; any error leaves the message in SQS for retry or DLQ.
func NewEventHandler(store Store) func(ctx context.Context, body []byte) error {
	return func(ctx context.Context, body []byte) error {
		var event userFollowedEvent
		if err := json.Unmarshal(body, &event); err != nil {
			return fmt.Errorf("decode event: %w", err)
		}
		if err := event.validate(); err != nil {
			return err
		}
		return store.Add(ctx, event.Data.FolloweeID, Notification{
			ID:        event.ID,
			Type:      event.Type,
			ActorID:   event.Data.FollowerID,
			CreatedAt: event.OccurredAt.UTC(),
		})
	}
}

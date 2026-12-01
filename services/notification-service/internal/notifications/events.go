package notifications

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

const (
	eventUserFollowed = "user.followed"
	eventPostCreated  = "post.created"
)

type eventEnvelope struct {
	ID         string          `json:"id"`
	Type       string          `json:"type"`
	OccurredAt time.Time       `json:"occurred_at"`
	Data       json.RawMessage `json:"data"`
}

type userFollowedData struct {
	FollowerID string `json:"follower_id"`
	FolloweeID string `json:"followee_id"`
}

type postCreatedData struct {
	PostID   string `json:"post_id"`
	AuthorID string `json:"author_id"`
}

// NewEventHandler returns a function that stores user.followed and post.created notifications.
// It is safe to repeat; any error leaves the message in SQS for retry or DLQ.
func NewEventHandler(store Store, followers FollowerFetcher) func(ctx context.Context, body []byte) error {
	return func(ctx context.Context, body []byte) error {
		var env eventEnvelope
		if err := json.Unmarshal(body, &env); err != nil {
			return fmt.Errorf("decode event: %w", err)
		}
		if env.ID == "" || env.OccurredAt.IsZero() {
			return errors.New("event is missing a required field")
		}

		switch env.Type {
		case eventUserFollowed:
			var data userFollowedData
			if err := json.Unmarshal(env.Data, &data); err != nil {
				return fmt.Errorf("decode user.followed data: %w", err)
			}
			if data.FollowerID == "" || data.FolloweeID == "" {
				return errors.New("event is missing a required field")
			}
			return store.Add(ctx, data.FolloweeID, Notification{
				ID:        env.ID,
				Type:      env.Type,
				ActorID:   data.FollowerID,
				CreatedAt: env.OccurredAt.UTC(),
			})

		case eventPostCreated:
			var data postCreatedData
			if err := json.Unmarshal(env.Data, &data); err != nil {
				return fmt.Errorf("decode post.created data: %w", err)
			}
			if data.PostID == "" || data.AuthorID == "" {
				return errors.New("event is missing a required field")
			}
			followerIDs, err := followers.GetFollowers(ctx, data.AuthorID)
			if err != nil {
				return fmt.Errorf("get followers: %w", err)
			}
			n := Notification{
				ID:        env.ID,
				Type:      env.Type,
				ActorID:   data.AuthorID,
				PostID:    data.PostID,
				CreatedAt: env.OccurredAt.UTC(),
			}
			for _, followerID := range followerIDs {
				if err := store.Add(ctx, followerID, n); err != nil {
					return err
				}
			}
			return nil

		default:
			return fmt.Errorf("unexpected event type %q", env.Type)
		}
	}
}

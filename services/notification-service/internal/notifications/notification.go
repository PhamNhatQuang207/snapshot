// Package notifications owns Snapshot follow and post notifications: storage, HTTP API, and event handling.
package notifications

import (
	"context"
	"time"
)

// ListLimit caps how many notifications one inbox request returns.
const ListLimit = 50

// DefaultRPCTimeout bounds each gRPC call to user-service so SQS processing stays well within its timeout.
const DefaultRPCTimeout = 2 * time.Second

// Notification is one entry in a user's inbox.
type Notification struct {
	ID        string    `json:"id"`
	Type      string    `json:"type"`
	ActorID   string    `json:"actor_id"`
	PostID    string    `json:"post_id,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// Store persists and lists per-user notifications.
type Store interface {
	// Add stores n in recipientID's inbox. Storing the same notification again succeeds cleanly.
	Add(ctx context.Context, recipientID string, n Notification) error
	// List returns up to limit notifications for recipientID, newest first.
	List(ctx context.Context, recipientID string, limit int) ([]Notification, error)
}

// FollowerFetcher retrieves follower IDs for an author from user-service over gRPC.
type FollowerFetcher interface {
	GetFollowers(ctx context.Context, userID string) ([]string, error)
}

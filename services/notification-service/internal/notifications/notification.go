// Package notifications owns Snapshot follow notifications: storage, HTTP API, and event handling.
package notifications

import (
	"context"
	"time"
)

// ListLimit caps how many notifications one inbox request returns.
const ListLimit = 50

// Notification is one entry in a user's inbox.
type Notification struct {
	ID        string    `json:"id"`
	Type      string    `json:"type"`
	ActorID   string    `json:"actor_id"`
	CreatedAt time.Time `json:"created_at"`
}

// Store persists and lists per-user notifications.
type Store interface {
	// Add stores n in recipientID's inbox. Storing the same notification again succeeds cleanly.
	Add(ctx context.Context, recipientID string, n Notification) error
	// List returns up to limit notifications for recipientID, newest first.
	List(ctx context.Context, recipientID string, limit int) ([]Notification, error)
}

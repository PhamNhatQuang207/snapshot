// Package feed owns per-user home feeds: Redis storage, gRPC hydration/fan-out clients, and HTTP API.
package feed

import (
	"context"
	"path"
	"strings"
	"time"
)

const (
	// MaxFeedLen caps how many post IDs are retained per user in Redis.
	MaxFeedLen = 100
	// DefaultFeedLimit caps how many posts one GET /api/feed call returns.
	DefaultFeedLimit = 50
	// DefaultRPCTimeout bounds every upstream gRPC call.
	DefaultRPCTimeout = 3 * time.Second
)

// Post is the hydrated post returned to API clients.
type Post struct {
	ID        string    `json:"id"`
	AuthorID  string    `json:"author_id,omitempty"`
	Caption   string    `json:"caption"`
	ImageURL  string    `json:"image_url,omitempty"`
	ThumbURL  string    `json:"thumb_url,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// MediaURLs converts an S3 upload key ("media/uploads/<u>/<id>.<ext>") into CloudFront paths.
func MediaURLs(mediaKey string) (imageURL, thumbURL string) {
	const prefix = "media/uploads/"
	if !strings.HasPrefix(mediaKey, prefix) {
		return "", ""
	}
	rest := strings.TrimPrefix(mediaKey, prefix)
	ext := path.Ext(rest)
	if ext == "" || len(rest) <= len(ext) {
		return "", ""
	}
	stem := strings.TrimSuffix(rest, ext)
	return "/media/uploads/" + rest, "/media/thumbs/" + stem + ".jpg"
}

// Store persists per-user feed post IDs.
type Store interface {
	Ping(ctx context.Context) error
	// AddToFeeds is safe to repeat, and calls may arrive in any order: each post appears once,
	// ordered by createdAt.
	AddToFeeds(ctx context.Context, userIDs []string, postID string, createdAt time.Time, maxLen int) error
	ListPostIDs(ctx context.Context, userID string, limit int) ([]string, error)
}

// FollowerFetcher queries user-service for followers of an author.
type FollowerFetcher interface {
	GetFollowers(ctx context.Context, userID string) ([]string, error)
}

// PostHydrator fetches full post objects by ID from post-service.
type PostHydrator interface {
	GetPosts(ctx context.Context, postIDs []string) ([]Post, error)
}

// feedKey includes a version because Milestone 2A stored feeds as lists under "feed:<id>",
// and Redis rejects sorted-set commands on a list.
func feedKey(userID string) string {
	return "feed:v2:" + userID
}

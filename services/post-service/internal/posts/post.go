// Package posts owns Snapshot posts: the data type, storage contract, HTTP API, and gRPC API.
package posts

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"
)

// MaxCaptionRunes matches Instagram's caption limit; counted in runes, not bytes.
const MaxCaptionRunes = 2200

// MaxAuthorIDLen bounds optional author_id values stored on posts.
const MaxAuthorIDLen = 64

// MaxBatchIDs bounds a single GetPosts gRPC batch request.
const MaxBatchIDs = 100

// ListLimit caps how many posts one list call returns.
const ListLimit = 50

type Post struct {
	ID        string    `json:"id"`
	AuthorID  string    `json:"author_id,omitempty"`
	Caption   string    `json:"caption"`
	CreatedAt time.Time `json:"created_at"`
}

// Store is the persistence contract the HTTP and gRPC layers depend on.
type Store interface {
	Ping(ctx context.Context) error
	Create(ctx context.Context, authorID, caption string) (Post, error)
	ListRecent(ctx context.Context, limit int) ([]Post, error) // newest first
	GetByIDs(ctx context.Context, ids []string) ([]Post, error)
}

var (
	ErrInvalidID       = errors.New("invalid post id")
	errCaptionRequired = errors.New("caption is required")
	errCaptionTooLong  = errors.New("caption must be at most 2200 characters")
	errAuthorIDTooLong = errors.New("author_id must be at most 64 characters")
)

// ValidateCaption checks a caption that has already been trimmed of surrounding space.
func ValidateCaption(caption string) error {
	if caption == "" {
		return errCaptionRequired
	}
	if utf8.RuneCountInString(caption) > MaxCaptionRunes {
		return errCaptionTooLong
	}
	return nil
}

// ValidateAuthorID validates an optional trimmed author_id.
func ValidateAuthorID(authorID string) error {
	if len(authorID) > MaxAuthorIDLen {
		return errAuthorIDTooLong
	}
	return nil
}

// normalizeCaption trims surrounding whitespace before validation and storage.
func normalizeCaption(caption string) string {
	return strings.TrimSpace(caption)
}

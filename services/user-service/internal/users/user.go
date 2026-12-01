// Package users owns Snapshot user profiles and the follow graph: data types, storage, HTTP API, and gRPC API.
package users

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// MaxUsernameLen bounds normalized usernames.
	MaxUsernameLen = 32
	// MaxDisplayNameRunes bounds display names in Unicode runes.
	MaxDisplayNameRunes = 64
	// ListLimit caps how many users one list call returns.
	ListLimit = 50
)

// User represents a Snapshot user profile.
type User struct {
	ID          string    `json:"id"`
	Username    string    `json:"username"`
	DisplayName string    `json:"display_name"`
	CreatedAt   time.Time `json:"created_at"`
}

// Store is the persistence contract used by both HTTP and gRPC handlers.
type Store interface {
	Ping(ctx context.Context) error
	CreateUser(ctx context.Context, username, displayName string) (User, error)
	GetUser(ctx context.Context, id string) (User, error)
	ListUsers(ctx context.Context, limit int) ([]User, error)
	Follow(ctx context.Context, followerID, followeeID string) (createdAt time.Time, created bool, err error)
	Unfollow(ctx context.Context, followerID, followeeID string) error
	ListFollowerIDs(ctx context.Context, userID string) ([]string, error)
}

var (
	ErrNotFound         = errors.New("user not found")
	ErrUsernameTaken    = errors.New("username already taken")
	ErrSelfFollow       = errors.New("cannot follow yourself")
	ErrInvalidID        = errors.New("invalid user id")
	errUsernameRequired = errors.New("username is required")
	errUsernameInvalid  = errors.New("username must be 1-32 chars of [a-z0-9_.-]")
	errDisplayNameLong  = errors.New("display_name must be at most 64 characters")
)

func normalizeUsername(username string) string {
	return strings.ToLower(strings.TrimSpace(username))
}

// ValidateUsername checks a normalized username (non-empty, <= 32 chars, [a-z0-9_.-]).
func ValidateUsername(username string) error {
	if username == "" {
		return errUsernameRequired
	}
	if len(username) > MaxUsernameLen {
		return errUsernameInvalid
	}
	for i := 0; i < len(username); i++ {
		c := username[i]
		isLower := c >= 'a' && c <= 'z'
		isDigit := c >= '0' && c <= '9'
		isPunct := c == '_' || c == '.' || c == '-'
		if !isLower && !isDigit && !isPunct {
			return errUsernameInvalid
		}
	}
	return nil
}

func normalizeDisplayName(displayName, fallbackUsername string) string {
	trimmed := strings.TrimSpace(displayName)
	if trimmed == "" {
		return fallbackUsername
	}
	return trimmed
}

// ValidateDisplayName checks that displayName does not exceed MaxDisplayNameRunes.
func ValidateDisplayName(displayName string) error {
	if utf8.RuneCountInString(displayName) > MaxDisplayNameRunes {
		return errDisplayNameLong
	}
	return nil
}

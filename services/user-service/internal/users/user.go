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
	// MaxUsernameLen is Cognito's username limit, in characters (runes), not bytes: a Vietnamese
	// name takes up to 3 bytes a letter. Usernames come only from login tokens.
	MaxUsernameLen = 128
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
	// EnsureUser returns the profile with this id, creating it if it doesn't exist yet.
	// It returns ErrUsernameTaken if the username already belongs to a different id.
	EnsureUser(ctx context.Context, id, username, displayName string) (User, error)
	GetUser(ctx context.Context, id string) (User, error)
	ListUsers(ctx context.Context, limit int) ([]User, error)
	Follow(ctx context.Context, followerID, followeeID string) (createdAt time.Time, created bool, err error)
	Unfollow(ctx context.Context, followerID, followeeID string) error
	ListFollowerIDs(ctx context.Context, userID string) ([]string, error)
}

var (
	ErrNotFound      = errors.New("user not found")
	ErrUsernameTaken = errors.New("username already taken")
	ErrSelfFollow    = errors.New("cannot follow yourself")
	ErrInvalidID     = errors.New("invalid user id")
	errUsernameBad   = errors.New("username must be 1-128 characters")
)

// ProfileFromToken turns the username a login token carries into a profile's username and
// display name. Cognito already enforces uniqueness and its own character rules, so the only
// checks here are trimming and the length limits.
func ProfileFromToken(tokenUsername string) (username, displayName string, err error) {
	username = strings.TrimSpace(tokenUsername)
	if username == "" || utf8.RuneCountInString(username) > MaxUsernameLen {
		return "", "", errUsernameBad
	}
	displayName = username
	if utf8.RuneCountInString(displayName) > MaxDisplayNameRunes {
		displayName = string([]rune(displayName)[:MaxDisplayNameRunes])
	}
	return username, displayName, nil
}

package users

import (
	"context"
	"time"
)

type fakeStore struct {
	users      []User
	follows    map[string]map[string]bool // followeeID -> set of followerIDs
	followTime time.Time
	pingErr    error
	err        error
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		follows:    make(map[string]map[string]bool),
		followTime: time.Date(2026, 12, 1, 9, 15, 0, 500000000, time.UTC),
	}
}

func (f *fakeStore) Ping(ctx context.Context) error { return f.pingErr }

func (f *fakeStore) EnsureUser(ctx context.Context, id, username, displayName string) (User, error) {
	if f.err != nil {
		return User{}, f.err
	}
	for _, u := range f.users {
		if u.ID == id {
			return u, nil
		}
	}
	for _, u := range f.users {
		if u.Username == username {
			return User{}, ErrUsernameTaken
		}
	}
	u := User{ID: id, Username: username, DisplayName: displayName, CreatedAt: time.Now().UTC()}
	f.users = append(f.users, u)
	return u, nil
}

func (f *fakeStore) GetUser(ctx context.Context, id string) (User, error) {
	if f.err != nil {
		return User{}, f.err
	}
	if id == "bad-uuid" {
		return User{}, ErrInvalidID
	}
	for _, u := range f.users {
		if u.ID == id {
			return u, nil
		}
	}
	return User{}, ErrNotFound
}

func (f *fakeStore) ListUsers(ctx context.Context, limit int) ([]User, error) {
	if f.err != nil {
		return nil, f.err
	}
	out := make([]User, 0, len(f.users))
	for i := len(f.users) - 1; i >= 0 && len(out) < limit; i-- {
		out = append(out, f.users[i])
	}
	return out, nil
}

func (f *fakeStore) Follow(ctx context.Context, followerID, followeeID string) (time.Time, bool, error) {
	if f.err != nil {
		return time.Time{}, false, f.err
	}
	if followerID == followeeID {
		return time.Time{}, false, ErrSelfFollow
	}
	if followerID == "bad-uuid" || followeeID == "bad-uuid" {
		return time.Time{}, false, ErrInvalidID
	}
	if _, err := f.GetUser(ctx, followerID); err != nil {
		return time.Time{}, false, err
	}
	if _, err := f.GetUser(ctx, followeeID); err != nil {
		return time.Time{}, false, err
	}
	if f.follows[followeeID] == nil {
		f.follows[followeeID] = make(map[string]bool)
	}
	if f.follows[followeeID][followerID] {
		return time.Time{}, false, nil
	}
	f.follows[followeeID][followerID] = true
	return f.followTime, true, nil
}

func (f *fakeStore) Unfollow(ctx context.Context, followerID, followeeID string) error {
	if f.err != nil {
		return f.err
	}
	if followerID == "bad-uuid" || followeeID == "bad-uuid" {
		return ErrInvalidID
	}
	delete(f.follows[followeeID], followerID)
	return nil
}

func (f *fakeStore) ListFollowerIDs(ctx context.Context, userID string) ([]string, error) {
	if f.err != nil {
		return nil, f.err
	}
	if userID == "bad-uuid" {
		return nil, ErrInvalidID
	}
	set := f.follows[userID]
	out := make([]string, 0, len(set))
	for id := range set {
		out = append(out, id)
	}
	return out, nil
}

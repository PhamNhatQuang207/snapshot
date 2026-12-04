package posts

import (
	"context"
	"fmt"
	"time"
)

// fakeStore is an in-memory Store for handler and gRPC tests.
type fakeStore struct {
	posts     []Post // oldest first
	pingErr   error
	createErr error
	getErr    error
}

func (f *fakeStore) Ping(ctx context.Context) error { return f.pingErr }

func (f *fakeStore) Create(ctx context.Context, authorID, caption, mediaKey string) (Post, error) {
	if f.createErr != nil {
		return Post{}, f.createErr
	}
	p := WithMedia(Post{
		ID:        fmt.Sprintf("post-%d", len(f.posts)+1),
		AuthorID:  authorID,
		Caption:   caption,
		MediaKey:  mediaKey,
		CreatedAt: time.Now().UTC(),
	})
	f.posts = append(f.posts, p)
	return p, nil
}

func (f *fakeStore) ListRecent(ctx context.Context, limit int) ([]Post, error) {
	out := make([]Post, 0, len(f.posts))
	for i := len(f.posts) - 1; i >= 0 && len(out) < limit; i-- {
		out = append(out, f.posts[i])
	}
	return out, nil
}

func (f *fakeStore) GetByIDs(ctx context.Context, ids []string) ([]Post, error) {
	if f.getErr != nil {
		return nil, f.getErr
	}
	wanted := make(map[string]bool, len(ids))
	for _, id := range ids {
		if id == "bad-uuid" {
			return nil, ErrInvalidID
		}
		wanted[id] = true
	}
	out := make([]Post, 0, len(ids))
	for i := len(f.posts) - 1; i >= 0; i-- {
		if wanted[f.posts[i].ID] {
			out = append(out, f.posts[i])
		}
	}
	return out, nil
}

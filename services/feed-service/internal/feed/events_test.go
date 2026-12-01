package feed

import (
	"context"
	"errors"
	"os"
	"slices"
	"testing"
	"time"
)

func readExample(t *testing.T) []byte {
	t.Helper()
	body, err := os.ReadFile("../../../../events/post-created.json")
	if err != nil {
		t.Fatal(err)
	}
	return body
}

const exampleAuthor = "11111111-1111-1111-1111-111111111111"

func TestEventHandler_MatchesExample(t *testing.T) {
	store := newFakeStore()
	followers := &fakeFollowers{byUser: map[string][]string{exampleAuthor: {"bob", "carol"}}}

	if err := NewEventHandler(store, followers)(context.Background(), readExample(t)); err != nil {
		t.Fatal(err)
	}
	if len(store.adds) != 1 {
		t.Fatalf("AddToFeeds calls = %d, want 1", len(store.adds))
	}
	got := store.adds[0]
	if !slices.Equal(got.userIDs, []string{"bob", "carol"}) {
		t.Errorf("userIDs = %v, want [bob carol]", got.userIDs)
	}
	if got.postID != "0b8f7c1e-52a4-4d0e-8f55-3f1f3f0f9a01" {
		t.Errorf("postID = %q", got.postID)
	}
	if want := time.Date(2026, 12, 1, 8, 30, 0, 123450000, time.UTC); !got.createdAt.Equal(want) {
		t.Errorf("createdAt = %v, want %v", got.createdAt, want)
	}
	if got.maxLen != 100 {
		t.Errorf("maxLen = %d, want 100", got.maxLen)
	}
}

func TestEventHandler_NoFollowersSucceeds(t *testing.T) {
	if err := NewEventHandler(newFakeStore(), &fakeFollowers{})(context.Background(), readExample(t)); err != nil {
		t.Fatalf("err = %v, want nil", err)
	}
}

func TestEventHandler_ReturnsDependencyErrors(t *testing.T) {
	errDown := errors.New("dependency down")

	followers := &fakeFollowers{err: errDown}
	if err := NewEventHandler(newFakeStore(), followers)(context.Background(), readExample(t)); !errors.Is(err, errDown) {
		t.Errorf("follower error = %v, want %v", err, errDown)
	}

	store := newFakeStore()
	store.addErr = errDown
	followers = &fakeFollowers{byUser: map[string][]string{exampleAuthor: {"bob"}}}
	if err := NewEventHandler(store, followers)(context.Background(), readExample(t)); !errors.Is(err, errDown) {
		t.Errorf("store error = %v, want %v", err, errDown)
	}
}

func TestEventHandler_RejectsBadEvents(t *testing.T) {
	for name, body := range map[string]string{
		"malformed":      `{`,
		"wrong type":     `{"id":"e","type":"user.followed","occurred_at":"2026-12-01T08:30:00Z","data":{"post_id":"p","author_id":"a"}}`,
		"no id":          `{"type":"post.created","occurred_at":"2026-12-01T08:30:00Z","data":{"post_id":"p","author_id":"a"}}`,
		"no occurred_at": `{"id":"e","type":"post.created","data":{"post_id":"p","author_id":"a"}}`,
		"no post_id":     `{"id":"e","type":"post.created","occurred_at":"2026-12-01T08:30:00Z","data":{"author_id":"a"}}`,
		"no author_id":   `{"id":"e","type":"post.created","occurred_at":"2026-12-01T08:30:00Z","data":{"post_id":"p"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			store, followers := newFakeStore(), &fakeFollowers{}
			if err := NewEventHandler(store, followers)(context.Background(), []byte(body)); err == nil {
				t.Error("err = nil, want an error so the message reaches the DLQ")
			}
			if followers.called || len(store.adds) != 0 {
				t.Error("a bad event must not reach user-service or Redis")
			}
		})
	}
}

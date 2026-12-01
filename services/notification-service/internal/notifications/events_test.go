package notifications

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"
)

type recordedAdd struct {
	recipient string
	notif     Notification
}

type recordingStore struct {
	addErr error
	adds   []recordedAdd
}

func (r *recordingStore) Add(_ context.Context, recipientID string, n Notification) error {
	r.adds = append(r.adds, recordedAdd{recipient: recipientID, notif: n})
	return r.addErr
}

func (r *recordingStore) List(context.Context, string, int) ([]Notification, error) {
	return nil, nil
}

type fakeFollowers struct {
	ids []string
	err error
}

func (f *fakeFollowers) GetFollowers(context.Context, string) ([]string, error) {
	return f.ids, f.err
}

func TestEventHandler_MatchesExample(t *testing.T) {
	body, err := os.ReadFile("../../../../events/user-followed.json")
	if err != nil {
		t.Fatal(err)
	}
	store := &recordingStore{}
	handle := NewEventHandler(store, &fakeFollowers{})
	if err := handle(context.Background(), body); err != nil {
		t.Fatalf("handle example: %v", err)
	}
	if len(store.adds) != 1 {
		t.Fatalf("Add calls = %d, want 1", len(store.adds))
	}
	got := store.adds[0]
	if got.recipient != "11111111-1111-1111-1111-111111111111" {
		t.Errorf("recipient = %q, want 11111111-1111-1111-1111-111111111111", got.recipient)
	}
	if got.notif.ID != "c2a7e0d4-8b1f-4c39-b6a5-7e9d2f4a1b22" {
		t.Errorf("notif.ID = %q, want c2a7e0d4-8b1f-4c39-b6a5-7e9d2f4a1b22", got.notif.ID)
	}
	if got.notif.Type != "user.followed" {
		t.Errorf("notif.Type = %q, want user.followed", got.notif.Type)
	}
	if got.notif.ActorID != "22222222-2222-2222-2222-222222222222" {
		t.Errorf("notif.ActorID = %q, want 22222222-2222-2222-2222-222222222222", got.notif.ActorID)
	}
	if got.notif.PostID != "" {
		t.Errorf("notif.PostID = %q, want empty", got.notif.PostID)
	}
	wantTime := time.Date(2026, 12, 1, 9, 15, 0, 500000000, time.UTC)
	if !got.notif.CreatedAt.Equal(wantTime) {
		t.Errorf("notif.CreatedAt = %v, want %v", got.notif.CreatedAt, wantTime)
	}
}

func TestEventHandler_MatchesPostCreatedExample(t *testing.T) {
	body, err := os.ReadFile("../../../../events/post-created.json")
	if err != nil {
		t.Fatal(err)
	}
	store := &recordingStore{}
	followers := &fakeFollowers{ids: []string{"bob", "chi"}}
	handle := NewEventHandler(store, followers)
	if err := handle(context.Background(), body); err != nil {
		t.Fatalf("handle post.created: %v", err)
	}
	if len(store.adds) != 2 {
		t.Fatalf("Add calls = %d, want 2", len(store.adds))
	}
	wantTime := time.Date(2026, 12, 1, 8, 30, 0, 123450000, time.UTC)
	for i, wantRecipient := range []string{"bob", "chi"} {
		got := store.adds[i]
		if got.recipient != wantRecipient {
			t.Errorf("adds[%d].recipient = %q, want %q", i, got.recipient, wantRecipient)
		}
		if got.notif.ID != "6f1c9a52-3b0e-4d57-9a3c-0d9f5b1f7a10" {
			t.Errorf("adds[%d].notif.ID = %q", i, got.notif.ID)
		}
		if got.notif.Type != "post.created" {
			t.Errorf("adds[%d].notif.Type = %q, want post.created", i, got.notif.Type)
		}
		if got.notif.ActorID != "11111111-1111-1111-1111-111111111111" {
			t.Errorf("adds[%d].notif.ActorID = %q", i, got.notif.ActorID)
		}
		if got.notif.PostID != "0b8f7c1e-52a4-4d0e-8f55-3f1f3f0f9a01" {
			t.Errorf("adds[%d].notif.PostID = %q", i, got.notif.PostID)
		}
		if !got.notif.CreatedAt.Equal(wantTime) {
			t.Errorf("adds[%d].notif.CreatedAt = %v, want %v", i, got.notif.CreatedAt, wantTime)
		}
	}
}

func TestEventHandler_PostCreatedNoFollowersSucceeds(t *testing.T) {
	body, err := os.ReadFile("../../../../events/post-created.json")
	if err != nil {
		t.Fatal(err)
	}
	store := &recordingStore{}
	if err := NewEventHandler(store, &fakeFollowers{})(context.Background(), body); err != nil {
		t.Fatalf("err = %v, want nil", err)
	}
	if len(store.adds) != 0 {
		t.Fatalf("Add calls = %d, want 0", len(store.adds))
	}
}

func TestEventHandler_ReturnsStoreError(t *testing.T) {
	body, err := os.ReadFile("../../../../events/user-followed.json")
	if err != nil {
		t.Fatal(err)
	}
	boom := errors.New("dynamo error")
	store := &recordingStore{addErr: boom}
	if err := NewEventHandler(store, &fakeFollowers{})(context.Background(), body); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want %v", err, boom)
	}
}

func TestEventHandler_PostCreatedReturnsDependencyErrors(t *testing.T) {
	body, err := os.ReadFile("../../../../events/post-created.json")
	if err != nil {
		t.Fatal(err)
	}
	grpcErr := errors.New("user-service unavailable")
	if err := NewEventHandler(&recordingStore{}, &fakeFollowers{err: grpcErr})(context.Background(), body); !errors.Is(err, grpcErr) {
		t.Errorf("err = %v, want %v", err, grpcErr)
	}
	storeErr := errors.New("dynamo unavailable")
	if err := NewEventHandler(&recordingStore{addErr: storeErr}, &fakeFollowers{ids: []string{"bob"}})(context.Background(), body); !errors.Is(err, storeErr) {
		t.Errorf("err = %v, want %v", err, storeErr)
	}
}

func TestEventHandler_RejectsBadEvents(t *testing.T) {
	cases := map[string]string{
		"malformed json":   `{`,
		"unexpected type":  `{"id":"1","type":"comment.created","occurred_at":"2026-12-01T09:15:00Z","data":{"follower_id":"2","followee_id":"1"}}`,
		"missing id":       `{"id":"","type":"user.followed","occurred_at":"2026-12-01T09:15:00Z","data":{"follower_id":"2","followee_id":"1"}}`,
		"missing occurred": `{"id":"1","type":"user.followed","data":{"follower_id":"2","followee_id":"1"}}`,
		"missing follower": `{"id":"1","type":"user.followed","occurred_at":"2026-12-01T09:15:00Z","data":{"follower_id":"","followee_id":"1"}}`,
		"missing followee": `{"id":"1","type":"user.followed","occurred_at":"2026-12-01T09:15:00Z","data":{"follower_id":"2","followee_id":""}}`,
		"missing post_id":  `{"id":"1","type":"post.created","occurred_at":"2026-12-01T09:15:00Z","data":{"post_id":"","author_id":"1"}}`,
		"missing author":   `{"id":"1","type":"post.created","occurred_at":"2026-12-01T09:15:00Z","data":{"post_id":"p1","author_id":""}}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			store := &recordingStore{}
			if err := NewEventHandler(store, &fakeFollowers{ids: []string{"bob"}})(context.Background(), []byte(body)); err == nil {
				t.Fatal("expected error, got nil")
			}
			if len(store.adds) != 0 {
				t.Fatalf("store called %d times, want 0", len(store.adds))
			}
		})
	}
}

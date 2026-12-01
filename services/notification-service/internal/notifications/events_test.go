package notifications

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"
)

type recordingStore struct {
	addErr    error
	calls     int
	recipient string
	notif     Notification
}

func (r *recordingStore) Add(_ context.Context, recipientID string, n Notification) error {
	r.calls++
	r.recipient = recipientID
	r.notif = n
	return r.addErr
}

func (r *recordingStore) List(context.Context, string, int) ([]Notification, error) {
	return nil, nil
}

func TestEventHandler_MatchesExample(t *testing.T) {
	body, err := os.ReadFile("../../../../events/user-followed.json")
	if err != nil {
		t.Fatal(err)
	}
	store := &recordingStore{}
	handle := NewEventHandler(store)
	if err := handle(context.Background(), body); err != nil {
		t.Fatalf("handle example: %v", err)
	}
	if store.calls != 1 {
		t.Fatalf("Add calls = %d, want 1", store.calls)
	}
	if store.recipient != "11111111-1111-1111-1111-111111111111" {
		t.Errorf("recipient = %q, want 11111111-1111-1111-1111-111111111111", store.recipient)
	}
	if store.notif.ID != "c2a7e0d4-8b1f-4c39-b6a5-7e9d2f4a1b22" {
		t.Errorf("notif.ID = %q, want c2a7e0d4-8b1f-4c39-b6a5-7e9d2f4a1b22", store.notif.ID)
	}
	if store.notif.Type != "user.followed" {
		t.Errorf("notif.Type = %q, want user.followed", store.notif.Type)
	}
	if store.notif.ActorID != "22222222-2222-2222-2222-222222222222" {
		t.Errorf("notif.ActorID = %q, want 22222222-2222-2222-2222-222222222222", store.notif.ActorID)
	}
	wantTime := time.Date(2026, 12, 1, 9, 15, 0, 500000000, time.UTC)
	if !store.notif.CreatedAt.Equal(wantTime) {
		t.Errorf("notif.CreatedAt = %v, want %v", store.notif.CreatedAt, wantTime)
	}
}

func TestEventHandler_ReturnsStoreError(t *testing.T) {
	body, err := os.ReadFile("../../../../events/user-followed.json")
	if err != nil {
		t.Fatal(err)
	}
	boom := errors.New("dynamo error")
	store := &recordingStore{addErr: boom}
	if err := NewEventHandler(store)(context.Background(), body); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want %v", err, boom)
	}
}

func TestEventHandler_RejectsBadEvents(t *testing.T) {
	cases := map[string]string{
		"malformed json":     `{`,
		"unexpected type":    `{"id":"1","type":"post.created","occurred_at":"2026-12-01T09:15:00Z","data":{"follower_id":"2","followee_id":"1"}}`,
		"missing id":         `{"id":"","type":"user.followed","occurred_at":"2026-12-01T09:15:00Z","data":{"follower_id":"2","followee_id":"1"}}`,
		"missing occurred":   `{"id":"1","type":"user.followed","data":{"follower_id":"2","followee_id":"1"}}`,
		"missing follower":   `{"id":"1","type":"user.followed","occurred_at":"2026-12-01T09:15:00Z","data":{"follower_id":"","followee_id":"1"}}`,
		"missing followee":   `{"id":"1","type":"user.followed","occurred_at":"2026-12-01T09:15:00Z","data":{"follower_id":"2","followee_id":""}}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			store := &recordingStore{}
			if err := NewEventHandler(store)(context.Background(), []byte(body)); err == nil {
				t.Fatal("expected error, got nil")
			}
			if store.calls != 0 {
				t.Fatalf("store called %d times, want 0", store.calls)
			}
		})
	}
}

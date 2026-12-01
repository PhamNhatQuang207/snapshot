package users

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

type fakePublisher struct {
	events   []Event
	contexts []context.Context
	err      error
	fn       func(ctx context.Context, e Event) error
}

func (f *fakePublisher) Publish(ctx context.Context, e Event) error {
	f.events = append(f.events, e)
	f.contexts = append(f.contexts, ctx)
	if f.fn != nil {
		return f.fn(ctx, e)
	}
	return f.err
}

func newTestHandler(store Store) http.Handler {
	return NewHandler(store, &fakePublisher{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func doReq(t *testing.T, h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func decodeJSON[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("Content-Type = %q, want application/json", ct)
	}
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode body %q: %v", rec.Body.String(), err)
	}
	return v
}

func assertStatus(t *testing.T, rec *httptest.ResponseRecorder, want int) {
	t.Helper()
	if rec.Code != want {
		t.Fatalf("status = %d, want %d (body %s)", rec.Code, want, rec.Body.String())
	}
}

func assertError(t *testing.T, rec *httptest.ResponseRecorder, want string) {
	t.Helper()
	got := decodeJSON[map[string]string](t, rec)["error"]
	if got != want {
		t.Fatalf("error = %q, want %q", got, want)
	}
}

func TestHealthz_Returns200EvenWhenStoreDown(t *testing.T) {
	fs := newFakeStore()
	fs.pingErr = errors.New("db down")
	h := newTestHandler(fs)
	rec := doReq(t, h, http.MethodGet, "/healthz", "")
	assertStatus(t, rec, http.StatusOK)
	if got := decodeJSON[map[string]string](t, rec)["status"]; got != "ok" {
		t.Fatalf("status = %q, want ok", got)
	}
}

func TestReadyz_Returns503WhenStoreDownAnd200WhenOK(t *testing.T) {
	fs := newFakeStore()
	fs.pingErr = errors.New("db down")
	h := newTestHandler(fs)

	rec := doReq(t, h, http.MethodGet, "/readyz", "")
	assertStatus(t, rec, http.StatusServiceUnavailable)
	assertError(t, rec, "database unavailable")

	fs.pingErr = nil
	rec = doReq(t, h, http.MethodGet, "/readyz", "")
	assertStatus(t, rec, http.StatusOK)
	if got := decodeJSON[map[string]string](t, rec)["status"]; got != "ready" {
		t.Fatalf("status = %q, want ready", got)
	}
}

func TestCreateUser_HappyPathAndDefaults(t *testing.T) {
	h := newTestHandler(newFakeStore())

	rec := doReq(t, h, http.MethodPost, "/api/users", `{"username":"  Alice_01  "}`)
	assertStatus(t, rec, http.StatusCreated)
	u := decodeJSON[User](t, rec)
	if u.Username != "alice_01" || u.DisplayName != "alice_01" || u.ID == "" {
		t.Fatalf("unexpected user: %+v", u)
	}
}

func TestCreateUser_ValidationAndConflict(t *testing.T) {
	h := newTestHandler(newFakeStore())

	assertStatus(t, doReq(t, h, http.MethodPost, "/api/users", `{`), http.StatusBadRequest)
	assertStatus(t, doReq(t, h, http.MethodPost, "/api/users", `{"username":""}`), http.StatusBadRequest)
	assertStatus(t, doReq(t, h, http.MethodPost, "/api/users", `{"username":"bad user!"}`), http.StatusBadRequest)

	longName, _ := json.Marshal(map[string]string{
		"username":     "alice",
		"display_name": strings.Repeat("a", MaxDisplayNameRunes+1),
	})
	assertStatus(t, doReq(t, h, http.MethodPost, "/api/users", string(longName)), http.StatusBadRequest)

	assertStatus(t, doReq(t, h, http.MethodPost, "/api/users", `{"username":"alice","display_name":"Alice"}`), http.StatusCreated)
	rec := doReq(t, h, http.MethodPost, "/api/users", `{"username":"ALICE"}`)
	assertStatus(t, rec, http.StatusConflict)
	assertError(t, rec, ErrUsernameTaken.Error())
}

func TestGetAndListUsers(t *testing.T) {
	h := newTestHandler(newFakeStore())

	rec := doReq(t, h, http.MethodGet, "/api/users", "")
	assertStatus(t, rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), `"users":[]`) {
		t.Fatalf("empty list = %s, want empty array", rec.Body.String())
	}

	c1 := decodeJSON[User](t, doReq(t, h, http.MethodPost, "/api/users", `{"username":"alice"}`))
	c2 := decodeJSON[User](t, doReq(t, h, http.MethodPost, "/api/users", `{"username":"bob"}`))

	rec = doReq(t, h, http.MethodGet, "/api/users", "")
	assertStatus(t, rec, http.StatusOK)
	gotList := decodeJSON[map[string][]User](t, rec)["users"]
	if len(gotList) != 2 || gotList[0].Username != "bob" || gotList[1].Username != "alice" {
		t.Fatalf("list = %+v, want [bob alice]", gotList)
	}

	rec = doReq(t, h, http.MethodGet, "/api/users/"+c1.ID, "")
	assertStatus(t, rec, http.StatusOK)
	if got := decodeJSON[User](t, rec); got.ID != c1.ID {
		t.Fatalf("got = %+v, want %+v", got, c1)
	}
	_ = c2

	assertStatus(t, doReq(t, h, http.MethodGet, "/api/users/missing", ""), http.StatusNotFound)
	assertStatus(t, doReq(t, h, http.MethodGet, "/api/users/bad-uuid", ""), http.StatusBadRequest)
}

func TestFollowAndUnfollow(t *testing.T) {
	h := newTestHandler(newFakeStore())
	alice := decodeJSON[User](t, doReq(t, h, http.MethodPost, "/api/users", `{"username":"alice"}`))
	bob := decodeJSON[User](t, doReq(t, h, http.MethodPost, "/api/users", `{"username":"bob"}`))

	// Validation & error cases
	assertStatus(t, doReq(t, h, http.MethodPost, "/api/users/"+alice.ID+"/follow", `{"follower_id":""}`), http.StatusBadRequest)
	assertStatus(t, doReq(t, h, http.MethodPost, "/api/users/"+alice.ID+"/follow", `{"follower_id":"`+alice.ID+`"}`), http.StatusBadRequest)
	assertStatus(t, doReq(t, h, http.MethodPost, "/api/users/unknown/follow", `{"follower_id":"`+bob.ID+`"}`), http.StatusNotFound)

	// Follow + idempotent double-follow
	assertStatus(t, doReq(t, h, http.MethodPost, "/api/users/"+alice.ID+"/follow", `{"follower_id":"`+bob.ID+`"}`), http.StatusNoContent)
	assertStatus(t, doReq(t, h, http.MethodPost, "/api/users/"+alice.ID+"/follow", `{"follower_id":"`+bob.ID+`"}`), http.StatusNoContent)

	rec := doReq(t, h, http.MethodGet, "/api/users/"+alice.ID+"/followers", "")
	assertStatus(t, rec, http.StatusOK)
	ids := decodeJSON[map[string][]string](t, rec)["follower_ids"]
	if len(ids) != 1 || ids[0] != bob.ID {
		t.Fatalf("followers = %v, want [%s]", ids, bob.ID)
	}

	// Unfollow
	assertStatus(t, doReq(t, h, http.MethodDelete, "/api/users/"+alice.ID+"/follow?follower_id="+bob.ID, ""), http.StatusNoContent)
	rec = doReq(t, h, http.MethodGet, "/api/users/"+alice.ID+"/followers", "")
	assertStatus(t, rec, http.StatusOK)
	ids = decodeJSON[map[string][]string](t, rec)["follower_ids"]
	if len(ids) != 0 {
		t.Fatalf("followers after unfollow = %v, want []", ids)
	}
}

func TestFollow_PublishesOnlyNewFollows(t *testing.T) {
	fs := newFakeStore()
	pub := &fakePublisher{}
	h := NewHandler(fs, pub, slog.New(slog.NewTextHandler(io.Discard, nil)))
	alice, _ := fs.CreateUser(context.Background(), "alice", "Alice")
	bob, _ := fs.CreateUser(context.Background(), "bob", "Bob")

	// First follow -> publishes 1 event
	assertStatus(t, doReq(t, h, http.MethodPost, "/api/users/"+alice.ID+"/follow", `{"follower_id":"`+bob.ID+`"}`), http.StatusNoContent)
	// Duplicate follow -> no new event
	assertStatus(t, doReq(t, h, http.MethodPost, "/api/users/"+alice.ID+"/follow", `{"follower_id":"`+bob.ID+`"}`), http.StatusNoContent)

	if len(pub.events) != 1 {
		t.Fatalf("events count = %d, want 1", len(pub.events))
	}
	ev := pub.events[0]
	if _, err := uuid.Parse(ev.ID); err != nil {
		t.Errorf("event ID %q is not a valid UUID: %v", ev.ID, err)
	}
	if ev.Type != EventUserFollowed || ev.Data.FollowerID != bob.ID || ev.Data.FolloweeID != alice.ID {
		t.Errorf("unexpected event: %+v", ev)
	}
	if !ev.OccurredAt.Equal(fs.followTime) {
		t.Errorf("occurred_at = %v, want %v", ev.OccurredAt, fs.followTime)
	}

	// Unfollow then follow again -> second event with a different ID
	assertStatus(t, doReq(t, h, http.MethodDelete, "/api/users/"+alice.ID+"/follow?follower_id="+bob.ID, ""), http.StatusNoContent)
	assertStatus(t, doReq(t, h, http.MethodPost, "/api/users/"+alice.ID+"/follow", `{"follower_id":"`+bob.ID+`"}`), http.StatusNoContent)

	if len(pub.events) != 2 {
		t.Fatalf("events count = %d, want 2", len(pub.events))
	}
	if pub.events[1].ID == "" || pub.events[1].ID == ev.ID {
		t.Errorf("second event ID = %q, want a new distinct UUID from %q", pub.events[1].ID, ev.ID)
	}
}

func TestFollow_RejectedFollowPublishesNothing(t *testing.T) {
	fs := newFakeStore()
	pub := &fakePublisher{}
	h := NewHandler(fs, pub, slog.New(slog.NewTextHandler(io.Discard, nil)))
	alice, _ := fs.CreateUser(context.Background(), "alice", "Alice")
	bob, _ := fs.CreateUser(context.Background(), "bob", "Bob")

	assertStatus(t, doReq(t, h, http.MethodPost, "/api/users/"+alice.ID+"/follow", `{"follower_id":"`+alice.ID+`"}`), http.StatusBadRequest)
	assertStatus(t, doReq(t, h, http.MethodPost, "/api/users/unknown/follow", `{"follower_id":"`+bob.ID+`"}`), http.StatusNotFound)
	if len(pub.events) != 0 {
		t.Fatalf("published %d events, want 0", len(pub.events))
	}
}

func TestFollow_PublishFailureStillReturns204(t *testing.T) {
	fs := newFakeStore()
	pub := &fakePublisher{err: errors.New("sns down")}
	var logs bytes.Buffer
	h := NewHandler(fs, pub, slog.New(slog.NewJSONHandler(&logs, nil)))
	alice, _ := fs.CreateUser(context.Background(), "alice", "Alice")
	bob, _ := fs.CreateUser(context.Background(), "bob", "Bob")

	rec := doReq(t, h, http.MethodPost, "/api/users/"+alice.ID+"/follow", `{"follower_id":"`+bob.ID+`"}`)
	assertStatus(t, rec, http.StatusNoContent)

	if len(pub.events) != 1 {
		t.Fatalf("published %d events, want 1", len(pub.events))
	}
	if !fs.follows[alice.ID][bob.ID] {
		t.Fatal("follow was not persisted in store")
	}
	out := logs.String()
	if !strings.Contains(out, `"event_id":"`+pub.events[0].ID+`"`) || !strings.Contains(out, `"event_type":"user.followed"`) {
		t.Errorf("error log missing event_id/event_type: %s", out)
	}
}

func TestFollow_LogsPublishedEvent(t *testing.T) {
	fs := newFakeStore()
	pub := &fakePublisher{}
	var logs bytes.Buffer
	h := NewHandler(fs, pub, slog.New(slog.NewJSONHandler(&logs, nil)))
	alice, _ := fs.CreateUser(context.Background(), "alice", "Alice")
	bob, _ := fs.CreateUser(context.Background(), "bob", "Bob")

	assertStatus(t, doReq(t, h, http.MethodPost, "/api/users/"+alice.ID+"/follow", `{"follower_id":"`+bob.ID+`"}`), http.StatusNoContent)
	out := logs.String()
	if !strings.Contains(out, `"event_id":"`+pub.events[0].ID+`"`) || !strings.Contains(out, `"event_type":"user.followed"`) {
		t.Errorf("success log missing event_id/event_type: %s", out)
	}
}

func TestFollow_PublishSurvivesDisconnect(t *testing.T) {
	fs := newFakeStore()
	var (
		called   bool
		pubErr   error
		deadline time.Time
		hasDL    bool
	)
	pub := &fakePublisher{
		fn: func(ctx context.Context, _ Event) error {
			called = true
			pubErr = ctx.Err()
			deadline, hasDL = ctx.Deadline()
			return nil
		},
	}
	h := NewHandler(fs, pub, slog.New(slog.NewTextHandler(io.Discard, nil)))
	alice, _ := fs.CreateUser(context.Background(), "alice", "Alice")
	bob, _ := fs.CreateUser(context.Background(), "bob", "Bob")

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequest(http.MethodPost, "/api/users/"+alice.ID+"/follow", strings.NewReader(`{"follower_id":"`+bob.ID+`"}`)).WithContext(ctx)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	assertStatus(t, rec, http.StatusNoContent)

	if !called {
		t.Fatal("publisher was not called")
	}
	if pubErr != nil {
		t.Errorf("publisher ctx.Err() = %v, want nil", pubErr)
	}
	if !hasDL || time.Until(deadline) > 2*time.Second || time.Until(deadline) <= 0 {
		t.Errorf("publisher deadline = (%v, %v), want within (0, 2s]", time.Until(deadline), hasDL)
	}
}

func TestFollow_SlowPublishIsBounded(t *testing.T) {
	fs := newFakeStore()
	pub := &fakePublisher{
		fn: func(ctx context.Context, _ Event) error {
			<-ctx.Done()
			return ctx.Err()
		},
	}
	h := NewHandler(fs, pub, slog.New(slog.NewTextHandler(io.Discard, nil)))
	alice, _ := fs.CreateUser(context.Background(), "alice", "Alice")
	bob, _ := fs.CreateUser(context.Background(), "bob", "Bob")

	start := time.Now()
	rec := doReq(t, h, http.MethodPost, "/api/users/"+alice.ID+"/follow", `{"follower_id":"`+bob.ID+`"}`)
	elapsed := time.Since(start)
	assertStatus(t, rec, http.StatusNoContent)
	if elapsed >= 3*time.Second {
		t.Fatalf("follow took %v, want under 3s", elapsed)
	}
}

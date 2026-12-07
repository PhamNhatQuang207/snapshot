package users

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/PhamNhatQuang207/snapshot/pkg/telemetry"
	"go.opentelemetry.io/otel/trace"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/PhamNhatQuang207/snapshot/pkg/auth"
	"github.com/PhamNhatQuang207/snapshot/pkg/auth/authtest"
	"github.com/google/uuid"
)

const (
	aliceID = "11111111-1111-4111-8111-111111111111"
	bobID   = "22222222-2222-4222-8222-222222222222"
	carolID = "33333333-3333-4333-8333-333333333333"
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

// newHandler wires the handler to a fresh fake login server and returns both.
func newHandler(t *testing.T, store Store, pub EventPublisher, logger *slog.Logger) (http.Handler, *authtest.Issuer) {
	t.Helper()
	iss := authtest.NewIssuer(t)
	return NewHandler(store, pub, auth.NewVerifier(iss.Config()), logger), iss
}

func newTestHandler(t *testing.T, store Store) (http.Handler, *authtest.Issuer) {
	t.Helper()
	return newHandler(t, store, &fakePublisher{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func doReq(t *testing.T, h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	return doAuthReq(t, h, method, path, body, "")
}

// doAuthReq sends the request with `Authorization: Bearer <token>` when token is not empty.
func doAuthReq(t *testing.T, h http.Handler, method, path, body, token string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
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
	h, _ := newTestHandler(t, fs)
	rec := doReq(t, h, http.MethodGet, "/healthz", "")
	assertStatus(t, rec, http.StatusOK)
	if got := decodeJSON[map[string]string](t, rec)["status"]; got != "ok" {
		t.Fatalf("status = %q, want ok", got)
	}
}

func TestReadyz_Returns503WhenStoreDownAnd200WhenOK(t *testing.T) {
	fs := newFakeStore()
	fs.pingErr = errors.New("db down")
	h, _ := newTestHandler(t, fs)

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

func TestMe_CreatesProfileOnFirstCall(t *testing.T) {
	fs := newFakeStore()
	h, iss := newTestHandler(t, fs)

	rec := doAuthReq(t, h, http.MethodGet, "/api/me", "", iss.Token(t, aliceID, "alice"))
	assertStatus(t, rec, http.StatusOK)
	u := decodeJSON[User](t, rec)
	if u.ID != aliceID || u.Username != "alice" || u.DisplayName != "alice" {
		t.Fatalf("profile = %+v", u)
	}
	if len(fs.users) != 1 {
		t.Fatalf("stored users = %d, want 1", len(fs.users))
	}
}

func TestMe_SecondCallReturnsSameProfile(t *testing.T) {
	fs := newFakeStore()
	h, iss := newTestHandler(t, fs)
	tok := iss.Token(t, aliceID, "alice")

	first := decodeJSON[User](t, doAuthReq(t, h, http.MethodGet, "/api/me", "", tok))
	second := decodeJSON[User](t, doAuthReq(t, h, http.MethodGet, "/api/me", "", tok))
	if first != second || len(fs.users) != 1 {
		t.Fatalf("first = %+v, second = %+v, stored = %d", first, second, len(fs.users))
	}
}

func TestMe_UsernameRules(t *testing.T) {
	cases := []struct {
		name, username, wantUsername, wantDisplay string
		wantStatus                                int
	}{
		{"capitals kept", "Quang", "Quang", "Quang", http.StatusOK},
		{"symbols kept", "quang@home", "quang@home", "quang@home", http.StatusOK},
		{"trimmed", "  bob  ", "bob", "bob", http.StatusOK},
		{"128 bytes", strings.Repeat("a", 128), strings.Repeat("a", 128), strings.Repeat("a", 64), http.StatusOK},
		{"display cut to 64 runes", strings.Repeat("é", 60) + "abcdefgh", strings.Repeat("é", 60) + "abcdefgh", strings.Repeat("é", 60) + "abcd", http.StatusOK}, // 128 bytes, 68 runes
		{"129 bytes", strings.Repeat("a", 129), "", "", http.StatusUnprocessableEntity},
		// Cognito counts characters, not bytes: a 128-letter Vietnamese name is 384 bytes and must work.
		{"128 Vietnamese characters", strings.Repeat("ệ", 128), strings.Repeat("ệ", 128), strings.Repeat("ệ", 64), http.StatusOK},
		{"129 Vietnamese characters", strings.Repeat("ệ", 129), "", "", http.StatusUnprocessableEntity},
		{"whitespace only", "   ", "", "", http.StatusUnprocessableEntity},
		{"missing", "", "", "", http.StatusUnprocessableEntity},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fs := newFakeStore()
			h, iss := newTestHandler(t, fs)
			rec := doAuthReq(t, h, http.MethodGet, "/api/me", "", iss.Token(t, aliceID, tc.username))
			assertStatus(t, rec, tc.wantStatus)
			if tc.wantStatus != http.StatusOK {
				if len(fs.users) != 0 {
					t.Fatalf("stored a profile for a rejected username")
				}
				return
			}
			u := decodeJSON[User](t, rec)
			if u.Username != tc.wantUsername || u.DisplayName != tc.wantDisplay {
				t.Fatalf("profile = %+v", u)
			}
		})
	}
}

func TestMe_UsernameOwnedByOtherSub(t *testing.T) {
	fs := newFakeStore()
	h, iss := newTestHandler(t, fs)
	if _, err := fs.EnsureUser(context.Background(), bobID, "alice", "alice"); err != nil {
		t.Fatal(err)
	}

	rec := doAuthReq(t, h, http.MethodGet, "/api/me", "", iss.Token(t, aliceID, "alice"))
	assertStatus(t, rec, http.StatusConflict)
	assertError(t, rec, "username already taken")
}

func TestMe_NoToken(t *testing.T) {
	h, _ := newTestHandler(t, newFakeStore())
	assertStatus(t, doReq(t, h, http.MethodGet, "/api/me", ""), http.StatusUnauthorized)
}

func TestCreateUserRouteRemoved(t *testing.T) {
	h, iss := newTestHandler(t, newFakeStore())
	rec := doAuthReq(t, h, http.MethodPost, "/api/users", `{"username":"mallory"}`, iss.Token(t, aliceID, "alice"))
	assertStatus(t, rec, http.StatusMethodNotAllowed)
}

func TestGetAndListUsers_Public(t *testing.T) {
	fs := newFakeStore()
	h, _ := newTestHandler(t, fs)

	rec := doReq(t, h, http.MethodGet, "/api/users", "")
	assertStatus(t, rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), `"users":[]`) {
		t.Fatalf("empty list = %s, want empty array", rec.Body.String())
	}

	alice, _ := fs.EnsureUser(context.Background(), aliceID, "alice", "alice")
	if _, err := fs.EnsureUser(context.Background(), bobID, "bob", "bob"); err != nil {
		t.Fatal(err)
	}

	rec = doReq(t, h, http.MethodGet, "/api/users", "")
	assertStatus(t, rec, http.StatusOK)
	gotList := decodeJSON[map[string][]User](t, rec)["users"]
	if len(gotList) != 2 || gotList[0].Username != "bob" || gotList[1].Username != "alice" {
		t.Fatalf("list = %+v, want [bob alice]", gotList)
	}

	rec = doReq(t, h, http.MethodGet, "/api/users/"+alice.ID, "")
	assertStatus(t, rec, http.StatusOK)
	if got := decodeJSON[User](t, rec); got.ID != alice.ID {
		t.Fatalf("got = %+v, want %+v", got, alice)
	}
	assertStatus(t, doReq(t, h, http.MethodGet, "/api/users/"+alice.ID+"/followers", ""), http.StatusOK)
	assertStatus(t, doReq(t, h, http.MethodGet, "/api/users/missing", ""), http.StatusNotFound)
	assertStatus(t, doReq(t, h, http.MethodGet, "/api/users/bad-uuid", ""), http.StatusBadRequest)
}

func TestFollowAndUnfollow_UseTokenSubject(t *testing.T) {
	fs := newFakeStore()
	h, iss := newTestHandler(t, fs)
	alice, _ := fs.EnsureUser(context.Background(), aliceID, "alice", "alice")
	bob, _ := fs.EnsureUser(context.Background(), bobID, "bob", "bob")
	bobTok := iss.Token(t, bob.ID, "bob")

	// A follower_id in the body (here: carol) is ignored; the follower is whoever the token says.
	rec := doAuthReq(t, h, http.MethodPost, "/api/users/"+alice.ID+"/follow", `{"follower_id":"`+carolID+`"}`, bobTok)
	assertStatus(t, rec, http.StatusNoContent)
	assertStatus(t, doAuthReq(t, h, http.MethodPost, "/api/users/"+alice.ID+"/follow", "", bobTok), http.StatusNoContent)
	if !fs.follows[alice.ID][bob.ID] || fs.follows[alice.ID][carolID] {
		t.Fatalf("follows = %v, want only bob -> alice", fs.follows)
	}

	// Self-follow and unknown followee are still rejected.
	assertStatus(t, doAuthReq(t, h, http.MethodPost, "/api/users/"+alice.ID+"/follow", "", iss.Token(t, alice.ID, "alice")), http.StatusBadRequest)
	assertStatus(t, doAuthReq(t, h, http.MethodPost, "/api/users/unknown/follow", "", bobTok), http.StatusNotFound)

	// Unfollow ignores a follower_id in the query.
	fs.follows[alice.ID][carolID] = true
	assertStatus(t, doAuthReq(t, h, http.MethodDelete, "/api/users/"+alice.ID+"/follow?follower_id="+carolID, "", bobTok), http.StatusNoContent)
	if fs.follows[alice.ID][bob.ID] || !fs.follows[alice.ID][carolID] {
		t.Fatalf("follows = %v, want bob removed and carol kept", fs.follows)
	}
}

func TestFollow_CreatesFollowerProfileFirst(t *testing.T) {
	fs := newFakeStore()
	h, iss := newTestHandler(t, fs)
	alice, _ := fs.EnsureUser(context.Background(), aliceID, "alice", "alice")

	// Carol never called /api/me; following still works and leaves her with a profile.
	rec := doAuthReq(t, h, http.MethodPost, "/api/users/"+alice.ID+"/follow", "", iss.Token(t, carolID, "carol"))
	assertStatus(t, rec, http.StatusNoContent)
	carol, err := fs.GetUser(context.Background(), carolID)
	if err != nil || carol.Username != "carol" {
		t.Fatalf("carol = %+v, err = %v", carol, err)
	}
	if !fs.follows[alice.ID][carolID] {
		t.Fatal("follow not stored")
	}
}

func TestFollowAndUnfollow_NoToken(t *testing.T) {
	fs := newFakeStore()
	h, _ := newTestHandler(t, fs)
	alice, _ := fs.EnsureUser(context.Background(), aliceID, "alice", "alice")
	if _, err := fs.EnsureUser(context.Background(), bobID, "bob", "bob"); err != nil {
		t.Fatal(err)
	}

	assertStatus(t, doReq(t, h, http.MethodPost, "/api/users/"+alice.ID+"/follow", `{"follower_id":"`+bobID+`"}`), http.StatusUnauthorized)
	assertStatus(t, doReq(t, h, http.MethodDelete, "/api/users/"+alice.ID+"/follow?follower_id="+bobID, ""), http.StatusUnauthorized)
	if len(fs.follows[alice.ID]) != 0 {
		t.Fatalf("follows = %v, want none", fs.follows)
	}
}

func TestFollow_PublishesOnlyNewFollows(t *testing.T) {
	fs := newFakeStore()
	pub := &fakePublisher{}
	h, iss := newHandler(t, fs, pub, slog.New(slog.NewTextHandler(io.Discard, nil)))
	alice, _ := fs.EnsureUser(context.Background(), aliceID, "alice", "Alice")
	bob, _ := fs.EnsureUser(context.Background(), bobID, "bob", "Bob")

	// First follow -> publishes 1 event
	assertStatus(t, doAuthReq(t, h, http.MethodPost, "/api/users/"+alice.ID+"/follow", "", iss.Token(t, bob.ID, "bob")), http.StatusNoContent)
	// Duplicate follow -> no new event
	assertStatus(t, doAuthReq(t, h, http.MethodPost, "/api/users/"+alice.ID+"/follow", "", iss.Token(t, bob.ID, "bob")), http.StatusNoContent)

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
	assertStatus(t, doAuthReq(t, h, http.MethodDelete, "/api/users/"+alice.ID+"/follow", "", iss.Token(t, bob.ID, "bob")), http.StatusNoContent)
	assertStatus(t, doAuthReq(t, h, http.MethodPost, "/api/users/"+alice.ID+"/follow", "", iss.Token(t, bob.ID, "bob")), http.StatusNoContent)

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
	h, iss := newHandler(t, fs, pub, slog.New(slog.NewTextHandler(io.Discard, nil)))
	alice, _ := fs.EnsureUser(context.Background(), aliceID, "alice", "Alice")
	bob, _ := fs.EnsureUser(context.Background(), bobID, "bob", "Bob")

	assertStatus(t, doAuthReq(t, h, http.MethodPost, "/api/users/"+alice.ID+"/follow", "", iss.Token(t, alice.ID, "alice")), http.StatusBadRequest)
	assertStatus(t, doAuthReq(t, h, http.MethodPost, "/api/users/unknown/follow", "", iss.Token(t, bob.ID, "bob")), http.StatusNotFound)
	if len(pub.events) != 0 {
		t.Fatalf("published %d events, want 0", len(pub.events))
	}
}

func TestFollow_PublishFailureStillReturns204(t *testing.T) {
	fs := newFakeStore()
	pub := &fakePublisher{err: errors.New("sns down")}
	var logs bytes.Buffer
	h, iss := newHandler(t, fs, pub, slog.New(slog.NewJSONHandler(&logs, nil)))
	alice, _ := fs.EnsureUser(context.Background(), aliceID, "alice", "Alice")
	bob, _ := fs.EnsureUser(context.Background(), bobID, "bob", "Bob")

	rec := doAuthReq(t, h, http.MethodPost, "/api/users/"+alice.ID+"/follow", "", iss.Token(t, bob.ID, "bob"))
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
	h, iss := newHandler(t, fs, pub, slog.New(slog.NewJSONHandler(&logs, nil)))
	alice, _ := fs.EnsureUser(context.Background(), aliceID, "alice", "Alice")
	bob, _ := fs.EnsureUser(context.Background(), bobID, "bob", "Bob")

	assertStatus(t, doAuthReq(t, h, http.MethodPost, "/api/users/"+alice.ID+"/follow", "", iss.Token(t, bob.ID, "bob")), http.StatusNoContent)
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
	h, iss := newHandler(t, fs, pub, slog.New(slog.NewTextHandler(io.Discard, nil)))
	alice, _ := fs.EnsureUser(context.Background(), aliceID, "alice", "Alice")
	bob, _ := fs.EnsureUser(context.Background(), bobID, "bob", "Bob")

	// Load the signing keys first: a real disconnect happens mid-request, after the token was checked.
	bobTok := iss.Token(t, bob.ID, "bob")
	assertStatus(t, doAuthReq(t, h, http.MethodGet, "/api/me", "", bobTok), http.StatusOK)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequest(http.MethodPost, "/api/users/"+alice.ID+"/follow", nil).WithContext(ctx)
	req.Header.Set("Authorization", "Bearer "+bobTok)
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
	h, iss := newHandler(t, fs, pub, slog.New(slog.NewTextHandler(io.Discard, nil)))
	alice, _ := fs.EnsureUser(context.Background(), aliceID, "alice", "Alice")
	bob, _ := fs.EnsureUser(context.Background(), bobID, "bob", "Bob")

	start := time.Now()
	rec := doAuthReq(t, h, http.MethodPost, "/api/users/"+alice.ID+"/follow", "", iss.Token(t, bob.ID, "bob"))
	elapsed := time.Since(start)
	assertStatus(t, rec, http.StatusNoContent)
	if elapsed >= 3*time.Second {
		t.Fatalf("follow took %v, want under 3s", elapsed)
	}
}

// The follow event is published after the response is decided, on a context detached from the
// client; it must still belong to the request's trace.
func TestFollowPublishesInRequestTrace(t *testing.T) {
	rec := useTestTracer(t)
	fs := newFakeStore()
	pub := &fakePublisher{}
	h, iss := newHandler(t, fs, pub, slog.New(slog.NewTextHandler(io.Discard, nil)))
	h = telemetry.HTTPHandler(h)
	alice, _ := fs.EnsureUser(context.Background(), aliceID, "alice", "Alice")

	assertStatus(t, doAuthReq(t, h, http.MethodPost, "/api/users/"+alice.ID+"/follow", "", iss.Token(t, bobID, "bob")), http.StatusNoContent)

	if len(pub.contexts) != 1 {
		t.Fatalf("publish calls = %d, want 1", len(pub.contexts))
	}
	spans := rec.Ended()
	if len(spans) != 1 {
		t.Fatalf("server spans = %d, want 1", len(spans))
	}
	if got := trace.SpanContextFromContext(pub.contexts[0]).TraceID(); got != spans[0].SpanContext().TraceID() {
		t.Errorf("publish trace = %s, want request trace %s", got, spans[0].SpanContext().TraceID())
	}
}

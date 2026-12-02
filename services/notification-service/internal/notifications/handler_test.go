package notifications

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

	"github.com/PhamNhatQuang207/snapshot/pkg/auth"
	"github.com/PhamNhatQuang207/snapshot/pkg/auth/authtest"
)

type fakeStore struct {
	list      []Notification
	err       error
	listCalls int
	lastUser  string
	lastLimit int
	lastCtx   context.Context
	deadline  time.Time
	hasDL     bool
	ctxErr    error
}

func (f *fakeStore) Add(context.Context, string, Notification) error {
	return f.err
}

func (f *fakeStore) List(ctx context.Context, recipientID string, limit int) ([]Notification, error) {
	f.listCalls++
	f.lastUser = recipientID
	f.lastLimit = limit
	f.lastCtx = ctx
	f.deadline, f.hasDL = ctx.Deadline()
	f.ctxErr = ctx.Err()
	if f.err != nil {
		return nil, f.err
	}
	return f.list, nil
}

const (
	aliceID = "11111111-1111-4111-8111-111111111111"
	bobID   = "22222222-2222-4222-8222-222222222222"
)

// newTestHandler wires the handler to a fresh fake login server and returns a token for alice.
func newTestHandler(t *testing.T, store Store, logger *slog.Logger) (http.Handler, string) {
	t.Helper()
	iss := authtest.NewIssuer(t)
	return NewHandler(store, auth.NewVerifier(iss.Config()), logger), iss.Token(t, aliceID, "alice")
}

func doReq(t *testing.T, h http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	return doAs(t, h, path, "")
}

// doAs sends a GET with `Authorization: Bearer <token>` when token is not empty.
func doAs(t *testing.T, h http.Handler, path, token string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestHealthAndReadiness_DoNotCallStore(t *testing.T) {
	fs := &fakeStore{err: errors.New("dynamo down")}
	h, _ := newTestHandler(t, fs, slog.New(slog.NewTextHandler(io.Discard, nil)))

	rec := doReq(t, h, "/healthz")
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"status":"ok"}` {
		t.Fatalf("/healthz = (%d, %q), want (200, {\"status\":\"ok\"})", rec.Code, rec.Body.String())
	}

	rec = doReq(t, h, "/readyz")
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"status":"ready"}` {
		t.Fatalf("/readyz = (%d, %q), want (200, {\"status\":\"ready\"})", rec.Code, rec.Body.String())
	}

	if fs.listCalls != 0 {
		t.Fatalf("store was called %d times, want 0", fs.listCalls)
	}
}

func TestListNotifications_NoToken(t *testing.T) {
	fs := &fakeStore{}
	h, _ := newTestHandler(t, fs, slog.New(slog.NewTextHandler(io.Discard, nil)))

	for _, path := range []string{"/api/notifications", "/api/notifications?user_id=" + aliceID} {
		if rec := doReq(t, h, path); rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s status = %d, want 401", path, rec.Code)
		}
	}
	if fs.listCalls != 0 {
		t.Fatalf("store called %d times, want 0", fs.listCalls)
	}
}

func TestListNotifications_UsesTokenSubject(t *testing.T) {
	fs := &fakeStore{}
	h, aliceTok := newTestHandler(t, fs, slog.New(slog.NewTextHandler(io.Discard, nil)))

	// Asking for bob's inbox with alice's token reads alice's inbox.
	rec := doAs(t, h, "/api/notifications?user_id="+bobID, aliceTok)
	if rec.Code != http.StatusOK || fs.lastUser != aliceID {
		t.Fatalf("status = %d, store user = %q, want 200 and %q", rec.Code, fs.lastUser, aliceID)
	}
}

func TestListNotifications_NormalList(t *testing.T) {
	t1 := time.Date(2026, 12, 1, 9, 15, 0, 500000000, time.UTC)
	t2 := time.Date(2026, 12, 1, 9, 14, 0, 0, time.UTC)
	fs := &fakeStore{
		list: []Notification{
			{ID: "e2", Type: "user.followed", ActorID: "bob", CreatedAt: t1},
			{ID: "e1", Type: "user.followed", ActorID: "chi", CreatedAt: t2},
		},
	}
	h, tok := newTestHandler(t, fs, slog.New(slog.NewTextHandler(io.Discard, nil)))

	rec := doAs(t, h, "/api/notifications", tok)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}
	if fs.lastUser != aliceID || fs.lastLimit != 50 {
		t.Errorf("store args = (%q, %d), want (%q, 50)", fs.lastUser, fs.lastLimit, aliceID)
	}
	if !fs.hasDL || time.Until(fs.deadline) > 3*time.Second || time.Until(fs.deadline) <= 0 {
		t.Errorf("store deadline = (%v, %v), want within (0, 3s]", time.Until(fs.deadline), fs.hasDL)
	}

	var got struct {
		Notifications []Notification `json:"notifications"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode body %q: %v", rec.Body.String(), err)
	}
	if len(got.Notifications) != 2 || got.Notifications[0].ID != "e2" || got.Notifications[1].ID != "e1" {
		t.Fatalf("notifications = %+v, want [e2 e1]", got.Notifications)
	}
	if got.Notifications[0].ActorID != "bob" || !got.Notifications[0].CreatedAt.Equal(t1) {
		t.Errorf("first notification = %+v, want actor=bob at %v", got.Notifications[0], t1)
	}
}

func TestListNotifications_EmptyAndNilSliceReturnEmptyArray(t *testing.T) {
	for _, list := range [][]Notification{nil, {}} {
		fs := &fakeStore{list: list}
		h, tok := newTestHandler(t, fs, slog.New(slog.NewTextHandler(io.Discard, nil)))
		rec := doAs(t, h, "/api/notifications", tok)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		if !strings.Contains(rec.Body.String(), `"notifications":[]`) {
			t.Fatalf("body = %s, want \"notifications\":[]", rec.Body.String())
		}
	}
}

func TestListNotifications_StoreErrorReturns503AndHidesDetails(t *testing.T) {
	fs := &fakeStore{err: errors.New("secret dynamo error")}
	var logs bytes.Buffer
	h, tok := newTestHandler(t, fs, slog.New(slog.NewJSONHandler(&logs, nil)))

	rec := doAs(t, h, "/api/notifications", tok)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "secret dynamo error") {
		t.Fatalf("response leaked internal error: %s", rec.Body.String())
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body["error"] != "notifications unavailable" {
		t.Fatalf("body = %q, want {\"error\":\"notifications unavailable\"}", rec.Body.String())
	}
	if !strings.Contains(logs.String(), "secret dynamo error") {
		t.Errorf("logs missing real error: %s", logs.String())
	}
}

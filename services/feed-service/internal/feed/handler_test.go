package feed

import (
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

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type fakeStore struct {
	feeds   map[string][]string
	pingErr error
	pushErr error
	listErr error
}

func newFakeStore() *fakeStore {
	return &fakeStore{feeds: make(map[string][]string)}
}

func (f *fakeStore) Ping(ctx context.Context) error { return f.pingErr }

func (f *fakeStore) PushToFeeds(ctx context.Context, userIDs []string, postID string, maxLen int) error {
	if f.pushErr != nil {
		return f.pushErr
	}
	for _, uid := range userIDs {
		cur := append([]string{postID}, f.feeds[uid]...)
		if len(cur) > maxLen {
			cur = cur[:maxLen]
		}
		f.feeds[uid] = cur
	}
	return nil
}

func (f *fakeStore) ListPostIDs(ctx context.Context, userID string, limit int) ([]string, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	ids := f.feeds[userID]
	if len(ids) > limit {
		ids = ids[:limit]
	}
	return append([]string(nil), ids...), nil
}

type fakeFollowers struct {
	byUser map[string][]string
	err    error
}

func (f *fakeFollowers) GetFollowers(ctx context.Context, userID string) ([]string, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.byUser[userID], nil
}

type fakePosts struct {
	byID   map[string]Post
	called bool
	err    error
}

func (f *fakePosts) GetPosts(ctx context.Context, postIDs []string) ([]Post, error) {
	f.called = true
	if f.err != nil {
		return nil, f.err
	}
	out := make([]Post, 0, len(postIDs))
	for _, id := range postIDs {
		if p, ok := f.byID[id]; ok {
			out = append(out, p)
		}
	}
	return out, nil
}

func newTestHandler(store Store, followers FollowerFetcher, posts PostHydrator) http.Handler {
	return NewHandler(store, followers, posts, slog.New(slog.NewTextHandler(io.Discard, nil)))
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

func TestHealthzAndReadyz(t *testing.T) {
	fs := newFakeStore()
	fs.pingErr = errors.New("redis down")
	h := newTestHandler(fs, &fakeFollowers{}, &fakePosts{})

	rec := doReq(t, h, http.MethodGet, "/healthz", "")
	assertStatus(t, rec, http.StatusOK)

	rec = doReq(t, h, http.MethodGet, "/readyz", "")
	assertStatus(t, rec, http.StatusServiceUnavailable)

	fs.pingErr = nil
	rec = doReq(t, h, http.MethodGet, "/readyz", "")
	assertStatus(t, rec, http.StatusOK)
}

func TestGetFeed_ValidationAndEmptyFeedSkipsHydration(t *testing.T) {
	posts := &fakePosts{}
	h := newTestHandler(newFakeStore(), &fakeFollowers{}, posts)

	assertStatus(t, doReq(t, h, http.MethodGet, "/api/feed", ""), http.StatusBadRequest)

	rec := doReq(t, h, http.MethodGet, "/api/feed?user_id=user-1", "")
	assertStatus(t, rec, http.StatusOK)
	if posts.called {
		t.Fatal("expected PostHydrator not to be called for empty feed")
	}
	if strings.TrimSpace(rec.Body.String()) != `{"posts":[]}` {
		t.Fatalf("body = %s, want {\"posts\":[]}", rec.Body.String())
	}
}

func TestGetFeed_HydratesInOrderAndOmitsMissing(t *testing.T) {
	now := time.Now().UTC()
	fs := newFakeStore()
	// Newest-first in Redis: p2, deleted-id, p1, duplicate p2
	fs.feeds["bob"] = []string{"p2", "deleted-id", "p1", "p2"}

	posts := &fakePosts{byID: map[string]Post{
		"p1": {ID: "p1", AuthorID: "alice", Caption: "first", CreatedAt: now.Add(-time.Minute)},
		"p2": {ID: "p2", AuthorID: "alice", Caption: "second", CreatedAt: now},
	}}
	h := newTestHandler(fs, &fakeFollowers{}, posts)

	rec := doReq(t, h, http.MethodGet, "/api/feed?user_id=bob", "")
	assertStatus(t, rec, http.StatusOK)
	got := decodeJSON[struct {
		Posts []Post `json:"posts"`
	}](t, rec).Posts
	if len(got) != 2 || got[0].ID != "p2" || got[1].ID != "p1" {
		t.Fatalf("got posts = %+v, want [p2, p1]", got)
	}
}

func TestGetFeed_UpstreamErrors(t *testing.T) {
	fs := newFakeStore()
	fs.feeds["bob"] = []string{"p1"}

	posts := &fakePosts{err: status.Error(codes.DeadlineExceeded, "timeout")}
	h := newTestHandler(fs, &fakeFollowers{}, posts)
	assertStatus(t, doReq(t, h, http.MethodGet, "/api/feed?user_id=bob", ""), http.StatusGatewayTimeout)

	posts.err = status.Error(codes.Unavailable, "down")
	assertStatus(t, doReq(t, h, http.MethodGet, "/api/feed?user_id=bob", ""), http.StatusBadGateway)
}

func TestFanout_SuccessAndErrorMapping(t *testing.T) {
	fs := newFakeStore()
	followers := &fakeFollowers{byUser: map[string][]string{
		"alice": {"bob", "carol"},
	}}
	h := newTestHandler(fs, followers, &fakePosts{})

	// Invalid inputs
	assertStatus(t, doReq(t, h, http.MethodPost, "/api/feed/fanout", `{`), http.StatusBadRequest)
	assertStatus(t, doReq(t, h, http.MethodPost, "/api/feed/fanout", `{"author_id":"alice"}`), http.StatusBadRequest)

	// Happy path
	rec := doReq(t, h, http.MethodPost, "/api/feed/fanout", `{"author_id":"alice","post_id":"p1"}`)
	assertStatus(t, rec, http.StatusOK)
	if count := decodeJSON[map[string]int](t, rec)["fanned_out_to"]; count != 2 {
		t.Fatalf("fanned_out_to = %d, want 2", count)
	}
	if len(fs.feeds["bob"]) != 1 || fs.feeds["bob"][0] != "p1" || fs.feeds["carol"][0] != "p1" {
		t.Fatalf("unexpected feeds after fanout: %+v", fs.feeds)
	}

	// Upstream gRPC errors
	followers.err = status.Error(codes.InvalidArgument, "bad author")
	assertStatus(t, doReq(t, h, http.MethodPost, "/api/feed/fanout", `{"author_id":"alice","post_id":"p1"}`), http.StatusBadRequest)

	followers.err = status.Error(codes.DeadlineExceeded, "slow")
	assertStatus(t, doReq(t, h, http.MethodPost, "/api/feed/fanout", `{"author_id":"alice","post_id":"p1"}`), http.StatusGatewayTimeout)

	followers.err = status.Error(codes.Unavailable, "down")
	assertStatus(t, doReq(t, h, http.MethodPost, "/api/feed/fanout", `{"author_id":"alice","post_id":"p1"}`), http.StatusBadGateway)
}

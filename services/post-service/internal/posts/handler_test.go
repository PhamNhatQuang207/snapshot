package posts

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

	"github.com/PhamNhatQuang207/snapshot/pkg/auth"
	"github.com/PhamNhatQuang207/snapshot/pkg/auth/authtest"
)

const aliceID = "11111111-1111-4111-8111-111111111111"

type fakeMediaStore struct {
	existing map[string]bool
	lastKey  string
	lastCT   string
	lastSize int64
	presign  string
	err      error
}

func (f *fakeMediaStore) PresignUpload(ctx context.Context, key, contentType string, sizeBytes int64) (string, error) {
	if f.err != nil {
		return "", f.err
	}
	f.lastKey = key
	f.lastCT = contentType
	f.lastSize = sizeBytes
	if f.presign != "" {
		return f.presign, nil
	}
	return "https://s3.example/" + key, nil
}

func (f *fakeMediaStore) Exists(ctx context.Context, key string) (bool, error) {
	if f.err != nil {
		return false, f.err
	}
	return f.existing[key], nil
}

// newTestHandler wires the handler to a fresh fake login server and returns a valid token for alice.
func newTestHandler(t *testing.T, store Store) (http.Handler, string) {
	t.Helper()
	return newTestHandlerWithMedia(t, store, &fakeMediaStore{})
}

func newTestHandlerWithMedia(t *testing.T, store Store, media MediaStore) (http.Handler, string) {
	t.Helper()
	iss := authtest.NewIssuer(t)
	return NewHandler(store, media, auth.NewVerifier(iss.Config()), slog.New(slog.NewTextHandler(io.Discard, nil))), iss.Token(t, aliceID, "alice")
}

// doAs sends the request with `Authorization: Bearer <token>`.
func doAs(t *testing.T, h http.Handler, method, path, body, token string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func do(t *testing.T, h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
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
	got := decode[map[string]string](t, rec)["error"]
	if got != want {
		t.Fatalf("error = %q, want %q", got, want)
	}
}

func TestHealthz_Returns200EvenWhenStoreDown(t *testing.T) {
	h, _ := newTestHandler(t, &fakeStore{pingErr: errors.New("db down")})
	rec := do(t, h, http.MethodGet, "/healthz", "")
	assertStatus(t, rec, http.StatusOK)
	if got := decode[map[string]string](t, rec)["status"]; got != "ok" {
		t.Fatalf("status field = %q, want ok", got)
	}
}

func TestReadyz_Returns503WhenStoreUnavailable(t *testing.T) {
	h, _ := newTestHandler(t, &fakeStore{pingErr: errors.New("db down")})
	rec := do(t, h, http.MethodGet, "/readyz", "")
	assertStatus(t, rec, http.StatusServiceUnavailable)
	assertError(t, rec, "database unavailable")
}

func TestReadyz_Returns200WhenStoreOK(t *testing.T) {
	h, _ := newTestHandler(t, &fakeStore{})
	rec := do(t, h, http.MethodGet, "/readyz", "")
	assertStatus(t, rec, http.StatusOK)
	if got := decode[map[string]string](t, rec)["status"]; got != "ready" {
		t.Fatalf("status field = %q, want ready", got)
	}
}

func TestCreatePost_Returns201WithPost(t *testing.T) {
	h, tok := newTestHandler(t, &fakeStore{})
	rec := doAs(t, h, http.MethodPost, "/api/posts", `{"caption":"hello"}`, tok)
	assertStatus(t, rec, http.StatusCreated)
	p := decode[Post](t, rec)
	if p.Caption != "hello" || p.ID == "" {
		t.Fatalf("got %+v, want caption hello and non-empty id", p)
	}
}

func TestCreatePost_RejectsEmptyCaption(t *testing.T) {
	h, tok := newTestHandler(t, &fakeStore{})
	rec := doAs(t, h, http.MethodPost, "/api/posts", `{"caption":"   "}`, tok)
	assertStatus(t, rec, http.StatusBadRequest)
	assertError(t, rec, "caption is required")
}

func TestCreatePost_RejectsCaptionOver2200Runes(t *testing.T) {
	h, tok := newTestHandler(t, &fakeStore{})
	body, _ := json.Marshal(map[string]string{"caption": strings.Repeat("é", 2201)})
	rec := doAs(t, h, http.MethodPost, "/api/posts", string(body), tok)
	assertStatus(t, rec, http.StatusBadRequest)
	assertError(t, rec, "caption must be at most 2200 characters")
}

func TestCreatePost_Accepts2200Runes(t *testing.T) {
	h, tok := newTestHandler(t, &fakeStore{})
	body, _ := json.Marshal(map[string]string{"caption": strings.Repeat("é", 2200)})
	rec := doAs(t, h, http.MethodPost, "/api/posts", string(body), tok)
	assertStatus(t, rec, http.StatusCreated)
}

func TestCreatePost_RejectsMalformedJSON(t *testing.T) {
	h, tok := newTestHandler(t, &fakeStore{})
	rec := doAs(t, h, http.MethodPost, "/api/posts", `{`, tok)
	assertStatus(t, rec, http.StatusBadRequest)
	assertError(t, rec, "invalid JSON body")
}

func TestCreatePost_RejectsOversizedBody(t *testing.T) {
	h, tok := newTestHandler(t, &fakeStore{})
	body := `{"caption":"` + strings.Repeat("a", 17*1024) + `"}`
	rec := doAs(t, h, http.MethodPost, "/api/posts", body, tok)
	assertStatus(t, rec, http.StatusBadRequest)
	assertError(t, rec, "invalid JSON body")
}

func TestCreatePost_Returns500JSONOnStoreError(t *testing.T) {
	h, tok := newTestHandler(t, &fakeStore{createErr: errors.New("insert failed")})
	rec := doAs(t, h, http.MethodPost, "/api/posts", `{"caption":"hello"}`, tok)
	assertStatus(t, rec, http.StatusInternalServerError)
	assertError(t, rec, "internal error")
}

func TestListPosts_NewestFirst(t *testing.T) {
	now := time.Now().UTC()
	store := &fakeStore{posts: []Post{
		{ID: "1", Caption: "older", CreatedAt: now.Add(-time.Minute)},
		{ID: "2", Caption: "newer", CreatedAt: now},
	}}
	h, _ := newTestHandler(t, store)
	rec := do(t, h, http.MethodGet, "/api/posts", "")
	assertStatus(t, rec, http.StatusOK)
	got := decode[struct {
		Posts []Post `json:"posts"`
	}](t, rec).Posts
	if len(got) != 2 || got[0].Caption != "newer" || got[1].Caption != "older" {
		t.Fatalf("got %+v, want [newer older]", got)
	}
}

func TestListPosts_EmptyIsEmptyArray(t *testing.T) {
	h, _ := newTestHandler(t, &fakeStore{})
	rec := do(t, h, http.MethodGet, "/api/posts", "")
	assertStatus(t, rec, http.StatusOK)
	if strings.TrimSpace(rec.Body.String()) != `{"posts":[]}` {
		t.Fatalf("body = %s, want {\"posts\":[]}", rec.Body.String())
	}
}

func TestPosts_WrongMethodReturns405(t *testing.T) {
	h, _ := newTestHandler(t, &fakeStore{})
	rec := do(t, h, http.MethodDelete, "/api/posts", "")
	assertStatus(t, rec, http.StatusMethodNotAllowed)
}

func TestCreate_AuthorFromToken(t *testing.T) {
	h, tok := newTestHandler(t, &fakeStore{})
	// author_id in the body is ignored: the author is whoever the token says.
	rec := doAs(t, h, http.MethodPost, "/api/posts", `{"author_id":"someone-else","caption":"mine"}`, tok)
	assertStatus(t, rec, http.StatusCreated)
	if p := decode[Post](t, rec); p.AuthorID != aliceID || p.Caption != "mine" {
		t.Fatalf("got %+v, want author %s", p, aliceID)
	}
}

func TestCreate_NoToken(t *testing.T) {
	fs := &fakeStore{}
	h, _ := newTestHandler(t, fs)
	rec := do(t, h, http.MethodPost, "/api/posts", `{"author_id":"`+aliceID+`","caption":"sneaky"}`)
	assertStatus(t, rec, http.StatusUnauthorized)
	if posts, _ := fs.ListRecent(context.Background(), 10); len(posts) != 0 {
		t.Fatalf("stored %d posts without a token", len(posts))
	}
}

func TestList_Public(t *testing.T) {
	h, _ := newTestHandler(t, &fakeStore{})
	assertStatus(t, do(t, h, http.MethodGet, "/api/posts", ""), http.StatusOK)
}

func TestUploadURL_ValidationAndSuccess(t *testing.T) {
	media := &fakeMediaStore{}
	h, tok := newTestHandlerWithMedia(t, &fakeStore{}, media)

	assertStatus(t, do(t, h, http.MethodPost, "/api/posts/upload-url", `{"content_type":"image/png","size_bytes":2048}`), http.StatusUnauthorized)
	assertStatus(t, doAs(t, h, http.MethodPost, "/api/posts/upload-url", `{"content_type":"image/gif","size_bytes":2048}`, tok), http.StatusBadRequest)
	assertStatus(t, doAs(t, h, http.MethodPost, "/api/posts/upload-url", `{"content_type":"image/png","size_bytes":0}`, tok), http.StatusBadRequest)

	rec := doAs(t, h, http.MethodPost, "/api/posts/upload-url", `{"content_type":"image/png","size_bytes":2048}`, tok)
	assertStatus(t, rec, http.StatusOK)
	out := decode[map[string]string](t, rec)
	if !strings.HasPrefix(out["media_key"], "media/uploads/"+aliceID+"/") || !strings.HasSuffix(out["media_key"], ".png") {
		t.Fatalf("unexpected media_key %q", out["media_key"])
	}
	if out["upload_url"] == "" || media.lastCT != "image/png" || media.lastSize != 2048 {
		t.Fatalf("unexpected upload response or presign args: %+v (%q, %d)", out, media.lastCT, media.lastSize)
	}
}

func TestCreatePost_WithMediaValidation(t *testing.T) {
	photo := "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	validKey := "media/uploads/" + aliceID + "/" + photo + ".jpg"
	otherKey := "media/uploads/22222222-2222-4222-8222-222222222222/" + photo + ".jpg"

	media := &fakeMediaStore{existing: map[string]bool{validKey: true}}
	store := &fakeStore{}
	h, tok := newTestHandlerWithMedia(t, store, media)

	// Cross-user key rejected with 400.
	rec := doAs(t, h, http.MethodPost, "/api/posts", `{"caption":"hi","media_key":"`+otherKey+`"}`, tok)
	assertStatus(t, rec, http.StatusBadRequest)

	// Missing S3 object rejected with 400.
	missingKey := "media/uploads/" + aliceID + "/bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb.jpg"
	rec = doAs(t, h, http.MethodPost, "/api/posts", `{"caption":"hi","media_key":"`+missingKey+`"}`, tok)
	assertStatus(t, rec, http.StatusBadRequest)
	assertError(t, rec, "uploaded media not found")

	// Valid uploaded object succeeds and returns image_url + thumb_url.
	rec = doAs(t, h, http.MethodPost, "/api/posts", `{"caption":"with photo","media_key":"`+validKey+`"}`, tok)
	assertStatus(t, rec, http.StatusCreated)
	p := decode[Post](t, rec)
	if p.ImageURL != "/media/uploads/"+aliceID+"/"+photo+".jpg" || p.ThumbURL != "/media/thumbs/"+aliceID+"/"+photo+".jpg" {
		t.Fatalf("got media urls (%q, %q)", p.ImageURL, p.ThumbURL)
	}
}

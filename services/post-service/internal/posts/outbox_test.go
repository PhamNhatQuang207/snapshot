package posts

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/PhamNhatQuang207/snapshot/pkg/telemetry"
	"go.opentelemetry.io/otel/trace"
	"os"
	"reflect"
	"testing"
	"time"
)

const testAuthor = "11111111-1111-1111-1111-111111111111"

// newOutboxStore returns a store with empty tables. Like the other Postgres tests, it
// needs POSTS_TEST_DATABASE_URL to point at a disposable database.
func newOutboxStore(t *testing.T) *PostgresStore {
	t.Helper()
	url := os.Getenv("POSTS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("POSTS_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	store, err := NewPostgresStore(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	mustExec(t, store, "TRUNCATE posts.posts, posts.outbox")
	return store
}

func mustExec(t *testing.T, store *PostgresStore, sql string, args ...any) {
	t.Helper()
	if _, err := store.pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func mustCount(t *testing.T, store *PostgresStore, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := store.pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func mustCreate(t *testing.T, store *PostgresStore, authorID, caption string) Post {
	t.Helper()
	p, err := store.Create(context.Background(), authorID, caption, "")
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// mustSend runs SendNext with a publish that succeeds, and returns the published message.
func mustSend(t *testing.T, store *PostgresStore) OutboxMessage {
	t.Helper()
	var sent OutboxMessage
	found, err := store.SendNext(context.Background(), func(_ context.Context, m OutboxMessage) error {
		sent = m
		return nil
	})
	if err != nil || !found {
		t.Fatalf("SendNext = (%v, %v), want (true, nil)", found, err)
	}
	return sent
}

func TestPostgresOutbox_CreateIsAtomic(t *testing.T) {
	store := newOutboxStore(t)
	assertCounts := func(wantPosts, wantEvents int) {
		t.Helper()
		gotPosts := mustCount(t, store, "SELECT count(*) FROM posts.posts")
		gotEvents := mustCount(t, store, "SELECT count(*) FROM posts.outbox")
		if gotPosts != wantPosts || gotEvents != wantEvents {
			t.Fatalf("posts, events = %d, %d, want %d, %d", gotPosts, gotEvents, wantPosts, wantEvents)
		}
	}

	post := mustCreate(t, store, testAuthor, "with author")
	assertCounts(1, 1)
	var id, eventType, payload string
	if err := store.pool.QueryRow(context.Background(),
		"SELECT id::text, event_type, payload FROM posts.outbox").Scan(&id, &eventType, &payload); err != nil {
		t.Fatal(err)
	}
	var event Event
	if err := json.Unmarshal([]byte(payload), &event); err != nil {
		t.Fatal(err)
	}
	if event.ID != id || event.Type != "post.created" || eventType != "post.created" {
		t.Fatalf("event = %+v, row id = %s, row type = %s", event, id, eventType)
	}
	if event.Data.PostID != post.ID || event.Data.AuthorID != testAuthor || !event.OccurredAt.Equal(post.CreatedAt) {
		t.Fatalf("event = %+v, want it to describe post %+v", event, post)
	}

	mustCreate(t, store, "", "no author, so nobody to tell")
	assertCounts(2, 1)

	// If the event can't be saved, the post must not be saved either.
	mustExec(t, store, "ALTER TABLE posts.outbox ADD CONSTRAINT force_fail CHECK (false) NOT VALID")
	t.Cleanup(func() { mustExec(t, store, "ALTER TABLE posts.outbox DROP CONSTRAINT force_fail") })
	if _, err := store.Create(context.Background(), testAuthor, "must roll back", ""); err == nil {
		t.Fatal("Create succeeded although its event could not be saved")
	}
	assertCounts(2, 1)
}

func TestPostgresOutbox_TwoLoopsSkipLockedRows(t *testing.T) {
	store := newOutboxStore(t)
	mustCreate(t, store, testAuthor, "one")
	mustCreate(t, store, testAuthor, "two")

	var outer, inner OutboxMessage
	found, err := store.SendNext(context.Background(), func(_ context.Context, m OutboxMessage) error {
		outer = m
		inner = mustSend(t, store) // a second loop running while the first row is still locked
		return nil
	})
	if err != nil || !found {
		t.Fatalf("outer SendNext = (%v, %v), want (true, nil)", found, err)
	}
	if outer.ID == "" || inner.ID == "" || outer.ID == inner.ID {
		t.Fatalf("outer = %q, inner = %q, want two different events", outer.ID, inner.ID)
	}
	if n := mustCount(t, store, "SELECT count(*) FROM posts.outbox WHERE sent_at IS NOT NULL"); n != 2 {
		t.Fatalf("sent rows = %d, want 2", n)
	}
}

func TestPostgresOutbox_FailureDoesNotBlockLaterRows(t *testing.T) {
	store := newOutboxStore(t)
	mustCreate(t, store, testAuthor, "one")
	mustCreate(t, store, testAuthor, "two")

	errDown := errors.New("sns down")
	var failed OutboxMessage
	found, err := store.SendNext(context.Background(), func(_ context.Context, m OutboxMessage) error {
		failed = m
		return errDown
	})
	if !found || !errors.Is(err, errDown) {
		t.Fatalf("SendNext = (%v, %v), want (true, sns down)", found, err)
	}
	if n := mustCount(t, store, "SELECT count(*) FROM posts.outbox WHERE id = $1 AND sent_at IS NULL", failed.ID); n != 1 {
		t.Fatal("the failed event must stay unsent")
	}

	if next := mustSend(t, store); next.ID == failed.ID {
		t.Fatal("the failed event blocked the next one")
	}

	mustExec(t, store, "UPDATE posts.outbox SET next_attempt_at = now() WHERE id = $1", failed.ID)
	if retried := mustSend(t, store); !reflect.DeepEqual(retried, failed) {
		t.Fatalf("retry = %+v, want exactly the same message %+v", retried, failed)
	}
}

func TestPostgresOutbox_FinishesWhenCancelledMidPublish(t *testing.T) {
	store := newOutboxStore(t)
	mustCreate(t, store, testAuthor, "one")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	found, err := store.SendNext(ctx, func(pubCtx context.Context, _ OutboxMessage) error {
		cancel() // SIGTERM arrives while the event is being published
		if pubCtx.Err() != nil {
			t.Errorf("publish context was cancelled: %v", pubCtx.Err())
		}
		deadline, ok := pubCtx.Deadline()
		if !ok || time.Until(deadline) > 5*time.Second {
			t.Errorf("publish deadline = %v (set: %v), want at most 5s away", deadline, ok)
		}
		return nil
	})
	if err != nil || !found {
		t.Fatalf("SendNext = (%v, %v), want (true, nil)", found, err)
	}
	if n := mustCount(t, store, "SELECT count(*) FROM posts.outbox WHERE sent_at IS NOT NULL"); n != 1 {
		t.Fatalf("sent rows = %d, want 1", n)
	}
}

func TestPostgresOutbox_EmptyReturnsNotFound(t *testing.T) {
	store := newOutboxStore(t)
	found, err := store.SendNext(context.Background(), func(context.Context, OutboxMessage) error {
		t.Error("publish was called for an empty outbox")
		return nil
	})
	if found || err != nil {
		t.Fatalf("SendNext = (%v, %v), want (false, nil)", found, err)
	}
}

func TestCreateSavesTraceContext(t *testing.T) {
	store := newOutboxStore(t)
	useTestTracer(t)
	ctx, span := telemetry.Tracer().Start(context.Background(), "POST /api/posts")
	if _, err := store.Create(ctx, testAuthor, "traced", ""); err != nil {
		t.Fatal(err)
	}
	span.End()

	m := mustSend(t, store)
	got := trace.SpanContextFromContext(telemetry.FromCarrier(context.Background(), m.TraceContext))
	if got.TraceID() != span.SpanContext().TraceID() {
		t.Fatalf("saved trace ID = %s, want %s (TraceContext %v)", got.TraceID(), span.SpanContext().TraceID(), m.TraceContext)
	}
}

// Rows saved before the trace_context column existed get its default and must still be sent.
func TestSendNextLegacyRowWithoutTraceContext(t *testing.T) {
	store := newOutboxStore(t)
	mustExec(t, store, `INSERT INTO posts.outbox (id, event_type, payload) VALUES ('22222222-2222-2222-2222-222222222222', 'post.created', '{}')`)

	m := mustSend(t, store)
	if len(m.TraceContext) != 0 {
		t.Errorf("TraceContext = %v, want empty", m.TraceContext)
	}
	if n := mustCount(t, store, "SELECT count(*) FROM posts.outbox WHERE sent_at IS NOT NULL"); n != 1 {
		t.Errorf("sent rows = %d, want 1", n)
	}
}

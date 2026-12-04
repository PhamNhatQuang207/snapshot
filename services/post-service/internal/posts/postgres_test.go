package posts

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"
)

// Integration test: runs only when POSTS_TEST_DATABASE_URL points at a disposable
// Postgres (e.g. `docker compose up -d postgres`).
func TestPostgresStore_CreateListAndMigrateTwice(t *testing.T) {
	url := os.Getenv("POSTS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("POSTS_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()

	store, err := NewPostgresStore(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	for i := 0; i < 2; i++ { // migrations must be idempotent
		if err := store.Migrate(ctx); err != nil {
			t.Fatalf("migrate run %d: %v", i+1, err)
		}
	}
	if _, err := store.pool.Exec(ctx, "TRUNCATE posts.posts, posts.outbox"); err != nil {
		t.Fatal(err)
	}
	if err := store.Ping(ctx); err != nil {
		t.Fatalf("ping: %v", err)
	}

	first, err := store.Create(ctx, "", "first", "")
	if err != nil {
		t.Fatal(err)
	}
	photoKey := "media/uploads/11111111-1111-1111-1111-111111111111/aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa.png"
	second, err := store.Create(ctx, "11111111-1111-1111-1111-111111111111", "second", photoKey)
	if err != nil {
		t.Fatal(err)
	}
	if second.ID == "" || second.AuthorID != "11111111-1111-1111-1111-111111111111" || second.CreatedAt.IsZero() || second.ThumbURL != "/media/thumbs/11111111-1111-1111-1111-111111111111/aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa.jpg" {
		t.Fatalf("created post invalid: %+v", second)
	}

	got, err := store.ListRecent(ctx, ListLimit)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Caption != "second" || got[0].ImageURL != "/media/uploads/11111111-1111-1111-1111-111111111111/aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa.png" || got[1].Caption != "first" {
		t.Fatalf("got %+v, want [second first]", got)
	}

	// Batch GetByIDs returns matches and omits unknown UUIDs.
	byIDs, err := store.GetByIDs(ctx, []string{first.ID, "00000000-0000-0000-0000-000000000000", second.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(byIDs) != 2 || byIDs[0].ID != second.ID || byIDs[0].MediaKey != photoKey || byIDs[1].ID != first.ID {
		t.Fatalf("GetByIDs = %+v, want [second first]", byIDs)
	}

	// Invalid UUID returns ErrInvalidID.
	if _, err := store.GetByIDs(ctx, []string{"not-a-uuid"}); !errors.Is(err, ErrInvalidID) {
		t.Fatalf("GetByIDs invalid uuid err = %v, want ErrInvalidID", err)
	}
}

// Two pods starting on a brand-new database used to race on CREATE ... IF NOT EXISTS,
// and the loser crashed once (leftover from the Milestone 2B review).
func TestMigrate_ConcurrentOnFreshSchema(t *testing.T) {
	url := os.Getenv("POSTS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("POSTS_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	store, err := NewPostgresStore(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	for round := 0; round < 5; round++ {
		if _, err := store.pool.Exec(ctx, "DROP SCHEMA IF EXISTS posts CASCADE"); err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		errs := make(chan error, 4)
		for i := 0; i < 4; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if err := store.Migrate(ctx); err != nil {
					errs <- err
				}
			}()
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Fatalf("round %d: concurrent Migrate: %v", round, err)
		}
	}
}

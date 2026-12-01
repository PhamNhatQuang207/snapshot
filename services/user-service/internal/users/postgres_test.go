package users

import (
	"context"
	"errors"
	"os"
	"testing"
)

// Integration test: runs only when USERS_TEST_DATABASE_URL points at a disposable
// Postgres (e.g. `docker compose up -d postgres`).
func TestPostgresStore_UsersFollowsAndMigrateTwice(t *testing.T) {
	url := os.Getenv("USERS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("USERS_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()

	store, err := NewPostgresStore(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	for i := 0; i < 2; i++ {
		if err := store.Migrate(ctx); err != nil {
			t.Fatalf("migrate run %d: %v", i+1, err)
		}
	}
	if _, err := store.pool.Exec(ctx, "TRUNCATE users.follows, users.users"); err != nil {
		t.Fatal(err)
	}
	if err := store.Ping(ctx); err != nil {
		t.Fatalf("ping: %v", err)
	}

	alice, err := store.CreateUser(ctx, "alice", "Alice")
	if err != nil {
		t.Fatal(err)
	}
	bob, err := store.CreateUser(ctx, "bob", "Bob")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateUser(ctx, "alice", "Alice 2"); !errors.Is(err, ErrUsernameTaken) {
		t.Fatalf("duplicate username err = %v, want ErrUsernameTaken", err)
	}
	if _, _, err := store.Follow(ctx, alice.ID, alice.ID); !errors.Is(err, ErrSelfFollow) {
		t.Fatalf("self follow err = %v, want ErrSelfFollow", err)
	}
	if _, _, err := store.Follow(ctx, bob.ID, "00000000-0000-0000-0000-000000000000"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown followee err = %v, want ErrNotFound", err)
	}

	// First follow returns created=true and a non-zero timestamp; second returns created=false.
	createdAt, created, err := store.Follow(ctx, bob.ID, alice.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !created || createdAt.IsZero() {
		t.Fatalf("first follow = (%v, %v), want (non-zero, true)", createdAt, created)
	}
	if _, created, err := store.Follow(ctx, bob.ID, alice.ID); err != nil {
		t.Fatal(err)
	} else if created {
		t.Fatal("duplicate follow returned created=true, want false")
	}

	// Postgres reports this error while the rows are being read, not when the query starts.
	if _, err := store.ListFollowerIDs(ctx, "not-a-uuid"); !errors.Is(err, ErrInvalidID) {
		t.Fatalf("ListFollowerIDs invalid uuid err = %v, want ErrInvalidID", err)
	}

	followers, err := store.ListFollowerIDs(ctx, alice.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(followers) != 1 || followers[0] != bob.ID {
		t.Fatalf("followers = %v, want [%s]", followers, bob.ID)
	}

	if err := store.Unfollow(ctx, bob.ID, alice.ID); err != nil {
		t.Fatal(err)
	}
	followers, err = store.ListFollowerIDs(ctx, alice.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(followers) != 0 {
		t.Fatalf("followers after unfollow = %v, want []", followers)
	}

	// Re-following after unfollow creates a new follow row and returns created=true.
	recreatedAt, recreated, err := store.Follow(ctx, bob.ID, alice.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !recreated || recreatedAt.IsZero() {
		t.Fatalf("re-follow = (%v, %v), want (non-zero, true)", recreatedAt, recreated)
	}
}

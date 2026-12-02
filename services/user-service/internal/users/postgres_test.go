package users

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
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

	alice, err := store.EnsureUser(ctx, aliceID, "alice", "Alice")
	if err != nil {
		t.Fatal(err)
	}
	bob, err := store.EnsureUser(ctx, bobID, "bob", "Bob")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.EnsureUser(ctx, carolID, "alice", "Alice 2"); !errors.Is(err, ErrUsernameTaken) {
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

// testStore opens a store on USERS_TEST_DATABASE_URL, or skips the test.
func testStore(t *testing.T) *PostgresStore {
	t.Helper()
	url := os.Getenv("USERS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("USERS_TEST_DATABASE_URL not set")
	}
	store, err := NewPostgresStore(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	return store
}

// freshSchema drops the users schema so the next Migrate starts from an empty database.
func freshSchema(t *testing.T, store *PostgresStore) {
	t.Helper()
	if _, err := store.pool.Exec(context.Background(), "DROP SCHEMA IF EXISTS users CASCADE"); err != nil {
		t.Fatal(err)
	}
}

func TestEnsureUser_Idempotent(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	freshSchema(t, store)
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}

	first, err := store.EnsureUser(ctx, aliceID, "Alice", "Alice")
	if err != nil {
		t.Fatal(err)
	}
	// A later call with different claims returns the stored profile unchanged.
	second, err := store.EnsureUser(ctx, aliceID, "Alice", "Renamed")
	if err != nil {
		t.Fatal(err)
	}
	if first.ID != aliceID || !first.CreatedAt.Equal(second.CreatedAt) || second.DisplayName != "Alice" {
		t.Fatalf("first = %+v, second = %+v", first, second)
	}
}

// Two tabs of a brand-new user call /api/me at the same instant: every call must get the
// profile, none a 409. A start barrier makes the inserts truly overlap; 50 new users make it reliable.
func TestEnsureUser_ConcurrentSameID(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	freshSchema(t, store)
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}

	const users, callers = 50, 8
	for u := 0; u < users; u++ {
		id := fmt.Sprintf("00000000-0000-4000-8000-%012d", u)
		name := fmt.Sprintf("racer%d", u)
		start := make(chan struct{})
		var wg sync.WaitGroup
		errs := make(chan error, callers)
		for i := 0; i < callers; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				got, err := store.EnsureUser(ctx, id, name, name)
				if err == nil && got.ID != id {
					err = fmt.Errorf("got user %s, want %s", got.ID, id)
				}
				if err != nil {
					errs <- err
				}
			}()
		}
		close(start)
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Fatalf("user %d: concurrent EnsureUser: %v", u, err)
		}
	}
	var n int
	if err := store.pool.QueryRow(ctx, "SELECT count(*) FROM users.users").Scan(&n); err != nil || n != users {
		t.Fatalf("rows = %d, err = %v, want %d", n, err, users)
	}
}

// The database limit counts characters like Cognito does, not bytes.
func TestEnsureUser_128CharacterNonASCIIName(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	freshSchema(t, store)
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	name := strings.Repeat("ệ", 128) // 384 bytes
	if _, err := store.EnsureUser(ctx, aliceID, name, strings.Repeat("ệ", 64)); err != nil {
		t.Fatalf("128-character name: %v", err)
	}
}

func TestEnsureUser_UsernameTakenByOtherID(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	freshSchema(t, store)
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := store.EnsureUser(ctx, aliceID, "alice", "alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.EnsureUser(ctx, bobID, "alice", "alice"); !errors.Is(err, ErrUsernameTaken) {
		t.Fatalf("err = %v, want ErrUsernameTaken", err)
	}
}

// Two pods starting on a brand-new database used to race on CREATE ... IF NOT EXISTS,
// and the loser crashed once (leftover from the Milestone 2B review).
func TestMigrate_ConcurrentOnFreshSchema(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	for round := 0; round < 5; round++ {
		freshSchema(t, store)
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

func TestMigrate_WidensUsernameCheck(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	freshSchema(t, store)
	// The table as Milestone 2B created it: usernames limited to 32 characters.
	if _, err := store.pool.Exec(ctx, `
		CREATE SCHEMA users;
		CREATE TABLE users.users (
		  id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
		  username     text NOT NULL UNIQUE CHECK (char_length(username) BETWEEN 1 AND 32),
		  display_name text NOT NULL CHECK (char_length(display_name) BETWEEN 1 AND 64),
		  created_at   timestamptz NOT NULL DEFAULT now()
		)`); err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("a", 128)
	if _, err := store.EnsureUser(ctx, aliceID, long, "a"); err != nil {
		t.Fatalf("128-character username after migrate: %v", err)
	}
}

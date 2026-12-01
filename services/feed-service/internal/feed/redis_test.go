package feed

import (
	"context"
	"os"
	"slices"
	"testing"
	"time"
)

var baseTime = time.Date(2026, 12, 1, 8, 30, 0, 123450000, time.UTC)

// newRedisStore runs only when FEED_TEST_REDIS_ADDR points at a disposable Redis. It clears the
// given users' feeds before and after the test.
func newRedisStore(t *testing.T, userIDs ...string) *RedisStore {
	t.Helper()
	addr := os.Getenv("FEED_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("FEED_TEST_REDIS_ADDR not set")
	}
	store := NewRedisStore(addr, false)
	clear := func() {
		for _, id := range userIDs {
			if err := store.client.Del(context.Background(), feedKey(id), "feed:"+id).Err(); err != nil {
				t.Errorf("clear feed %s: %v", id, err)
			}
		}
	}
	t.Cleanup(func() { _ = store.Close() })
	t.Cleanup(clear) // runs before Close
	clear()
	return store
}

func add(t *testing.T, store *RedisStore, userIDs []string, postID string, createdAt time.Time, maxLen int) {
	t.Helper()
	if err := store.AddToFeeds(context.Background(), userIDs, postID, createdAt, maxLen); err != nil {
		t.Fatalf("AddToFeeds(%s): %v", postID, err)
	}
}

func assertFeed(t *testing.T, store *RedisStore, userID string, limit int, want ...string) {
	t.Helper()
	got, err := store.ListPostIDs(context.Background(), userID, limit)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("%s's feed (limit %d) = %v, want %v", userID, limit, got, want)
	}
}

func TestRedisStore_OrdersAndDeduplicates(t *testing.T) {
	users := []string{"test-bob", "test-carol"}
	store := newRedisStore(t, users...)

	// One microsecond apart, delivered out of order, with one delivered twice. The IDs sort the
	// other way ("old" > "new"), so this fails if the times lose their microseconds.
	add(t, store, users, "new", baseTime.Add(time.Microsecond), 100)
	add(t, store, users, "old", baseTime, 100)
	add(t, store, users, "new", baseTime.Add(time.Microsecond), 100)

	for _, user := range users {
		assertFeed(t, store, user, 50, "new", "old")
		assertFeed(t, store, user, 1, "new")
	}
}

func TestRedisStore_LateOldPostDoesNotEvictNewer(t *testing.T) {
	users := []string{"test-bob"}
	store := newRedisStore(t, users...)
	for i, id := range []string{"p2", "p3", "p4"} {
		add(t, store, users, id, baseTime.Add(time.Duration(i+2)*time.Second), 3)
	}
	add(t, store, users, "p1", baseTime.Add(time.Second), 3) // late, and older than everything in the full feed
	assertFeed(t, store, "test-bob", 50, "p4", "p3", "p2")
}

func TestRedisStore_OldListKeyDoesNotConflict(t *testing.T) {
	store := newRedisStore(t, "test-bob")
	// Milestone 2A stored each feed as a Redis list. Sorted-set commands on that key would fail.
	if err := store.client.LPush(context.Background(), "feed:test-bob", "legacy").Err(); err != nil {
		t.Fatal(err)
	}
	add(t, store, []string{"test-bob"}, "p1", baseTime, 100)
	assertFeed(t, store, "test-bob", 50, "p1")
}

package feed

import (
	"context"
	"os"
	"testing"
)

// Integration test: runs only when FEED_TEST_REDIS_ADDR points at a disposable Redis.
func TestRedisStore_PushListAndTrim(t *testing.T) {
	addr := os.Getenv("FEED_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("FEED_TEST_REDIS_ADDR not set")
	}
	ctx := context.Background()

	store := NewRedisStore(addr, false)
	defer func() { _ = store.Close() }()

	if err := store.Ping(ctx); err != nil {
		t.Fatalf("ping redis: %v", err)
	}
	_ = store.client.Del(ctx, feedKey("test-bob"), feedKey("test-carol")).Err()

	// Push 5 posts with maxLen=3 across two users; only the 3 newest should remain.
	for _, pid := range []string{"p1", "p2", "p3", "p4", "p5"} {
		if err := store.PushToFeeds(ctx, []string{"test-bob", "test-carol"}, pid, 3); err != nil {
			t.Fatalf("PushToFeeds(%s): %v", pid, err)
		}
	}

	gotBob, err := store.ListPostIDs(ctx, "test-bob", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(gotBob) != 3 || gotBob[0] != "p5" || gotBob[1] != "p4" || gotBob[2] != "p3" {
		t.Fatalf("bob feed = %v, want [p5 p4 p3]", gotBob)
	}

	gotCarol, err := store.ListPostIDs(ctx, "test-carol", 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(gotCarol) != 2 || gotCarol[0] != "p5" || gotCarol[1] != "p4" {
		t.Fatalf("carol feed (limit 2) = %v, want [p5 p4]", gotCarol)
	}
}

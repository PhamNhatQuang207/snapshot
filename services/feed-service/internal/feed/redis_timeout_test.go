package feed

import (
	"context"
	"net"
	"testing"
	"time"
)

// The consumer gives each message 10 seconds, so that it can finish before its visibility timeout
// and during shutdown. That only works if a stuck Redis call stops when its context does.
func TestRedisStore_StopsAtContextDeadline(t *testing.T) {
	// This server accepts connections but never replies.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		var conns []net.Conn // keep each connection open, so the client has to wait
		for {
			conn, err := ln.Accept()
			if err != nil {
				for _, c := range conns {
					_ = c.Close()
				}
				return
			}
			conns = append(conns, conn)
		}
	}()

	store := NewRedisStore(ln.Addr().String(), false)
	t.Cleanup(func() { _ = store.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	if err := store.AddToFeeds(ctx, []string{"bob"}, "p1", time.Now(), MaxFeedLen); err == nil {
		t.Fatal("AddToFeeds succeeded although Redis never replied")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("AddToFeeds took %v, want it to stop soon after its 200ms deadline", elapsed.Round(time.Millisecond))
	}
}

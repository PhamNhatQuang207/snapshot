package users

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"testing"

	userv1 "github.com/PhamNhatQuang207/snapshot/gen/go/snapshot/user/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

func startTestGRPC(t *testing.T, store Store) (*grpc.ClientConn, func()) {
	t.Helper()
	lis := bufconn.Listen(1 << 20)
	srv := grpc.NewServer()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	RegisterGRPC(srv, store, logger)

	go func() { _ = srv.Serve(lis) }()

	conn, err := grpc.NewClient(
		"passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return lis.DialContext(ctx)
		}),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		srv.Stop()
		_ = lis.Close()
		t.Fatal(err)
	}
	cleanup := func() {
		_ = conn.Close()
		srv.Stop()
		_ = lis.Close()
	}
	return conn, cleanup
}

func TestGRPC_GetFollowers(t *testing.T) {
	ctx := context.Background()
	fs := newFakeStore()
	alice, _ := fs.EnsureUser(ctx, aliceID, "alice", "Alice")
	bob, _ := fs.EnsureUser(ctx, bobID, "bob", "Bob")
	_, _, _ = fs.Follow(ctx, bob.ID, alice.ID)

	conn, cleanup := startTestGRPC(t, fs)
	defer cleanup()
	client := userv1.NewUserServiceClient(conn)

	// Returns follower IDs
	resp, err := client.GetFollowers(ctx, &userv1.GetFollowersRequest{UserId: alice.ID})
	if err != nil {
		t.Fatalf("GetFollowers failed: %v", err)
	}
	if len(resp.GetFollowerIds()) != 1 || resp.GetFollowerIds()[0] != bob.ID {
		t.Fatalf("got followers %v, want [%s]", resp.GetFollowerIds(), bob.ID)
	}

	// Empty list when user has no followers
	resp, err = client.GetFollowers(ctx, &userv1.GetFollowersRequest{UserId: bob.ID})
	if err != nil {
		t.Fatalf("GetFollowers empty failed: %v", err)
	}
	if len(resp.GetFollowerIds()) != 0 {
		t.Fatalf("got %v, want empty", resp.GetFollowerIds())
	}

	// Empty user_id -> InvalidArgument
	_, err = client.GetFollowers(ctx, &userv1.GetFollowersRequest{UserId: "  "})
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("empty user_id code = %v, want InvalidArgument", status.Code(err))
	}

	// Bad UUID -> InvalidArgument
	_, err = client.GetFollowers(ctx, &userv1.GetFollowersRequest{UserId: "bad-uuid"})
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("bad user_id code = %v, want InvalidArgument", status.Code(err))
	}

	// Store failure -> Internal
	fs.err = errors.New("boom")
	_, err = client.GetFollowers(ctx, &userv1.GetFollowersRequest{UserId: alice.ID})
	if status.Code(err) != codes.Internal {
		t.Fatalf("store error code = %v, want Internal", status.Code(err))
	}
}

func TestGRPC_HealthCheck(t *testing.T) {
	ctx := context.Background()
	fs := newFakeStore()
	fs.pingErr = errors.New("db down")

	conn, cleanup := startTestGRPC(t, fs)
	defer cleanup()
	hc := grpc_health_v1.NewHealthClient(conn)

	// Liveness stays SERVING even when DB is down.
	resp, err := hc.Check(ctx, &grpc_health_v1.HealthCheckRequest{Service: ""})
	if err != nil || resp.GetStatus() != grpc_health_v1.HealthCheckResponse_SERVING {
		t.Fatalf("liveness = (%v, %v), want SERVING", resp, err)
	}

	// Readiness returns NOT_SERVING when DB is down.
	resp, err = hc.Check(ctx, &grpc_health_v1.HealthCheckRequest{Service: "readiness"})
	if err != nil || resp.GetStatus() != grpc_health_v1.HealthCheckResponse_NOT_SERVING {
		t.Fatalf("readiness when DB down = (%v, %v), want NOT_SERVING", resp, err)
	}

	// Readiness returns SERVING when DB recovers.
	fs.pingErr = nil
	resp, err = hc.Check(ctx, &grpc_health_v1.HealthCheckRequest{Service: "readiness"})
	if err != nil || resp.GetStatus() != grpc_health_v1.HealthCheckResponse_SERVING {
		t.Fatalf("readiness when DB OK = (%v, %v), want SERVING", resp, err)
	}
}

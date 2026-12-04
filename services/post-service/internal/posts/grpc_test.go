package posts

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"testing"

	postv1 "github.com/PhamNhatQuang207/snapshot/gen/go/snapshot/post/v1"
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

func TestGRPC_GetPosts(t *testing.T) {
	ctx := context.Background()
	fs := &fakeStore{}
	p1, _ := fs.Create(ctx, "user-1", "first", "")
	_, _ = fs.Create(ctx, "user-2", "second", "")
	p3, _ := fs.Create(ctx, "user-1", "third", "media/uploads/user-1/aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa.jpg")

	conn, cleanup := startTestGRPC(t, fs)
	defer cleanup()
	client := postv1.NewPostServiceClient(conn)

	// Returns matching posts and omits unknown IDs.
	resp, err := client.GetPosts(ctx, &postv1.GetPostsRequest{PostIds: []string{p1.ID, "missing-id", p3.ID}})
	if err != nil {
		t.Fatalf("GetPosts failed: %v", err)
	}
	got := resp.GetPosts()
	if len(got) != 2 || got[0].GetId() != p3.ID || got[1].GetId() != p1.ID {
		t.Fatalf("got posts = %+v, want [%s, %s]", got, p3.ID, p1.ID)
	}
	if got[0].GetAuthorId() != "user-1" || got[0].GetCaption() != "third" || !got[0].GetCreatedAt().IsValid() || got[0].GetMediaKey() != p3.MediaKey {
		t.Fatalf("unexpected post fields: %+v", got[0])
	}

	// Empty slice returns empty response.
	resp, err = client.GetPosts(ctx, &postv1.GetPostsRequest{})
	if err != nil {
		t.Fatalf("GetPosts empty failed: %v", err)
	}
	if len(resp.GetPosts()) != 0 {
		t.Fatalf("got %d posts, want 0", len(resp.GetPosts()))
	}

	// Rejects empty ID string.
	_, err = client.GetPosts(ctx, &postv1.GetPostsRequest{PostIds: []string{p1.ID, "  "}})
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("empty id code = %v, want InvalidArgument", status.Code(err))
	}

	// Rejects invalid UUID.
	_, err = client.GetPosts(ctx, &postv1.GetPostsRequest{PostIds: []string{"bad-uuid"}})
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("bad uuid code = %v, want InvalidArgument", status.Code(err))
	}

	// Rejects oversized batch.
	tooMany := make([]string, MaxBatchIDs+1)
	for i := range tooMany {
		tooMany[i] = fmt.Sprintf("id-%d", i)
	}
	_, err = client.GetPosts(ctx, &postv1.GetPostsRequest{PostIds: tooMany})
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("oversized batch code = %v, want InvalidArgument", status.Code(err))
	}

	// Store failure maps to Internal.
	fs.getErr = errors.New("db exploded")
	_, err = client.GetPosts(ctx, &postv1.GetPostsRequest{PostIds: []string{p1.ID}})
	if status.Code(err) != codes.Internal {
		t.Fatalf("store error code = %v, want Internal", status.Code(err))
	}
}

func TestGRPC_HealthCheck(t *testing.T) {
	ctx := context.Background()
	fs := &fakeStore{pingErr: errors.New("db down")}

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

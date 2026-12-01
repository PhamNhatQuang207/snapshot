package notifications

import (
	"context"
	"net"
	"testing"
	"time"

	userv1 "github.com/PhamNhatQuang207/snapshot/gen/go/snapshot/user/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

type stubUserServer struct {
	userv1.UnimplementedUserServiceServer
	delay     time.Duration
	followers []string
}

func (s *stubUserServer) GetFollowers(ctx context.Context, _ *userv1.GetFollowersRequest) (*userv1.GetFollowersResponse, error) {
	if s.delay > 0 {
		select {
		case <-time.After(s.delay):
		case <-ctx.Done():
			return nil, status.FromContextError(ctx.Err()).Err()
		}
	}
	return &userv1.GetFollowersResponse{FollowerIds: s.followers}, nil
}

func dialBufconn(t *testing.T, register func(*grpc.Server)) (*grpc.ClientConn, func()) {
	t.Helper()
	lis := bufconn.Listen(1 << 20)
	srv := grpc.NewServer()
	register(srv)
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
	return conn, func() {
		_ = conn.Close()
		srv.Stop()
		_ = lis.Close()
	}
}

func TestGRPCUserClient_SuccessAndDeadlineExceeded(t *testing.T) {
	ctx := context.Background()
	userStub := &stubUserServer{followers: []string{"bob", "carol"}}

	conn, cleanup := dialBufconn(t, func(s *grpc.Server) {
		userv1.RegisterUserServiceServer(s, userStub)
	})
	defer cleanup()

	uc := NewGRPCUserClient(conn, time.Second)
	followers, err := uc.GetFollowers(ctx, "alice")
	if err != nil || len(followers) != 2 || followers[0] != "bob" || followers[1] != "carol" {
		t.Fatalf("GetFollowers = (%v, %v), want [bob carol]", followers, err)
	}

	userStub.delay = 200 * time.Millisecond
	slowUC := NewGRPCUserClient(conn, 25*time.Millisecond)
	_, err = slowUC.GetFollowers(ctx, "alice")
	if status.Code(err) != codes.DeadlineExceeded {
		t.Fatalf("slow GetFollowers code = %v, want DeadlineExceeded", status.Code(err))
	}
}

package feed

import (
	"context"
	"net"
	"testing"
	"time"

	postv1 "github.com/PhamNhatQuang207/snapshot/gen/go/snapshot/post/v1"
	userv1 "github.com/PhamNhatQuang207/snapshot/gen/go/snapshot/user/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type stubUserServer struct {
	userv1.UnimplementedUserServiceServer
	delay     time.Duration
	followers []string
}

func (s *stubUserServer) GetFollowers(ctx context.Context, req *userv1.GetFollowersRequest) (*userv1.GetFollowersResponse, error) {
	if s.delay > 0 {
		select {
		case <-time.After(s.delay):
		case <-ctx.Done():
			return nil, status.FromContextError(ctx.Err()).Err()
		}
	}
	return &userv1.GetFollowersResponse{FollowerIds: s.followers}, nil
}

type stubPostServer struct {
	postv1.UnimplementedPostServiceServer
	delay time.Duration
	posts []*postv1.Post
}

func (s *stubPostServer) GetPosts(ctx context.Context, req *postv1.GetPostsRequest) (*postv1.GetPostsResponse, error) {
	if s.delay > 0 {
		select {
		case <-time.After(s.delay):
		case <-ctx.Done():
			return nil, status.FromContextError(ctx.Err()).Err()
		}
	}
	return &postv1.GetPostsResponse{Posts: s.posts}, nil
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

func TestGRPCClients_SuccessAndDeadlineExceeded(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)

	userStub := &stubUserServer{followers: []string{"bob", "carol"}}
	postStub := &stubPostServer{posts: []*postv1.Post{
		{Id: "p1", AuthorId: "alice", Caption: "hi", CreatedAt: timestamppb.New(now)},
	}}

	conn, cleanup := dialBufconn(t, func(s *grpc.Server) {
		userv1.RegisterUserServiceServer(s, userStub)
		postv1.RegisterPostServiceServer(s, postStub)
	})
	defer cleanup()

	uc := NewGRPCUserClient(conn, time.Second)
	followers, err := uc.GetFollowers(ctx, "alice")
	if err != nil || len(followers) != 2 {
		t.Fatalf("GetFollowers = (%v, %v), want 2 followers", followers, err)
	}

	pc := NewGRPCPostClient(conn, time.Second)
	posts, err := pc.GetPosts(ctx, []string{"p1"})
	if err != nil || len(posts) != 1 || posts[0].Caption != "hi" || !posts[0].CreatedAt.Equal(now) {
		t.Fatalf("GetPosts = (%+v, %v), want 1 matching post", posts, err)
	}

	// Enforce deadline timeout
	userStub.delay = 200 * time.Millisecond
	slowUC := NewGRPCUserClient(conn, 25*time.Millisecond)
	_, err = slowUC.GetFollowers(ctx, "alice")
	if status.Code(err) != codes.DeadlineExceeded {
		t.Fatalf("slow GetFollowers code = %v, want DeadlineExceeded", status.Code(err))
	}

	postStub.delay = 200 * time.Millisecond
	slowPC := NewGRPCPostClient(conn, 25*time.Millisecond)
	_, err = slowPC.GetPosts(ctx, []string{"p1"})
	if status.Code(err) != codes.DeadlineExceeded {
		t.Fatalf("slow GetPosts code = %v, want DeadlineExceeded", status.Code(err))
	}
}

func TestGRPCPostClient_GetPostsMapsMediaKey(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	postStub := &stubPostServer{posts: []*postv1.Post{
		{Id: "p1", AuthorId: "alice", Caption: "photo", MediaKey: "media/uploads/u1/p1.png", CreatedAt: timestamppb.New(now)},
		{Id: "p2", AuthorId: "alice", Caption: "text", MediaKey: "", CreatedAt: timestamppb.New(now)},
	}}
	conn, cleanup := dialBufconn(t, func(s *grpc.Server) {
		postv1.RegisterPostServiceServer(s, postStub)
	})
	defer cleanup()

	pc := NewGRPCPostClient(conn, time.Second)
	got, err := pc.GetPosts(ctx, []string{"p1", "p2"})
	if err != nil {
		t.Fatalf("GetPosts failed: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("len = %d, want 2", len(got))
	}
	if got[0].ImageURL != "/media/uploads/u1/p1.png" || got[0].ThumbURL != "/media/thumbs/u1/p1.jpg" {
		t.Fatalf("photo post urls = (%q, %q)", got[0].ImageURL, got[0].ThumbURL)
	}
	if got[1].ImageURL != "" || got[1].ThumbURL != "" {
		t.Fatalf("text post unexpected urls = (%q, %q)", got[1].ImageURL, got[1].ThumbURL)
	}
}

package feed

import (
	"context"
	"github.com/PhamNhatQuang207/snapshot/pkg/telemetry"
	"time"

	postv1 "github.com/PhamNhatQuang207/snapshot/gen/go/snapshot/post/v1"
	userv1 "github.com/PhamNhatQuang207/snapshot/gen/go/snapshot/user/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

// Client-side round_robin load balancing ensures gRPC requests spread across all pods
// behind a Kubernetes Headless Service instead of sticking to one HTTP/2 connection.
const roundRobinServiceConfig = `{"loadBalancingConfig":[{"round_robin":{}}]}`

// DialGRPC configures a non-blocking gRPC client channel with client-side round_robin balancing.
func DialGRPC(target string) (*grpc.ClientConn, error) {
	return grpc.NewClient(
		target,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithDefaultServiceConfig(roundRobinServiceConfig),
		telemetry.GRPCDialOption(), // a client span per call, and traceparent in the call metadata
	)
}

// GRPCUserClient calls UserService over gRPC with an enforced deadline.
type GRPCUserClient struct {
	client  userv1.UserServiceClient
	timeout time.Duration
}

// NewGRPCUserClient constructs a GRPCUserClient over conn.
func NewGRPCUserClient(conn grpc.ClientConnInterface, timeout time.Duration) *GRPCUserClient {
	return &GRPCUserClient{
		client:  userv1.NewUserServiceClient(conn),
		timeout: timeout,
	}
}

// GetFollowers fetches follower IDs for userID within c.timeout.
func (c *GRPCUserClient) GetFollowers(ctx context.Context, userID string) ([]string, error) {
	rpcCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	resp, err := c.client.GetFollowers(rpcCtx, &userv1.GetFollowersRequest{UserId: userID})
	if err != nil {
		return nil, err
	}
	return resp.GetFollowerIds(), nil
}

// GRPCPostClient calls PostService over gRPC with an enforced deadline.
type GRPCPostClient struct {
	client  postv1.PostServiceClient
	timeout time.Duration
}

// NewGRPCPostClient constructs a GRPCPostClient over conn.
func NewGRPCPostClient(conn grpc.ClientConnInterface, timeout time.Duration) *GRPCPostClient {
	return &GRPCPostClient{
		client:  postv1.NewPostServiceClient(conn),
		timeout: timeout,
	}
}

// GetPosts batch-hydrates posts by ID within c.timeout.
func (c *GRPCPostClient) GetPosts(ctx context.Context, postIDs []string) ([]Post, error) {
	if len(postIDs) == 0 {
		return []Post{}, nil
	}
	rpcCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	resp, err := c.client.GetPosts(rpcCtx, &postv1.GetPostsRequest{PostIds: postIDs})
	if err != nil {
		return nil, err
	}
	raw := resp.GetPosts()
	out := make([]Post, 0, len(raw))
	for _, p := range raw {
		var createdAt time.Time
		if p.GetCreatedAt() != nil {
			createdAt = p.GetCreatedAt().AsTime()
		}
		imgURL, thumbURL := MediaURLs(p.GetMediaKey())
		out = append(out, Post{
			ID:        p.GetId(),
			AuthorID:  p.GetAuthorId(),
			Caption:   p.GetCaption(),
			ImageURL:  imgURL,
			ThumbURL:  thumbURL,
			CreatedAt: createdAt,
		})
	}
	return out, nil
}

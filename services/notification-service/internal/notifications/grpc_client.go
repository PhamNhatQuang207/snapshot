package notifications

import (
	"context"
	"github.com/PhamNhatQuang207/snapshot/pkg/telemetry"
	"time"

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

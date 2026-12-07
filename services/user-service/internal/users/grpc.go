package users

import (
	"context"
	"errors"
	"log/slog"
	"strings"

	userv1 "github.com/PhamNhatQuang207/snapshot/gen/go/snapshot/user/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"
)

// GRPCServer implements snapshot.user.v1.UserService.
type GRPCServer struct {
	userv1.UnimplementedUserServiceServer
	store  Store
	logger *slog.Logger
}

// NewGRPCServer constructs a UserService gRPC server backed by store.
func NewGRPCServer(store Store, logger *slog.Logger) *GRPCServer {
	return &GRPCServer{store: store, logger: logger}
}

// GetFollowers returns the IDs of users following req.UserId.
func (s *GRPCServer) GetFollowers(ctx context.Context, req *userv1.GetFollowersRequest) (*userv1.GetFollowersResponse, error) {
	userID := strings.TrimSpace(req.GetUserId())
	if userID == "" {
		return nil, status.Error(codes.InvalidArgument, "user_id is required")
	}
	ids, err := s.store.ListFollowerIDs(ctx, userID)
	if err != nil {
		if errors.Is(err, ErrInvalidID) {
			return nil, status.Error(codes.InvalidArgument, "invalid user_id")
		}
		s.logger.ErrorContext(ctx, "grpc GetFollowers failed", "user_id", userID, "err", err)
		return nil, status.Error(codes.Internal, "internal error")
	}
	return &userv1.GetFollowersResponse{FollowerIds: ids}, nil
}

// HealthServer implements the standard Kubernetes gRPC health check protocol.
// "readiness" checks database reachability; "" and "liveness" confirm the process is up.
type HealthServer struct {
	grpc_health_v1.UnimplementedHealthServer
	store  Store
	logger *slog.Logger
}

// Check evaluates liveness or readiness depending on req.Service.
func (s *HealthServer) Check(ctx context.Context, req *grpc_health_v1.HealthCheckRequest) (*grpc_health_v1.HealthCheckResponse, error) {
	if req.GetService() == "readiness" {
		if err := s.store.Ping(ctx); err != nil {
			s.logger.WarnContext(ctx, "grpc readiness check failed", "err", err)
			return &grpc_health_v1.HealthCheckResponse{
				Status: grpc_health_v1.HealthCheckResponse_NOT_SERVING,
			}, nil
		}
	}
	return &grpc_health_v1.HealthCheckResponse{
		Status: grpc_health_v1.HealthCheckResponse_SERVING,
	}, nil
}

// RegisterGRPC registers UserService and the standard gRPC Health service on srv.
func RegisterGRPC(srv *grpc.Server, store Store, logger *slog.Logger) {
	userv1.RegisterUserServiceServer(srv, NewGRPCServer(store, logger))
	grpc_health_v1.RegisterHealthServer(srv, &HealthServer{store: store, logger: logger})
}

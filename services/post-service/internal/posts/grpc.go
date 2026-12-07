package posts

import (
	"context"
	"errors"
	"log/slog"
	"strings"

	postv1 "github.com/PhamNhatQuang207/snapshot/gen/go/snapshot/post/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// GRPCServer implements snapshot.post.v1.PostService.
type GRPCServer struct {
	postv1.UnimplementedPostServiceServer
	store  Store
	logger *slog.Logger
}

// NewGRPCServer constructs a PostService gRPC server backed by store.
func NewGRPCServer(store Store, logger *slog.Logger) *GRPCServer {
	return &GRPCServer{store: store, logger: logger}
}

// GetPosts returns posts matching req.PostIds in batch.
func (s *GRPCServer) GetPosts(ctx context.Context, req *postv1.GetPostsRequest) (*postv1.GetPostsResponse, error) {
	rawIDs := req.GetPostIds()
	if len(rawIDs) == 0 {
		return &postv1.GetPostsResponse{}, nil
	}
	if len(rawIDs) > MaxBatchIDs {
		return nil, status.Error(codes.InvalidArgument, "too many post_ids")
	}

	ids := make([]string, 0, len(rawIDs))
	for _, raw := range rawIDs {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return nil, status.Error(codes.InvalidArgument, "post_ids must not contain empty strings")
		}
		ids = append(ids, trimmed)
	}

	list, err := s.store.GetByIDs(ctx, ids)
	if err != nil {
		if errors.Is(err, ErrInvalidID) {
			return nil, status.Error(codes.InvalidArgument, "invalid post_id")
		}
		s.logger.ErrorContext(ctx, "grpc GetPosts failed", "count", len(ids), "err", err)
		return nil, status.Error(codes.Internal, "internal error")
	}

	out := make([]*postv1.Post, 0, len(list))
	for _, p := range list {
		out = append(out, &postv1.Post{
			Id:        p.ID,
			AuthorId:  p.AuthorID,
			Caption:   p.Caption,
			MediaKey:  p.MediaKey,
			CreatedAt: timestamppb.New(p.CreatedAt),
		})
	}
	return &postv1.GetPostsResponse{Posts: out}, nil
}

// HealthServer implements the standard Kubernetes gRPC health check protocol.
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

// RegisterGRPC registers PostService and the standard gRPC Health service on srv.
func RegisterGRPC(srv *grpc.Server, store Store, logger *slog.Logger) {
	postv1.RegisterPostServiceServer(srv, NewGRPCServer(store, logger))
	grpc_health_v1.RegisterHealthServer(srv, &HealthServer{store: store, logger: logger})
}

// Command server runs post-service (REST HTTP + internal gRPC).
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/PhamNhatQuang207/snapshot/pkg/auth"
	"github.com/PhamNhatQuang207/snapshot/pkg/telemetry"
	"github.com/PhamNhatQuang207/snapshot/services/post-service/internal/httpserver"
	"github.com/PhamNhatQuang207/snapshot/services/post-service/internal/posts"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/sns"
	"golang.org/x/sync/errgroup"
	"google.golang.org/grpc"
)

func main() {
	tel, err := telemetry.Setup(context.Background(), "post-service")
	if err != nil {
		slog.New(slog.NewJSONHandler(os.Stdout, nil)).Error("telemetry setup failed", "err", err)
		os.Exit(1)
	}
	err = run(tel)
	// Flush buffered spans and logs; 3s keeps the whole shutdown inside the pod's grace period.
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	if shutdownErr := tel.Shutdown(ctx); shutdownErr != nil {
		tel.Logger.Warn("telemetry flush failed", "err", shutdownErr)
	}
	cancel()
	if err != nil {
		tel.Logger.Error("post-service stopped", "err", err)
		os.Exit(1)
	}
}

func run(tel *telemetry.Telemetry) error {
	logger := tel.Logger
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		return errors.New("DATABASE_URL is required")
	}
	topicARN := os.Getenv("EVENTS_TOPIC_ARN")
	if topicARN == "" {
		return errors.New("EVENTS_TOPIC_ARN is required")
	}
	// Pods can't look up their region from instance metadata, so it must be set.
	if os.Getenv("AWS_REGION") == "" {
		return errors.New("AWS_REGION is required")
	}
	mediaBucket := os.Getenv("MEDIA_BUCKET")
	if mediaBucket == "" {
		return errors.New("MEDIA_BUCKET is required")
	}
	mediaPublicEndpoint := os.Getenv("MEDIA_PUBLIC_ENDPOINT")
	// Login tokens are checked here; without an issuer and client ID the service refuses to start.
	authCfg, err := auth.ConfigFromEnv()
	if err != nil {
		return err
	}
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	grpcPort := os.Getenv("GRPC_PORT")
	if grpcPort == "" {
		grpcPort = "9090"
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	// Credentials come from Pod Identity on AWS and from dummy values locally.
	awsCfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		return err
	}
	telemetry.InstrumentAWS(&awsCfg) // a span for every SNS and S3 call

	store, err := posts.NewPostgresStore(ctx, databaseURL)
	if err != nil {
		return err
	}
	defer store.Close()

	// If the database is unreachable at startup, exit; Kubernetes restarts with backoff.
	migrateCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := store.Migrate(migrateCtx); err != nil {
		return err
	}

	media := posts.NewS3MediaStore(mediaBucket, mediaPublicEndpoint, awsCfg)

	srv := &http.Server{
		Addr:              ":" + port,
		Handler:           telemetry.HTTPHandler(posts.NewHandler(store, media, auth.NewVerifier(authCfg), logger)),
		ReadHeaderTimeout: 5 * time.Second,
	}
	grpcSrv := grpc.NewServer(telemetry.GRPCServerOption())
	posts.RegisterGRPC(grpcSrv, store, logger)

	relay := posts.NewRelay(store, posts.NewSNSPublisher(sns.NewFromConfig(awsCfg), topicARN), time.Second, logger)

	logger.Info("post-service listening", "http_port", port, "grpc_port", grpcPort, "topic_arn", topicARN, "pid", os.Getpid())
	// If either part fails, the group stops the other and the process exits, so Kubernetes restarts
	// it. Wait returns only after both have stopped, so the store is still open while they finish.
	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() error { return relay.Run(gctx) })
	g.Go(func() error { return tel.ServeMetrics(gctx, ":9464") }) // Prometheus scrapes this port
	g.Go(func() error {
		return httpserver.RunWithGRPC(gctx, srv, grpcSrv, ":"+grpcPort, 20*time.Second)
	})
	if err := g.Wait(); err != nil {
		return err
	}
	logger.Info("post-service shut down cleanly")
	return nil
}

// Command server runs feed-service (REST HTTP + Redis + gRPC clients).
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
	"github.com/PhamNhatQuang207/snapshot/services/feed-service/internal/consumer"
	"github.com/PhamNhatQuang207/snapshot/services/feed-service/internal/feed"
	"github.com/PhamNhatQuang207/snapshot/services/feed-service/internal/httpserver"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"golang.org/x/sync/errgroup"
)

func main() {
	tel, err := telemetry.Setup(context.Background(), "feed-service")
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
		tel.Logger.Error("feed-service stopped", "err", err)
		os.Exit(1)
	}
}

func run(tel *telemetry.Telemetry) error {
	logger := tel.Logger
	redisAddr := os.Getenv("REDIS_ADDR")
	if redisAddr == "" {
		return errors.New("REDIS_ADDR is required")
	}
	userGRPCAddr := os.Getenv("USER_GRPC_ADDR")
	if userGRPCAddr == "" {
		return errors.New("USER_GRPC_ADDR is required")
	}
	postGRPCAddr := os.Getenv("POST_GRPC_ADDR")
	if postGRPCAddr == "" {
		return errors.New("POST_GRPC_ADDR is required")
	}
	queueURL := os.Getenv("FEED_QUEUE_URL")
	if queueURL == "" {
		return errors.New("FEED_QUEUE_URL is required")
	}
	// Pods can't look up their region from instance metadata, so it must be set.
	if os.Getenv("AWS_REGION") == "" {
		return errors.New("AWS_REGION is required")
	}
	// Login tokens are checked here; without an issuer and client ID the service refuses to start.
	authCfg, err := auth.ConfigFromEnv()
	if err != nil {
		return err
	}
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	useTLS := os.Getenv("REDIS_TLS") == "true"

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	// Credentials come from Pod Identity on AWS and from dummy values locally.
	awsCfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		return err
	}
	telemetry.InstrumentAWS(&awsCfg) // a span for every SQS call

	store := feed.NewRedisStore(redisAddr, useTLS)
	defer func() { _ = store.Close() }()

	userConn, err := feed.DialGRPC(userGRPCAddr)
	if err != nil {
		return err
	}
	defer func() { _ = userConn.Close() }()

	postConn, err := feed.DialGRPC(postGRPCAddr)
	if err != nil {
		return err
	}
	defer func() { _ = postConn.Close() }()

	followers := feed.NewGRPCUserClient(userConn, feed.DefaultRPCTimeout)
	posts := feed.NewGRPCPostClient(postConn, feed.DefaultRPCTimeout)

	srv := &http.Server{
		Addr:              ":" + port,
		Handler:           telemetry.HTTPHandler(feed.NewHandler(store, posts, auth.NewVerifier(authCfg), logger)),
		ReadHeaderTimeout: 5 * time.Second,
	}
	events := consumer.New(sqs.NewFromConfig(awsCfg), queueURL, feed.NewEventHandler(store, followers), logger)

	logger.Info("feed-service listening",
		"port", port,
		"redis_addr", redisAddr,
		"redis_tls", useTLS,
		"user_grpc", userGRPCAddr,
		"post_grpc", postGRPCAddr,
		"queue_url", queueURL,
		"pid", os.Getpid(),
	)
	// If either part fails, the group stops the other and the process exits, so Kubernetes restarts
	// it. Wait returns only after both have stopped, so Redis and gRPC stay open while they finish.
	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() error { return events.Run(gctx) })
	g.Go(func() error { return tel.ServeMetrics(gctx, ":9464") }) // Prometheus scrapes this port
	g.Go(func() error { return httpserver.Run(gctx, srv, 20*time.Second) })
	if err := g.Wait(); err != nil {
		return err
	}
	logger.Info("feed-service shut down cleanly")
	return nil
}

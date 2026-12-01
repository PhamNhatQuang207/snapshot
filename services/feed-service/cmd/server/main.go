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

	"github.com/PhamNhatQuang207/snapshot/services/feed-service/internal/feed"
	"github.com/PhamNhatQuang207/snapshot/services/feed-service/internal/httpserver"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(logger); err != nil {
		logger.Error("feed-service stopped", "err", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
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
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	useTLS := os.Getenv("REDIS_TLS") == "true"

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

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
	_ = followers // used by the SQS consumer, added next
	posts := feed.NewGRPCPostClient(postConn, feed.DefaultRPCTimeout)

	srv := &http.Server{
		Addr:              ":" + port,
		Handler:           feed.NewHandler(store, posts, logger),
		ReadHeaderTimeout: 5 * time.Second,
	}
	logger.Info("feed-service listening",
		"port", port,
		"redis_addr", redisAddr,
		"redis_tls", useTLS,
		"user_grpc", userGRPCAddr,
		"post_grpc", postGRPCAddr,
		"pid", os.Getpid(),
	)
	if err := httpserver.Run(ctx, srv, 20*time.Second); err != nil {
		return err
	}
	logger.Info("feed-service shut down cleanly")
	return nil
}

// Command server runs notification-service (REST HTTP + SQS consumer + DynamoDB inbox).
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
	"github.com/PhamNhatQuang207/snapshot/services/notification-service/internal/consumer"
	"github.com/PhamNhatQuang207/snapshot/services/notification-service/internal/httpserver"
	"github.com/PhamNhatQuang207/snapshot/services/notification-service/internal/notifications"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"golang.org/x/sync/errgroup"
)

func main() {
	tel, err := telemetry.Setup(context.Background(), "notification-service")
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
		tel.Logger.Error("notification-service stopped", "err", err)
		os.Exit(1)
	}
}

func run(tel *telemetry.Telemetry) error {
	logger := tel.Logger
	queueURL := os.Getenv("NOTIFICATION_QUEUE_URL")
	if queueURL == "" {
		return errors.New("NOTIFICATION_QUEUE_URL is required")
	}
	table := os.Getenv("NOTIFICATIONS_TABLE")
	if table == "" {
		return errors.New("NOTIFICATIONS_TABLE is required")
	}
	userGRPCAddr := os.Getenv("USER_GRPC_ADDR")
	if userGRPCAddr == "" {
		return errors.New("USER_GRPC_ADDR is required")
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

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	// Credentials come from Pod Identity on AWS and from dummy values locally.
	awsCfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		return err
	}
	telemetry.InstrumentAWS(&awsCfg) // a span for every SQS and DynamoDB call

	store := notifications.NewDynamoStore(dynamodb.NewFromConfig(awsCfg), table)

	userConn, err := notifications.DialGRPC(userGRPCAddr)
	if err != nil {
		return err
	}
	defer func() { _ = userConn.Close() }()
	followers := notifications.NewGRPCUserClient(userConn, notifications.DefaultRPCTimeout)

	srv := &http.Server{
		Addr:              ":" + port,
		Handler:           telemetry.HTTPHandler(notifications.NewHandler(store, auth.NewVerifier(authCfg), logger)),
		ReadHeaderTimeout: 5 * time.Second,
	}
	events := consumer.New(sqs.NewFromConfig(awsCfg), queueURL, notifications.NewEventHandler(store, followers), logger)

	logger.Info("notification-service listening",
		"port", port,
		"queue_url", queueURL,
		"table", table,
		"user_grpc", userGRPCAddr,
		"pid", os.Getpid(),
	)
	// If either part fails, the group stops the other and the process exits so Kubernetes restarts it.
	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() error { return events.Run(gctx) })
	g.Go(func() error { return tel.ServeMetrics(gctx, ":9464") }) // Prometheus scrapes this port
	g.Go(func() error { return httpserver.Run(gctx, srv, 20*time.Second) })
	if err := g.Wait(); err != nil {
		return err
	}
	logger.Info("notification-service shut down cleanly")
	return nil
}

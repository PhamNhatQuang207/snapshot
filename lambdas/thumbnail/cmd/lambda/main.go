// Command lambda handles S3 ObjectCreated events on AWS Lambda to generate photo thumbnails.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"os"

	"github.com/PhamNhatQuang207/snapshot/lambdas/thumbnail/internal/thumb"
	"github.com/aws/aws-lambda-go/events"
	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

type processFunc func(ctx context.Context, bucket, key string) error

func handleS3Event(ctx context.Context, ev events.S3Event, process processFunc) error {
	for _, rec := range ev.Records {
		key, err := url.QueryUnescape(rec.S3.Object.Key)
		if err != nil {
			return fmt.Errorf("unescape s3 key %q: %w", rec.S3.Object.Key, err)
		}
		if err := process(ctx, rec.S3.Bucket.Name, key); err != nil {
			return err
		}
	}
	return nil
}

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	cfg, err := config.LoadDefaultConfig(context.Background())
	if err != nil {
		logger.Error("load aws config", "err", err)
		os.Exit(1)
	}
	proc := thumb.NewProcessor(thumb.NewS3ObjectStore(s3.NewFromConfig(cfg)))
	lambda.Start(func(ctx context.Context, ev events.S3Event) error {
		if err := handleS3Event(ctx, ev, proc.Process); err != nil {
			logger.Error("thumbnail processing failed", "err", err)
			return err
		}
		return nil
	})
}

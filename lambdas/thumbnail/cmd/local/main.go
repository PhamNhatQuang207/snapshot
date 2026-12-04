// Command local polls Moto's SQS queue for S3 ObjectCreated events and generates thumbnails locally.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/PhamNhatQuang207/snapshot/lambdas/thumbnail/internal/thumb"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
)

type processFunc func(ctx context.Context, bucket, key string) error

type sqsS3Payload struct {
	Event   string `json:"Event"`
	Records []struct {
		S3 struct {
			Bucket struct {
				Name string `json:"name"`
			} `json:"bucket"`
			Object struct {
				Key string `json:"key"`
			} `json:"object"`
		} `json:"s3"`
	} `json:"Records"`
}

func processSQSMessage(ctx context.Context, body string, process processFunc) error {
	var msg sqsS3Payload
	if err := json.Unmarshal([]byte(body), &msg); err != nil {
		return fmt.Errorf("decode s3 event body: %w", err)
	}
	if msg.Event == "s3:TestEvent" {
		return nil
	}
	for _, rec := range msg.Records {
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

func run(logger *slog.Logger) error {
	queueURL := os.Getenv("THUMBNAIL_QUEUE_URL")
	if queueURL == "" {
		return errors.New("THUMBNAIL_QUEUE_URL is required")
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	cfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		return err
	}
	s3c := s3.NewFromConfig(cfg, func(o *s3.Options) {
		if os.Getenv("AWS_ENDPOINT_URL") != "" {
			o.UsePathStyle = true
		}
	})
	sqsc := sqs.NewFromConfig(cfg)
	proc := thumb.NewProcessor(thumb.NewS3ObjectStore(s3c))

	logger.Info("thumbnail-worker listening", "queue_url", queueURL)
	for ctx.Err() == nil {
		out, err := sqsc.ReceiveMessage(ctx, &sqs.ReceiveMessageInput{
			QueueUrl:            aws.String(queueURL),
			MaxNumberOfMessages: 10,
			WaitTimeSeconds:     10,
		})
		if err != nil {
			if ctx.Err() != nil {
				break
			}
			logger.Warn("receive sqs message failed", "err", err)
			select {
			case <-ctx.Done():
			case <-time.After(time.Second):
			}
			continue
		}
		for _, m := range out.Messages {
			if err := processSQSMessage(ctx, aws.ToString(m.Body), proc.Process); err != nil {
				logger.Error("process s3 notification failed", "err", err)
				continue
			}
			if _, err := sqsc.DeleteMessage(ctx, &sqs.DeleteMessageInput{
				QueueUrl:      aws.String(queueURL),
				ReceiptHandle: m.ReceiptHandle,
			}); err != nil && ctx.Err() == nil {
				logger.Warn("delete sqs message failed", "err", err)
			}
		}
	}
	logger.Info("thumbnail-worker stopped cleanly")
	return nil
}

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(logger); err != nil {
		logger.Error("thumbnail-worker failed", "err", err)
		os.Exit(1)
	}
}

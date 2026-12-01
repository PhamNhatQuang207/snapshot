// Package consumer reads messages from one SQS queue and passes each one to a handler.
package consumer

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/aws/aws-sdk-go-v2/service/sqs/types"
)

// Handling and deleting a message takes at most 15 seconds. That is less than the queue's 30-second
// visibility timeout, so another pod can't receive it meanwhile, and less than the 20-second
// shutdown limit.
const (
	handleTimeout = 10 * time.Second
	deleteTimeout = 5 * time.Second
)

// SQSAPI is the part of the SQS client we use.
type SQSAPI interface {
	ReceiveMessage(ctx context.Context, in *sqs.ReceiveMessageInput, opts ...func(*sqs.Options)) (*sqs.ReceiveMessageOutput, error)
	DeleteMessage(ctx context.Context, in *sqs.DeleteMessageInput, opts ...func(*sqs.Options)) (*sqs.DeleteMessageOutput, error)
}

// Handler processes one message body. It must be safe to repeat, because SQS can deliver a message
// more than once. Returning an error leaves the message in the queue to be retried.
type Handler func(ctx context.Context, body []byte) error

// Consumer reads one queue.
type Consumer struct {
	client     SQSAPI
	queueURL   string
	handle     Handler
	logger     *slog.Logger
	retryDelay time.Duration // wait after a failed receive
}

// New returns a consumer for queueURL.
func New(client SQSAPI, queueURL string, handle Handler, logger *slog.Logger) *Consumer {
	return &Consumer{client: client, queueURL: queueURL, handle: handle, logger: logger, retryDelay: 2 * time.Second}
}

// Run handles messages until ctx is cancelled, then returns nil. Errors never stop it. Cancelling
// ends a long poll immediately, but a message already being handled is finished first.
func (c *Consumer) Run(ctx context.Context) error {
	for ctx.Err() == nil {
		out, err := c.client.ReceiveMessage(ctx, &sqs.ReceiveMessageInput{
			QueueUrl: aws.String(c.queueURL),
			// One at a time: in a batch, a message's visibility timeout would run out
			// while it waited behind the others.
			MaxNumberOfMessages: 1,
			WaitTimeSeconds:     20, // long polling: fewer empty responses, and so fewer paid requests
		})
		if err != nil {
			if ctx.Err() != nil {
				return nil // shutting down
			}
			c.logger.Error("receive from queue failed, will retry", "err", err)
			select {
			case <-ctx.Done():
			case <-time.After(c.retryDelay):
			}
			continue
		}
		for _, m := range out.Messages {
			c.process(context.WithoutCancel(ctx), m)
		}
	}
	return nil
}

func (c *Consumer) process(ctx context.Context, m types.Message) {
	body := []byte(aws.ToString(m.Body))
	// Used only for logging. The handler checks the event, so a malformed body is fine here.
	var event struct {
		ID   string `json:"id"`
		Type string `json:"type"`
	}
	_ = json.Unmarshal(body, &event)
	logger := c.logger.With("event_id", event.ID, "event_type", event.Type, "message_id", aws.ToString(m.MessageId))

	handleCtx, cancel := context.WithTimeout(ctx, handleTimeout)
	defer cancel()
	if err := c.handle(handleCtx, body); err != nil {
		logger.Error("event handling failed, SQS will retry it or move it to the DLQ", "err", err)
		return
	}

	deleteCtx, cancelDelete := context.WithTimeout(ctx, deleteTimeout)
	defer cancelDelete()
	if _, err := c.client.DeleteMessage(deleteCtx, &sqs.DeleteMessageInput{
		QueueUrl:      aws.String(c.queueURL),
		ReceiptHandle: m.ReceiptHandle,
	}); err != nil {
		logger.Error("event handled but not deleted, so it will be delivered again", "err", err)
		return
	}
	logger.Info("event handled")
}

package posts

import (
	"context"
	"github.com/PhamNhatQuang207/snapshot/pkg/telemetry"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	"log/slog"
	"time"
)

// OutboxSender is the part of PostgresStore the relay needs.
type OutboxSender interface {
	SendNext(ctx context.Context, publish PublishFunc) (bool, error)
}

// Relay is the background loop that publishes saved events.
type Relay struct {
	store   OutboxSender
	publish PublishFunc
	poll    time.Duration
	logger  *slog.Logger
}

// NewRelay returns a relay that waits for poll when the outbox is empty or a send fails.
func NewRelay(store OutboxSender, publish PublishFunc, poll time.Duration, logger *slog.Logger) *Relay {
	return &Relay{store: store, publish: publish, poll: poll, logger: logger}
}

// Run sends events until ctx is cancelled, then returns nil. Errors never stop it: during an SNS
// or database outage, it keeps retrying while the API stays up.
func (r *Relay) Run(ctx context.Context) error {
	for ctx.Err() == nil {
		found, err := r.store.SendNext(ctx, r.publishAndLog)
		if err != nil {
			r.logger.Error("outbox send failed, will retry", "err", err)
		} else if found {
			continue // there may be more events waiting
		}
		select {
		case <-ctx.Done():
		case <-time.After(r.poll):
		}
	}
	return nil
}

// publishAndLog publishes m inside the trace of the request that saved it, so one trace shows the
// request, this publish and the consumers' work.
func (r *Relay) publishAndLog(ctx context.Context, m OutboxMessage) error {
	ctx, span := telemetry.Tracer().Start(telemetry.FromCarrier(ctx, m.TraceContext), m.Type+" publish",
		trace.WithSpanKind(trace.SpanKindProducer))
	defer span.End()
	logger := r.logger.With("event_id", m.ID, "event_type", m.Type)
	if err := r.publish(ctx, m); err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, "publish failed")
		logger.ErrorContext(ctx, "event publish failed", "err", err)
		return err
	}
	logger.InfoContext(ctx, "event published")
	return nil
}

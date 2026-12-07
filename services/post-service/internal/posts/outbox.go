package posts

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	// sendTimeout bounds one SendNext call, including its database work, so it fits
	// inside the 20-second shutdown limit.
	sendTimeout = 10 * time.Second
	// publishTimeout stops a slow SNS call from holding the row lock for long.
	publishTimeout = 5 * time.Second
)

// OutboxMessage is a saved event that is ready to publish. TraceContext is the trace it was saved
// in (see telemetry.Carrier); it is empty for events saved without one.
type OutboxMessage struct {
	ID, Type, Payload string
	TraceContext      map[string]string
}

// PublishFunc sends one event. It may be called again with the same message.
type PublishFunc func(ctx context.Context, m OutboxMessage) error

// SendNext publishes the next due event and marks it as sent. found is false when none is due.
//
// SKIP LOCKED lets several pods run this at once without taking the same event. A crash after
// publishing but before the commit sends the event again, so consumers must handle repeats.
// If publishing fails, the event moves back 5 seconds so it can't block the others.
// Cancelling ctx doesn't interrupt a send that has already started; the time limits do.
func (s *PostgresStore) SendNext(ctx context.Context, publish PublishFunc) (found bool, err error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), sendTimeout)
	defer cancel()

	var publishErr error
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var m OutboxMessage
		err := tx.QueryRow(ctx,
			`SELECT id::text, event_type, payload, trace_context FROM posts.outbox
			 WHERE sent_at IS NULL AND next_attempt_at <= now()
			 ORDER BY next_attempt_at, created_at
			 LIMIT 1 FOR UPDATE SKIP LOCKED`,
		).Scan(&m.ID, &m.Type, &m.Payload, &m.TraceContext)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("claim outbox event: %w", err)
		}
		found = true

		publishCtx, cancelPublish := context.WithTimeout(ctx, publishTimeout)
		defer cancelPublish()
		update := `UPDATE posts.outbox SET sent_at = clock_timestamp() WHERE id = $1`
		if publishErr = publish(publishCtx, m); publishErr != nil {
			update = `UPDATE posts.outbox SET next_attempt_at = clock_timestamp() + interval '5 seconds' WHERE id = $1`
		}
		if _, err := tx.Exec(ctx, update, m.ID); err != nil {
			return fmt.Errorf("update outbox event %s: %w", m.ID, err)
		}
		return nil
	})
	// Join keeps both errors: the publish can fail and then saving its retry time can fail too.
	return found, errors.Join(publishErr, err)
}

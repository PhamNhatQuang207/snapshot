package posts

import (
	"bytes"
	"context"
	"errors"
	"github.com/PhamNhatQuang207/snapshot/pkg/telemetry"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"
)

type sendResult struct {
	found bool
	err   error
}

// fakeSender returns its results in order, then reports an empty outbox. It records when each call happens.
type fakeSender struct {
	results []sendResult
	calls   chan time.Time
	n       int
}

func newFakeSender(results ...sendResult) *fakeSender {
	return &fakeSender{results: results, calls: make(chan time.Time, 100)}
}

func (f *fakeSender) SendNext(context.Context, PublishFunc) (bool, error) {
	f.calls <- time.Now()
	f.n++
	if f.n <= len(f.results) {
		r := f.results[f.n-1]
		return r.found, r.err
	}
	return false, nil
}

func waitForCall(t *testing.T, calls <-chan time.Time) time.Time {
	t.Helper()
	select {
	case at := <-calls:
		return at
	case <-time.After(time.Second):
		t.Fatal("SendNext was not called within 1s")
		return time.Time{}
	}
}

// startRelay runs r and returns a function that cancels it and checks that Run returns nil within 1s.
func startRelay(t *testing.T, r *Relay) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	done := make(chan error, 1)
	go func() { done <- r.Run(ctx) }()
	return func() {
		t.Helper()
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("Run = %v, want nil after cancellation", err)
			}
		case <-time.After(time.Second):
			t.Fatal("Run did not stop within 1s")
		}
	}
}

func discardLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func noPublish(context.Context, OutboxMessage) error { return nil }

func TestRelay_SendsBacklogWithoutWaiting(t *testing.T) {
	sender := newFakeSender(sendResult{found: true}, sendResult{found: true}, sendResult{found: true})
	stop := startRelay(t, NewRelay(sender, noPublish, time.Hour, discardLogger()))
	for range 4 { // 3 events, then the empty result
		waitForCall(t, sender.calls)
	}
	stop()
}

func TestRelay_WaitsAndContinuesAfterError(t *testing.T) {
	const poll = 20 * time.Millisecond
	sender := newFakeSender(sendResult{found: true, err: errors.New("sns down")})
	stop := startRelay(t, NewRelay(sender, noPublish, poll, discardLogger()))
	first := waitForCall(t, sender.calls)
	second := waitForCall(t, sender.calls)
	if gap := second.Sub(first); gap < poll {
		t.Errorf("retried after %v, want at least %v", gap, poll)
	}
	stop()
}

func TestRelay_StopsOnCancel(t *testing.T) {
	sender := newFakeSender()
	stop := startRelay(t, NewRelay(sender, noPublish, time.Hour, discardLogger()))
	waitForCall(t, sender.calls) // the relay is now waiting for an hour
	stop()
}

// publishingSender calls publish once, as PostgresStore.SendNext does.
type publishingSender struct {
	message OutboxMessage
	done    chan struct{}
	called  bool
}

func (p *publishingSender) SendNext(ctx context.Context, publish PublishFunc) (bool, error) {
	if p.called {
		return false, nil
	}
	p.called = true
	defer close(p.done)
	return true, publish(ctx, p.message)
}

func TestRelay_LogsEventIDAndType(t *testing.T) {
	for name, publishErr := range map[string]error{"success": nil, "failure": errors.New("sns down")} {
		t.Run(name, func(t *testing.T) {
			var logs bytes.Buffer
			sender := &publishingSender{
				message: OutboxMessage{ID: "event-1", Type: EventPostCreated, Payload: "{}"},
				done:    make(chan struct{}),
			}
			publish := func(context.Context, OutboxMessage) error { return publishErr }
			stop := startRelay(t, NewRelay(sender, publish, time.Hour, slog.New(slog.NewJSONHandler(&logs, nil))))
			<-sender.done
			stop() // Run has returned, so reading logs is safe

			line, _, _ := strings.Cut(logs.String(), "\n")
			for _, want := range []string{`"event_id":"event-1"`, `"event_type":"post.created"`} {
				if !strings.Contains(line, want) {
					t.Errorf("log %q does not contain %s", line, want)
				}
			}
			if publishErr != nil && !strings.Contains(line, "sns down") {
				t.Errorf("failure log %q does not contain the error", line)
			}
		})
	}
}

// oneMessageSender hands m to publish once, then reports an empty outbox.
type oneMessageSender struct {
	m    OutboxMessage
	sent bool
}

func (s *oneMessageSender) SendNext(ctx context.Context, publish PublishFunc) (bool, error) {
	if s.sent {
		return false, nil
	}
	s.sent = true
	return true, publish(ctx, s.m)
}

func TestRelayPublishesInsideSavedTrace(t *testing.T) {
	rec := useTestTracer(t)
	reqCtx, reqSpan := telemetry.Tracer().Start(context.Background(), "POST /api/posts")
	reqSpan.End()
	m := OutboxMessage{ID: "event-1", Type: EventPostCreated, Payload: "{}", TraceContext: telemetry.Carrier(reqCtx)}

	published := make(chan context.Context, 1)
	publish := func(ctx context.Context, _ OutboxMessage) error { published <- ctx; return nil }
	stop := startRelay(t, NewRelay(&oneMessageSender{m: m}, publish, time.Hour, discardLogger()))
	var pubCtx context.Context
	select {
	case pubCtx = <-published:
	case <-time.After(time.Second):
		t.Fatal("publish was not called")
	}
	stop()

	sc := trace.SpanContextFromContext(pubCtx)
	if sc.TraceID() != reqSpan.SpanContext().TraceID() {
		t.Fatalf("publish trace ID = %s, want the saved request trace %s", sc.TraceID(), reqSpan.SpanContext().TraceID())
	}
	var span sdktrace.ReadOnlySpan
	for _, s := range rec.Ended() {
		if s.SpanContext().SpanID() == sc.SpanID() {
			span = s
		}
	}
	if span == nil {
		t.Fatal("the span publish ran in was not ended/recorded")
	}
	if span.Name() != "post.created publish" || span.SpanKind() != trace.SpanKindProducer {
		t.Errorf("span = %q kind %v, want %q kind Producer", span.Name(), span.SpanKind(), "post.created publish")
	}
	if span.Parent().SpanID() != reqSpan.SpanContext().SpanID() {
		t.Errorf("parent = %s, want the request span %s", span.Parent().SpanID(), reqSpan.SpanContext().SpanID())
	}
}

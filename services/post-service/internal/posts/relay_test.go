package posts

import (
	"bytes"
	"context"
	"errors"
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

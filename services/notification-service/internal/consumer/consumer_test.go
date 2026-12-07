package consumer

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/aws/aws-sdk-go-v2/service/sqs/types"
)

const (
	testQueue = "http://sqs.test/queue"
	testBody  = `{"id":"event-1","type":"post.created"}`
)

type receiveResult struct {
	body  string
	attrs map[string]types.MessageAttributeValue
	err   error
}

// fakeSQS returns its results in order, then blocks like an empty long poll until cancelled.
// Message n (from 1) has ID "m<n>" and receipt handle "r<n>".
type fakeSQS struct {
	mu        sync.Mutex
	results   []receiveResult
	deleteErr error // returned by the first delete only

	receives   []*sqs.ReceiveMessageInput
	receivedAt []time.Time
	deleted    []string
	deleteCtx  error         // the delete context's Err() at the time of the call
	idle       chan struct{} // closed when the script is finished and the long poll blocks
}

func newFakeSQS(results ...receiveResult) *fakeSQS {
	return &fakeSQS{results: results, idle: make(chan struct{})}
}

func (f *fakeSQS) ReceiveMessage(ctx context.Context, in *sqs.ReceiveMessageInput, _ ...func(*sqs.Options)) (*sqs.ReceiveMessageOutput, error) {
	f.mu.Lock()
	f.receives = append(f.receives, in)
	f.receivedAt = append(f.receivedAt, time.Now())
	n := len(f.receives)
	if n <= len(f.results) {
		defer f.mu.Unlock()
		r := f.results[n-1]
		if r.err != nil {
			return nil, r.err
		}
		suffix := string(rune('0' + n))
		return &sqs.ReceiveMessageOutput{Messages: []types.Message{{
			Body:              aws.String(r.body),
			MessageAttributes: r.attrs,
			MessageId:         aws.String("m" + suffix),
			ReceiptHandle:     aws.String("r" + suffix),
		}}}, nil
	}
	if n == len(f.results)+1 {
		close(f.idle)
	}
	f.mu.Unlock()
	<-ctx.Done()
	return nil, ctx.Err()
}

func (f *fakeSQS) DeleteMessage(ctx context.Context, in *sqs.DeleteMessageInput, _ ...func(*sqs.Options)) (*sqs.DeleteMessageOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deleted = append(f.deleted, aws.ToString(in.ReceiptHandle))
	f.deleteCtx = ctx.Err()
	if len(f.deleted) == 1 && f.deleteErr != nil {
		return nil, f.deleteErr
	}
	return &sqs.DeleteMessageOutput{}, nil
}

func discardLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// start runs a consumer. stop cancels it and checks that Run returns nil within 1s; after that,
// the test can safely read anything the consumer wrote.
func start(t *testing.T, client SQSAPI, handle Handler, logger *slog.Logger) (cancel func(), stop func()) {
	t.Helper()
	c := New(client, testQueue, handle, logger)
	c.retryDelay = 10 * time.Millisecond
	ctx, cancelCtx := context.WithCancel(context.Background())
	t.Cleanup(cancelCtx)
	done := make(chan error, 1)
	go func() { done <- c.Run(ctx) }()
	return cancelCtx, func() {
		t.Helper()
		cancelCtx()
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

func wait(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

func TestConsumer_DeletesAfterSuccess(t *testing.T) {
	client := newFakeSQS(receiveResult{body: testBody})
	handle := func(ctx context.Context, body []byte) error {
		client.mu.Lock()
		defer client.mu.Unlock()
		if len(client.deleted) != 0 {
			t.Error("the message was deleted before it was handled")
		}
		if string(body) != testBody {
			t.Errorf("body = %q, want %q", body, testBody)
		}
		if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > 10*time.Second {
			t.Errorf("handler deadline = %v (set: %v), want at most 10s away", deadline, ok)
		}
		return nil
	}
	_, stop := start(t, client, handle, discardLogger())
	wait(t, client.idle, "the message to be handled")
	stop()

	if !slices.Equal(client.deleted, []string{"r1"}) {
		t.Errorf("deleted = %v, want [r1]", client.deleted)
	}
	in := client.receives[0]
	if aws.ToString(in.QueueUrl) != testQueue || in.MaxNumberOfMessages != 1 || in.WaitTimeSeconds != 20 {
		t.Errorf("receive input = %+v, want one message and a 20s wait from %s", in, testQueue)
	}
}

func TestConsumer_KeepsMessageAfterFailure(t *testing.T) {
	client := newFakeSQS(receiveResult{body: "bad"}, receiveResult{body: "good"})
	var handled []string
	handle := func(_ context.Context, body []byte) error {
		handled = append(handled, string(body))
		if string(body) == "bad" {
			return errors.New("redis down")
		}
		return nil
	}
	_, stop := start(t, client, handle, discardLogger())
	wait(t, client.idle, "both messages to be handled")
	stop()

	if !slices.Equal(handled, []string{"bad", "good"}) {
		t.Errorf("handled = %v, want [bad good]", handled)
	}
	if !slices.Equal(client.deleted, []string{"r2"}) {
		t.Errorf("deleted = %v, want only the message that was handled: [r2]", client.deleted)
	}
}

func TestConsumer_ContinuesAfterAWSErrors(t *testing.T) {
	client := newFakeSQS(
		receiveResult{err: errors.New("sqs down")},
		receiveResult{body: "first"}, // its delete fails
		receiveResult{body: "second"},
	)
	client.deleteErr = errors.New("sqs down")
	var handled []string
	handle := func(_ context.Context, body []byte) error {
		handled = append(handled, string(body))
		return nil
	}
	_, stop := start(t, client, handle, discardLogger())
	wait(t, client.idle, "both messages to be handled")
	stop()

	if !slices.Equal(handled, []string{"first", "second"}) {
		t.Errorf("handled = %v, want [first second]", handled)
	}
	if gap := client.receivedAt[1].Sub(client.receivedAt[0]); gap < 10*time.Millisecond {
		t.Errorf("retried %v after a receive error, want at least 10ms", gap)
	}
}

func TestConsumer_FinishesMessageOnShutdown(t *testing.T) {
	client := newFakeSQS(receiveResult{body: testBody})
	started, release := make(chan struct{}), make(chan struct{})
	var handlerCtxErr error
	handle := func(ctx context.Context, _ []byte) error {
		close(started)
		<-release
		handlerCtxErr = ctx.Err()
		return nil
	}
	cancel, stop := start(t, client, handle, discardLogger())
	wait(t, started, "the handler to start")
	cancel() // SIGTERM arrives while the message is being handled
	close(release)
	stop()

	if handlerCtxErr != nil {
		t.Errorf("handler context = %v, want it to stay active", handlerCtxErr)
	}
	if !slices.Equal(client.deleted, []string{"r1"}) || client.deleteCtx != nil {
		t.Errorf("deleted = %v with context error %v, want [r1] with an active context", client.deleted, client.deleteCtx)
	}
}

func TestConsumer_CancelsLongPoll(t *testing.T) {
	client := newFakeSQS()
	var logs bytes.Buffer
	handle := func(context.Context, []byte) error { return nil }
	_, stop := start(t, client, handle, slog.New(slog.NewJSONHandler(&logs, nil)))
	wait(t, client.idle, "the long poll to start")
	stop() // fails if Run takes more than 1s
	if logs.Len() != 0 {
		t.Errorf("a normal shutdown was logged as an error: %s", logs.String())
	}
}

func TestConsumer_LogsEventIDAndType(t *testing.T) {
	errDown := errors.New("dependency down")
	eventFields := []string{`"event_id":"event-1"`, `"event_type":"post.created"`, `"message_id":"m1"`}
	for name, tc := range map[string]struct {
		body                 string
		handleErr, deleteErr error
		want                 []string
	}{
		"success":         {body: testBody, want: eventFields},
		"handler failure": {body: testBody, handleErr: errDown, want: append([]string{"dependency down", `"level":"ERROR"`}, eventFields...)},
		"delete failure":  {body: testBody, deleteErr: errDown, want: append([]string{"dependency down", `"level":"ERROR"`}, eventFields...)},
		"malformed body":  {body: `{`, handleErr: errDown, want: []string{`"message_id":"m1"`, "dependency down"}},
	} {
		t.Run(name, func(t *testing.T) {
			client := newFakeSQS(receiveResult{body: tc.body})
			client.deleteErr = tc.deleteErr
			var logs bytes.Buffer
			handle := func(context.Context, []byte) error { return tc.handleErr }
			_, stop := start(t, client, handle, slog.New(slog.NewJSONHandler(&logs, nil)))
			wait(t, client.idle, "the message to be handled")
			stop()

			line, _, _ := strings.Cut(logs.String(), "\n")
			for _, want := range tc.want {
				if !strings.Contains(line, want) {
					t.Errorf("log %q does not contain %s", line, want)
				}
			}
		})
	}
}

package telemetry

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
)

// The consumers' SQS long poll runs outside any request. Each empty poll must not become a
// one-span trace of its own; calls made while handling a message or request must still be traced.
func TestInstrumentAWSTracesOnlyInsideATrace(t *testing.T) {
	rec, _ := useTestProviders(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/x-amz-json-1.0")
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	cfg := aws.Config{
		Region:       "us-east-1",
		Credentials:  credentials.NewStaticCredentialsProvider("test", "test", ""),
		BaseEndpoint: aws.String(srv.URL),
	}
	InstrumentAWS(&cfg)
	client := sqs.NewFromConfig(cfg)
	poll := func(ctx context.Context) {
		t.Helper()
		if _, err := client.ReceiveMessage(ctx, &sqs.ReceiveMessageInput{QueueUrl: aws.String(srv.URL + "/q")}); err != nil {
			t.Fatal(err)
		}
	}

	poll(context.Background())
	if n := len(rec.Ended()); n != 0 {
		t.Fatalf("got %d spans for a call outside any trace, want 0", n)
	}

	ctx, parent := Tracer().Start(context.Background(), "post.created process")
	poll(ctx)
	parent.End()
	spans := rec.Ended()
	if len(spans) != 2 {
		t.Fatalf("got %d spans inside a trace, want 2 (the SQS call and its parent)", len(spans))
	}
	if spans[0].Parent().SpanID() != parent.SpanContext().SpanID() {
		t.Errorf("SQS span %q is not a child of the request span", spans[0].Name())
	}
}

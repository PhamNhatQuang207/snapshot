package main

import (
	"context"
	"testing"
)

func TestProcessSQSMessage_IgnoresTestEventAndDecodesKeys(t *testing.T) {
	var called int
	err := processSQSMessage(context.Background(), `{"Event":"s3:TestEvent"}`, func(context.Context, string, string) error {
		called++
		return nil
	})
	if err != nil || called != 0 {
		t.Fatalf("TestEvent got (%v, %d), want (nil, 0)", err, called)
	}

	var seen string
	err = processSQSMessage(context.Background(), `{"Records":[{"s3":{"bucket":{"name":"snapshot-media"},"object":{"key":"media%2Fuploads%2Fu1%2Fp1.jpg"}}}]}`, func(_ context.Context, bucket, key string) error {
		seen = bucket + ":" + key
		return nil
	})
	if err != nil || seen != "snapshot-media:media/uploads/u1/p1.jpg" {
		t.Fatalf("got (%v, %q)", err, seen)
	}
}

package main

import (
	"context"
	"testing"

	"github.com/aws/aws-lambda-go/events"
)

func TestHandleS3Event_UnescapesKeys(t *testing.T) {
	var seen []string
	err := handleS3Event(context.Background(), events.S3Event{
		Records: []events.S3EventRecord{{
			S3: events.S3Entity{
				Bucket: events.S3Bucket{Name: "snapshot-media"},
				Object: events.S3Object{Key: "media%2Fuploads%2Fu1%2Fp1+test.jpg"},
			},
		}},
	}, func(_ context.Context, bucket, key string) error {
		seen = append(seen, bucket+":"+key)
		return nil
	})
	if err != nil {
		t.Fatalf("handleS3Event: %v", err)
	}
	if len(seen) != 1 || seen[0] != "snapshot-media:media/uploads/u1/p1 test.jpg" {
		t.Fatalf("seen = %v", seen)
	}
}

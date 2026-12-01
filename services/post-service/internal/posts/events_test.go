package posts

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
	"time"
)

// The example file is shared with feed-service's tests, so if publisher and consumer disagree, a test fails.
func TestPostCreated_MatchesExample(t *testing.T) {
	// A non-UTC time proves that the event is always written in UTC.
	createdAt := time.Date(2026, 12, 1, 15, 30, 0, 123450000, time.FixedZone("UTC+7", 7*60*60))
	body, err := json.Marshal(NewPostCreated("6f1c9a52-3b0e-4d57-9a3c-0d9f5b1f7a10", Post{
		ID:        "0b8f7c1e-52a4-4d0e-8f55-3f1f3f0f9a01",
		AuthorID:  "11111111-1111-1111-1111-111111111111",
		Caption:   "captions are not part of the event",
		CreatedAt: createdAt,
	}))
	if err != nil {
		t.Fatal(err)
	}
	example, err := os.ReadFile("../../../../events/post-created.json")
	if err != nil {
		t.Fatal(err)
	}
	var got, want map[string]any
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(example, &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("event = %v, want %v", got, want)
	}
}

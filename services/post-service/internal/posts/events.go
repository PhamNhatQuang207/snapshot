package posts

import "time"

// EventPostCreated announces a new post. feed-service uses it to update followers' feeds.
const EventPostCreated = "post.created"

// PostCreatedData carries only IDs; consumers fetch the post itself over gRPC.
type PostCreatedData struct {
	PostID   string `json:"post_id"`
	AuthorID string `json:"author_id"`
}

// Event is the JSON sent through SNS and SQS. events/post-created.json is its shared example.
type Event struct {
	ID         string          `json:"id"`
	Type       string          `json:"type"`
	OccurredAt time.Time       `json:"occurred_at"`
	Data       PostCreatedData `json:"data"`
}

// NewPostCreated builds the event for p. Create it once and reuse it for every publish
// attempt: consumers rely on the same ID to recognise a repeat.
func NewPostCreated(eventID string, p Post) Event {
	return Event{
		ID:         eventID,
		Type:       EventPostCreated,
		OccurredAt: p.CreatedAt.UTC(),
		Data:       PostCreatedData{PostID: p.ID, AuthorID: p.AuthorID},
	}
}

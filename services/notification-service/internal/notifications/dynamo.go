package notifications

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

// Fixed-width UTC layout preserves trailing zeros so string sort keys order chronologically.
const timeLayout = "2006-01-02T15:04:05.000000Z"

// DynamoAPI is the part of the DynamoDB client we use.
type DynamoAPI interface {
	PutItem(ctx context.Context, in *dynamodb.PutItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error)
	Query(ctx context.Context, in *dynamodb.QueryInput, opts ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error)
}

// DynamoStore persists notifications in a DynamoDB table keyed by (user_id, sk).
type DynamoStore struct {
	client DynamoAPI
	table  string
}

// NewDynamoStore creates a store backed by table.
func NewDynamoStore(client DynamoAPI, table string) *DynamoStore {
	return &DynamoStore{client: client, table: table}
}

func sortKey(createdAt time.Time, eventID string) string {
	return createdAt.UTC().Format(timeLayout) + "#" + eventID
}

// Add writes a notification idempotently using a conditional PutItem.
func (s *DynamoStore) Add(ctx context.Context, recipientID string, n Notification) error {
	ts := n.CreatedAt.UTC().Format(timeLayout)
	item := map[string]types.AttributeValue{
		"user_id":    &types.AttributeValueMemberS{Value: recipientID},
		"sk":         &types.AttributeValueMemberS{Value: sortKey(n.CreatedAt, n.ID)},
		"event_id":   &types.AttributeValueMemberS{Value: n.ID},
		"type":       &types.AttributeValueMemberS{Value: n.Type},
		"actor_id":   &types.AttributeValueMemberS{Value: n.ActorID},
		"created_at": &types.AttributeValueMemberS{Value: ts},
	}
	if n.PostID != "" {
		item["post_id"] = &types.AttributeValueMemberS{Value: n.PostID}
	}
	_, err := s.client.PutItem(ctx, &dynamodb.PutItemInput{
		TableName:           aws.String(s.table),
		Item:                item,
		ConditionExpression: aws.String("attribute_not_exists(user_id)"),
	})
	if err != nil {
		var exists *types.ConditionalCheckFailedException
		if errors.As(err, &exists) {
			return nil
		}
		return fmt.Errorf("put notification: %w", err)
	}
	return nil
}

// List returns up to limit notifications for recipientID, newest first.
func (s *DynamoStore) List(ctx context.Context, recipientID string, limit int) ([]Notification, error) {
	out, err := s.client.Query(ctx, &dynamodb.QueryInput{
		TableName:              aws.String(s.table),
		KeyConditionExpression: aws.String("user_id = :u"),
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":u": &types.AttributeValueMemberS{Value: recipientID},
		},
		ScanIndexForward: aws.Bool(false),
		Limit:            aws.Int32(int32(limit)),
	})
	if err != nil {
		return nil, fmt.Errorf("query notifications: %w", err)
	}

	items := make([]Notification, 0, len(out.Items))
	for _, item := range out.Items {
		n, err := decodeItem(item)
		if err != nil {
			return nil, err
		}
		items = append(items, n)
	}
	return items, nil
}

func decodeItem(item map[string]types.AttributeValue) (Notification, error) {
	id, ok := stringAttr(item, "event_id")
	if !ok {
		return Notification{}, errors.New("notification item missing event_id")
	}
	typ, ok := stringAttr(item, "type")
	if !ok {
		return Notification{}, errors.New("notification item missing type")
	}
	actorID, ok := stringAttr(item, "actor_id")
	if !ok {
		return Notification{}, errors.New("notification item missing actor_id")
	}
	rawTime, ok := stringAttr(item, "created_at")
	if !ok {
		return Notification{}, errors.New("notification item missing created_at")
	}
	createdAt, err := time.Parse(timeLayout, rawTime)
	if err != nil {
		return Notification{}, fmt.Errorf("parse notification created_at: %w", err)
	}
	n := Notification{
		ID:        id,
		Type:      typ,
		ActorID:   actorID,
		CreatedAt: createdAt,
	}
	if postID, ok := stringAttr(item, "post_id"); ok {
		n.PostID = postID
	}
	return n, nil
}

func stringAttr(item map[string]types.AttributeValue, name string) (string, bool) {
	v, ok := item[name].(*types.AttributeValueMemberS)
	if !ok {
		return "", false
	}
	return v.Value, true
}

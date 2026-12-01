package notifications

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

func TestSortKey_FixedWidth(t *testing.T) {
	utc := time.Date(2026, 12, 1, 9, 15, 0, 500000000, time.UTC)
	got := sortKey(utc, "e1")
	const want = "2026-12-01T09:15:00.500000Z#e1"
	if got != want {
		t.Fatalf("sortKey(utc) = %q, want %q", got, want)
	}

	bkk := utc.In(time.FixedZone("UTC+7", 7*60*60))
	if gotBKK := sortKey(bkk, "e1"); gotBKK != want {
		t.Fatalf("sortKey(UTC+7) = %q, want %q", gotBKK, want)
	}

	// Trailing zeros must be preserved so text comparison matches chronological order.
	k1 := sortKey(time.Date(2026, 12, 1, 9, 15, 0, 500000000, time.UTC), "e1")
	k2 := sortKey(time.Date(2026, 12, 1, 9, 15, 0, 500001000, time.UTC), "e1")
	if !(k1 < k2) {
		t.Errorf("expected %q < %q", k1, k2)
	}

	kZero := sortKey(time.Date(2026, 12, 1, 9, 15, 0, 0, time.UTC), "e1")
	kTenth := sortKey(time.Date(2026, 12, 1, 9, 15, 0, 100000000, time.UTC), "e1")
	if !(kZero < kTenth) {
		t.Errorf("expected %q < %q", kZero, kTenth)
	}
}

func TestDynamoStore_Integration(t *testing.T) {
	endpoint := os.Getenv("NOTIFICATIONS_TEST_DYNAMODB_ENDPOINT")
	if endpoint == "" {
		t.Skip("NOTIFICATIONS_TEST_DYNAMODB_ENDPOINT not set")
	}

	ctx := context.Background()
	cfg := aws.Config{
		Region:       "ap-southeast-1",
		BaseEndpoint: aws.String(endpoint),
		Credentials: aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
			return aws.Credentials{AccessKeyID: "test", SecretAccessKey: "test"}, nil
		}),
	}
	client := dynamodb.NewFromConfig(cfg)
	table := fmt.Sprintf("notifications-test-%d", time.Now().UnixNano())

	if _, err := client.CreateTable(ctx, &dynamodb.CreateTableInput{
		TableName:   aws.String(table),
		BillingMode: types.BillingModePayPerRequest,
		AttributeDefinitions: []types.AttributeDefinition{
			{AttributeName: aws.String("user_id"), AttributeType: types.ScalarAttributeTypeS},
			{AttributeName: aws.String("sk"), AttributeType: types.ScalarAttributeTypeS},
		},
		KeySchema: []types.KeySchemaElement{
			{AttributeName: aws.String("user_id"), KeyType: types.KeyTypeHash},
			{AttributeName: aws.String("sk"), KeyType: types.KeyTypeRange},
		},
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := client.DeleteTable(context.Background(), &dynamodb.DeleteTableInput{TableName: aws.String(table)}); err != nil {
			t.Errorf("delete table %s: %v", table, err)
		}
	})

	store := NewDynamoStore(client, table)
	base := time.Date(2026, 12, 1, 9, 15, 0, 500000000, time.UTC)
	n1 := Notification{ID: "e1", Type: "user.followed", ActorID: "bob", CreatedAt: base}
	n2 := Notification{ID: "e2", Type: "user.followed", ActorID: "chi", CreatedAt: base.Add(time.Microsecond)}
	n3 := Notification{ID: "e3", Type: "user.followed", ActorID: "dan", CreatedAt: base.Add(2 * time.Microsecond)}
	other := Notification{ID: "e4", Type: "user.followed", ActorID: "alice", CreatedAt: base.Add(3 * time.Microsecond)}

	for _, tc := range []struct {
		recipient string
		n         Notification
	}{
		{"alice", n1},
		{"alice", n3},
		{"alice", n2},
		{"alice", n2}, // duplicate delivery must succeed cleanly
		{"bob", other},
	} {
		if err := store.Add(ctx, tc.recipient, tc.n); err != nil {
			t.Fatalf("Add(%s, %s): %v", tc.recipient, tc.n.ID, err)
		}
	}

	got, err := store.List(ctx, "alice", 50)
	if err != nil {
		t.Fatalf("List(alice, 50): %v", err)
	}
	want := []Notification{n3, n2, n1}
	if len(got) != len(want) {
		t.Fatalf("List(alice, 50) len = %d, want %d (%+v)", len(got), len(want), got)
	}
	for i := range want {
		if got[i].ID != want[i].ID || got[i].Type != want[i].Type || got[i].ActorID != want[i].ActorID || !got[i].CreatedAt.Equal(want[i].CreatedAt) {
			t.Errorf("got[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}

	limited, err := store.List(ctx, "alice", 2)
	if err != nil {
		t.Fatalf("List(alice, 2): %v", err)
	}
	if !reflect.DeepEqual([]string{limited[0].ID, limited[1].ID}, []string{"e3", "e2"}) {
		t.Errorf("List(alice, 2) = %+v, want [e3 e2]", limited)
	}

	empty, err := store.List(ctx, "nobody", 50)
	if err != nil {
		t.Fatalf("List(nobody, 50): %v", err)
	}
	if empty == nil || len(empty) != 0 {
		t.Fatalf("List(nobody, 50) = %#v, want non-nil empty slice", empty)
	}
}

type fakeDynamo struct {
	err       error
	putInputs []*dynamodb.PutItemInput
	putErrs   []error
	queryIn   *dynamodb.QueryInput
	queryOut  *dynamodb.QueryOutput
}

func (f *fakeDynamo) PutItem(_ context.Context, in *dynamodb.PutItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error) {
	f.putInputs = append(f.putInputs, in)
	if len(f.putErrs) > 0 {
		err := f.putErrs[0]
		f.putErrs = f.putErrs[1:]
		return nil, err
	}
	return &dynamodb.PutItemOutput{}, f.err
}

func (f *fakeDynamo) Query(_ context.Context, in *dynamodb.QueryInput, _ ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error) {
	f.queryIn = in
	if f.err != nil {
		return nil, f.err
	}
	if f.queryOut != nil {
		return f.queryOut, nil
	}
	return &dynamodb.QueryOutput{}, nil
}

func TestDynamoStore_ReturnsOtherErrors(t *testing.T) {
	boom := errors.New("dynamo unavailable")
	store := NewDynamoStore(&fakeDynamo{err: boom}, "snapshot-notifications")

	if err := store.Add(context.Background(), "alice", Notification{ID: "e1", Type: "user.followed", ActorID: "bob", CreatedAt: time.Now()}); !errors.Is(err, boom) {
		t.Errorf("Add err = %v, want %v", err, boom)
	}
	if _, err := store.List(context.Background(), "alice", 50); !errors.Is(err, boom) {
		t.Errorf("List err = %v, want %v", err, boom)
	}
}

func TestDynamoStore_UnitPutDuplicateAndQuery(t *testing.T) {
	ts := time.Date(2026, 12, 1, 9, 15, 0, 500000000, time.FixedZone("UTC+7", 7*60*60))
	fake := &fakeDynamo{
		putErrs: []error{nil, &types.ConditionalCheckFailedException{Message: aws.String("exists")}, nil},
		queryOut: &dynamodb.QueryOutput{
			Items: []map[string]types.AttributeValue{
				{
					"user_id":    &types.AttributeValueMemberS{Value: "alice"},
					"sk":         &types.AttributeValueMemberS{Value: "2026-12-01T02:16:00.000000Z#e2"},
					"event_id":   &types.AttributeValueMemberS{Value: "e2"},
					"type":       &types.AttributeValueMemberS{Value: "post.created"},
					"actor_id":   &types.AttributeValueMemberS{Value: "bob"},
					"post_id":    &types.AttributeValueMemberS{Value: "p1"},
					"created_at": &types.AttributeValueMemberS{Value: "2026-12-01T02:16:00.000000Z"},
				},
				{
					"user_id":    &types.AttributeValueMemberS{Value: "alice"},
					"sk":         &types.AttributeValueMemberS{Value: "2026-12-01T02:15:00.500000Z#e1"},
					"event_id":   &types.AttributeValueMemberS{Value: "e1"},
					"type":       &types.AttributeValueMemberS{Value: "user.followed"},
					"actor_id":   &types.AttributeValueMemberS{Value: "bob"},
					"created_at": &types.AttributeValueMemberS{Value: "2026-12-01T02:15:00.500000Z"},
				},
			},
		},
	}
	store := NewDynamoStore(fake, "snapshot-notifications")

	n := Notification{ID: "e1", Type: "user.followed", ActorID: "bob", CreatedAt: ts}
	if err := store.Add(context.Background(), "alice", n); err != nil {
		t.Fatalf("first Add: %v", err)
	}
	if err := store.Add(context.Background(), "alice", n); err != nil {
		t.Fatalf("duplicate Add should succeed cleanly, got: %v", err)
	}
	nPost := Notification{ID: "e2", Type: "post.created", ActorID: "bob", PostID: "p1", CreatedAt: ts.Add(time.Minute)}
	if err := store.Add(context.Background(), "alice", nPost); err != nil {
		t.Fatalf("post Add: %v", err)
	}

	if len(fake.putInputs) != 3 {
		t.Fatalf("putInputs = %d, want 3", len(fake.putInputs))
	}
	in := fake.putInputs[0]
	if aws.ToString(in.ConditionExpression) != "attribute_not_exists(user_id)" {
		t.Errorf("ConditionExpression = %q, want attribute_not_exists(user_id)", aws.ToString(in.ConditionExpression))
	}
	if _, hasPostID := in.Item["post_id"]; hasPostID {
		t.Error("user.followed item should omit post_id")
	}
	if got := fake.putInputs[2].Item["post_id"].(*types.AttributeValueMemberS).Value; got != "p1" {
		t.Errorf("post.created item post_id = %q, want p1", got)
	}
	if got := in.Item["sk"].(*types.AttributeValueMemberS).Value; got != "2026-12-01T02:15:00.500000Z#e1" {
		t.Errorf("sk = %q, want 2026-12-01T02:15:00.500000Z#e1", got)
	}
	if got := in.Item["created_at"].(*types.AttributeValueMemberS).Value; got != "2026-12-01T02:15:00.500000Z" {
		t.Errorf("created_at = %q, want 2026-12-01T02:15:00.500000Z", got)
	}

	got, err := store.List(context.Background(), "alice", 50)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if aws.ToBool(fake.queryIn.ScanIndexForward) {
		t.Error("ScanIndexForward = true, want false")
	}
	if aws.ToInt32(fake.queryIn.Limit) != 50 {
		t.Errorf("Limit = %d, want 50", aws.ToInt32(fake.queryIn.Limit))
	}
	if len(got) != 2 || got[0].ID != "e2" || got[0].PostID != "p1" || got[1].ID != "e1" || got[1].PostID != "" || !got[1].CreatedAt.Equal(ts) {
		t.Fatalf("decoded items = %+v", got)
	}
}

func TestDynamoStore_AddStopsAtDeadline(t *testing.T) {
	done := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-done:
		}
	}))
	defer srv.Close()
	defer close(done)

	cfg := aws.Config{
		Region:       "ap-southeast-1",
		BaseEndpoint: aws.String(srv.URL),
		Credentials: aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
			return aws.Credentials{AccessKeyID: "test", SecretAccessKey: "test"}, nil
		}),
	}
	store := NewDynamoStore(dynamodb.NewFromConfig(cfg), "snapshot-notifications")

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := store.Add(ctx, "alice", Notification{
		ID:        "e1",
		Type:      "user.followed",
		ActorID:   "bob",
		CreatedAt: time.Date(2026, 12, 1, 9, 15, 0, 0, time.UTC),
	})
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("expected deadline error, got nil")
	}
	if elapsed >= time.Second {
		t.Fatalf("Add took %v after 200ms deadline, want < 1s", elapsed)
	}
}

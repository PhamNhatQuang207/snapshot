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
	err error
}

func (f *fakeDynamo) PutItem(context.Context, *dynamodb.PutItemInput, ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error) {
	return nil, f.err
}

func (f *fakeDynamo) Query(context.Context, *dynamodb.QueryInput, ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error) {
	return nil, f.err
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

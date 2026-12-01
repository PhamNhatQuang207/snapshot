// Package motocheck proves that Moto behaves the way Milestone 2B needs.
// Rerun it whenever the Moto image version changes:
//
//	MOTO_ENDPOINT=http://localhost:5000 go test -count=1 -v ./...
package motocheck

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	ddbtypes "github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/aws/aws-sdk-go-v2/service/sns"
	snstypes "github.com/aws/aws-sdk-go-v2/service/sns/types"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	sqstypes "github.com/aws/aws-sdk-go-v2/service/sqs/types"
)

// testConfig never reads the machine's AWS profile: the endpoint and credentials are fixed here.
func testConfig(t *testing.T) aws.Config {
	t.Helper()
	endpoint := os.Getenv("MOTO_ENDPOINT")
	if endpoint == "" {
		t.Skip("MOTO_ENDPOINT not set")
	}
	return aws.Config{
		Region:       "ap-southeast-1",
		BaseEndpoint: aws.String(endpoint),
		Credentials: aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
			return aws.Credentials{AccessKeyID: "test", SecretAccessKey: "test"}, nil
		}),
	}
}

func uniqueName(prefix string) string {
	return fmt.Sprintf("%s-%d", prefix, time.Now().UnixNano())
}

func must[T any](t *testing.T) func(T, error) T {
	t.Helper()
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

// createQueue returns the queue's URL and ARN. Its visibility timeout is 1 second unless overridden.
func createQueue(t *testing.T, client *sqs.Client, prefix string, attrs map[string]string) (url, arn string) {
	t.Helper()
	ctx := context.Background()
	all := map[string]string{"VisibilityTimeout": "1"}
	for k, v := range attrs {
		all[k] = v
	}
	out := must[*sqs.CreateQueueOutput](t)(client.CreateQueue(ctx, &sqs.CreateQueueInput{
		QueueName:  aws.String(uniqueName(prefix)),
		Attributes: all,
	}))
	url = aws.ToString(out.QueueUrl)
	t.Cleanup(func() {
		if _, err := client.DeleteQueue(context.Background(), &sqs.DeleteQueueInput{QueueUrl: aws.String(url)}); err != nil {
			t.Errorf("delete queue: %v", err)
		}
	})
	got := must[*sqs.GetQueueAttributesOutput](t)(client.GetQueueAttributes(ctx, &sqs.GetQueueAttributesInput{
		QueueUrl:       aws.String(url),
		AttributeNames: []sqstypes.QueueAttributeName{sqstypes.QueueAttributeNameQueueArn},
	}))
	return url, got.Attributes["QueueArn"]
}

func receive(t *testing.T, client *sqs.Client, url string, waitSeconds int32) []sqstypes.Message {
	t.Helper()
	out := must[*sqs.ReceiveMessageOutput](t)(client.ReceiveMessage(context.Background(), &sqs.ReceiveMessageInput{
		QueueUrl:            aws.String(url),
		MaxNumberOfMessages: 10,
		WaitTimeSeconds:     waitSeconds,
	}))
	return out.Messages
}

// drain receives and deletes messages until the queue stays empty, and returns their bodies.
func drain(t *testing.T, client *sqs.Client, url string) []string {
	t.Helper()
	bodies := []string{}
	for {
		messages := receive(t, client, url, 1)
		if len(messages) == 0 {
			return bodies
		}
		for _, m := range messages {
			bodies = append(bodies, aws.ToString(m.Body))
			must[*sqs.DeleteMessageOutput](t)(client.DeleteMessage(context.Background(), &sqs.DeleteMessageInput{
				QueueUrl: aws.String(url), ReceiptHandle: m.ReceiptHandle,
			}))
		}
	}
}

func TestSNSFilterAndRawDelivery(t *testing.T) {
	cfg := testConfig(t)
	ctx := context.Background()
	snsClient, sqsClient := sns.NewFromConfig(cfg), sqs.NewFromConfig(cfg)

	topic := must[*sns.CreateTopicOutput](t)(snsClient.CreateTopic(ctx, &sns.CreateTopicInput{Name: aws.String(uniqueName("events"))}))
	t.Cleanup(func() {
		if _, err := snsClient.DeleteTopic(context.Background(), &sns.DeleteTopicInput{TopicArn: topic.TopicArn}); err != nil {
			t.Errorf("delete topic: %v", err)
		}
	})

	subscribe := func(queueARN string, attrs map[string]string) {
		t.Helper()
		sub := must[*sns.SubscribeOutput](t)(snsClient.Subscribe(ctx, &sns.SubscribeInput{
			TopicArn: topic.TopicArn, Protocol: aws.String("sqs"), Endpoint: aws.String(queueARN),
			Attributes: attrs, ReturnSubscriptionArn: true,
		}))
		t.Cleanup(func() {
			if _, err := snsClient.Unsubscribe(context.Background(), &sns.UnsubscribeInput{SubscriptionArn: sub.SubscriptionArn}); err != nil {
				t.Errorf("unsubscribe: %v", err)
			}
		})
	}
	filteredURL, filteredARN := createQueue(t, sqsClient, "filtered", nil)
	allURL, allARN := createQueue(t, sqsClient, "all", nil)
	subscribe(filteredARN, map[string]string{
		"RawMessageDelivery": "true",
		"FilterPolicy":       `{"event_type":["post.created"]}`,
	})
	subscribe(allARN, map[string]string{"RawMessageDelivery": "true"})

	const other = `{"id":"1","type":"other"}`
	const post = `{"id":"2","type":"post.created","data":{"post_id":"p"}}`
	for _, m := range []struct{ eventType, body string }{{"other", other}, {"post.created", post}} {
		must[*sns.PublishOutput](t)(snsClient.Publish(ctx, &sns.PublishInput{
			TopicArn: topic.TopicArn,
			Message:  aws.String(m.body),
			MessageAttributes: map[string]snstypes.MessageAttributeValue{
				"event_type": {DataType: aws.String("String"), StringValue: aws.String(m.eventType)},
			},
		}))
	}

	if got := drain(t, sqsClient, filteredURL); !slices.Equal(got, []string{post}) {
		t.Errorf("filtered queue = %q, want only %q", got, post)
	}
	got := drain(t, sqsClient, allURL)
	slices.Sort(got)
	if !slices.Equal(got, []string{other, post}) {
		t.Errorf("unfiltered queue = %q, want both events", got)
	}
}

func TestLongPollAndRedelivery(t *testing.T) {
	cfg := testConfig(t)
	ctx := context.Background()
	client := sqs.NewFromConfig(cfg)
	url, _ := createQueue(t, client, "poll", nil)

	start := time.Now()
	if got := receive(t, client, url, 2); len(got) != 0 {
		t.Fatalf("empty queue returned %d messages", len(got))
	}
	if waited := time.Since(start); waited < 1500*time.Millisecond {
		t.Errorf("empty 2s poll returned after %v, want at least 1.5s", waited)
	}

	sendErr := make(chan error, 1)
	go func() {
		time.Sleep(time.Second)
		_, err := client.SendMessage(ctx, &sqs.SendMessageInput{QueueUrl: aws.String(url), MessageBody: aws.String("hello")})
		sendErr <- err
	}()
	start = time.Now()
	first := receive(t, client, url, 5)
	waited := time.Since(start)
	if err := <-sendErr; err != nil {
		t.Fatal(err)
	}
	if len(first) != 1 || aws.ToString(first[0].Body) != "hello" {
		t.Fatalf("long poll returned %+v, want one hello message", first)
	}
	if waited >= 4*time.Second {
		t.Errorf("long poll took %v to return a message sent after 1s, want under 4s", waited)
	}

	time.Sleep(1200 * time.Millisecond) // not deleted, so it becomes visible again after 1s
	again := receive(t, client, url, 1)
	if len(again) != 1 || aws.ToString(again[0].MessageId) != aws.ToString(first[0].MessageId) {
		t.Fatalf("redelivery = %+v, want message %s again", again, aws.ToString(first[0].MessageId))
	}
}

func TestDeadLetterAfterFiveTries(t *testing.T) {
	cfg := testConfig(t)
	ctx := context.Background()
	client := sqs.NewFromConfig(cfg)
	dlqURL, dlqARN := createQueue(t, client, "dlq", nil)
	url, _ := createQueue(t, client, "source", map[string]string{
		"RedrivePolicy": fmt.Sprintf(`{"deadLetterTargetArn":%q,"maxReceiveCount":"5"}`, dlqARN),
	})
	must[*sqs.SendMessageOutput](t)(client.SendMessage(ctx, &sqs.SendMessageInput{
		QueueUrl: aws.String(url), MessageBody: aws.String("poison"),
	}))

	for try := 1; try <= 5; try++ {
		got := receive(t, client, url, 1)
		if len(got) != 1 || aws.ToString(got[0].Body) != "poison" {
			t.Fatalf("try %d returned %+v, want the poison message", try, got)
		}
		time.Sleep(1200 * time.Millisecond)
	}
	if got := receive(t, client, url, 1); len(got) != 0 {
		t.Fatalf("6th receive returned %+v, want nothing", got)
	}
	if got := drain(t, client, dlqURL); !slices.Equal(got, []string{"poison"}) {
		t.Fatalf("DLQ = %q, want [poison]", got)
	}
}

func TestDynamoDBConditionAndOrder(t *testing.T) {
	cfg := testConfig(t)
	ctx := context.Background()
	client := dynamodb.NewFromConfig(cfg)
	table := aws.String(uniqueName("notifications"))

	must[*dynamodb.CreateTableOutput](t)(client.CreateTable(ctx, &dynamodb.CreateTableInput{
		TableName:   table,
		BillingMode: ddbtypes.BillingModePayPerRequest,
		AttributeDefinitions: []ddbtypes.AttributeDefinition{
			{AttributeName: aws.String("user_id"), AttributeType: ddbtypes.ScalarAttributeTypeS},
			{AttributeName: aws.String("sk"), AttributeType: ddbtypes.ScalarAttributeTypeS},
		},
		KeySchema: []ddbtypes.KeySchemaElement{
			{AttributeName: aws.String("user_id"), KeyType: ddbtypes.KeyTypeHash},
			{AttributeName: aws.String("sk"), KeyType: ddbtypes.KeyTypeRange},
		},
	}))
	t.Cleanup(func() {
		if _, err := client.DeleteTable(context.Background(), &dynamodb.DeleteTableInput{TableName: table}); err != nil {
			t.Errorf("delete table: %v", err)
		}
	})

	put := func(sk string) error {
		_, err := client.PutItem(ctx, &dynamodb.PutItemInput{
			TableName: table,
			Item: map[string]ddbtypes.AttributeValue{
				"user_id": &ddbtypes.AttributeValueMemberS{Value: "alice"},
				"sk":      &ddbtypes.AttributeValueMemberS{Value: sk},
			},
			ConditionExpression: aws.String("attribute_not_exists(user_id)"),
		})
		return err
	}
	for _, sk := range []string{"b", "c", "a"} { // deliberately out of order
		if err := put(sk); err != nil {
			t.Fatalf("put %s: %v", sk, err)
		}
	}
	var exists *ddbtypes.ConditionalCheckFailedException
	if err := put("b"); !errors.As(err, &exists) {
		t.Fatalf("second put of b: err = %v, want ConditionalCheckFailedException", err)
	}

	out := must[*dynamodb.QueryOutput](t)(client.Query(ctx, &dynamodb.QueryInput{
		TableName:              table,
		KeyConditionExpression: aws.String("user_id = :u"),
		ExpressionAttributeValues: map[string]ddbtypes.AttributeValue{
			":u": &ddbtypes.AttributeValueMemberS{Value: "alice"},
		},
		ScanIndexForward: aws.Bool(false),
	}))
	got := []string{}
	for _, item := range out.Items {
		sk, ok := item["sk"].(*ddbtypes.AttributeValueMemberS)
		if !ok {
			t.Fatalf("sk = %T, want a string", item["sk"])
		}
		got = append(got, sk.Value)
	}
	if !slices.Equal(got, []string{"c", "b", "a"}) {
		t.Fatalf("query order = %v, want [c b a]", got)
	}
}

// Package motocheck proves that Moto behaves the way Milestone 2B needs.
// Rerun it whenever the Moto image version changes:
//
//	MOTO_ENDPOINT=http://localhost:5000 go test -count=1 -v ./...
package motocheck

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	ddbtypes "github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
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

func TestS3PresignedPutAndSQSNotification(t *testing.T) {
	ctx := context.Background()
	cfg := testConfig(t)
	s3c := s3.NewFromConfig(cfg, func(o *s3.Options) {
		o.UsePathStyle = true
		o.RequestChecksumCalculation = aws.RequestChecksumCalculationWhenRequired
	})
	presigner := s3.NewPresignClient(s3c)
	sqsc := sqs.NewFromConfig(cfg)

	bucket := uniqueName("moto-media")
	must[*s3.CreateBucketOutput](t)(s3c.CreateBucket(ctx, &s3.CreateBucketInput{
		Bucket: aws.String(bucket),
		CreateBucketConfiguration: &s3types.CreateBucketConfiguration{
			LocationConstraint: s3types.BucketLocationConstraintApSoutheast1,
		},
	}))
	t.Cleanup(func() {
		listed, err := s3c.ListObjectsV2(context.Background(), &s3.ListObjectsV2Input{Bucket: aws.String(bucket)})
		if err == nil {
			for _, obj := range listed.Contents {
				_, _ = s3c.DeleteObject(context.Background(), &s3.DeleteObjectInput{Bucket: aws.String(bucket), Key: obj.Key})
			}
		}
		_, _ = s3c.DeleteBucket(context.Background(), &s3.DeleteBucketInput{Bucket: aws.String(bucket)})
	})

	qURL, qARN := createQueue(t, sqsc, "moto-thumb", nil)
	_, err := s3c.PutBucketNotificationConfiguration(ctx, &s3.PutBucketNotificationConfigurationInput{
		Bucket: aws.String(bucket),
		NotificationConfiguration: &s3types.NotificationConfiguration{
			QueueConfigurations: []s3types.QueueConfiguration{{
				QueueArn: aws.String(qARN),
				Events:   []s3types.Event{s3types.Event("s3:ObjectCreated:*")},
				Filter: &s3types.NotificationConfigurationFilter{
					Key: &s3types.S3KeyFilter{
						FilterRules: []s3types.FilterRule{{
							Name:  s3types.FilterRuleNamePrefix,
							Value: aws.String("media/uploads/"),
						}},
					},
				},
			}},
		},
	})
	if err != nil {
		t.Fatalf("put bucket notification: %v", err)
	}

	// Non-upload key (media/thumbs/...) must NOT notify the queue (loop guard).
	payload := []byte("fake-jpeg-bytes")
	_, err = s3c.PutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String(bucket),
		Key:    aws.String("media/thumbs/u1/p1.jpg"),
		Body:   bytes.NewReader(payload),
	})
	if err != nil {
		t.Fatalf("put thumb object: %v", err)
	}

	// Upload via presigned PUT URL with locked ContentType and ContentLength.
	uploadKey := "media/uploads/u1/p1.jpg"
	signed, err := presigner.PresignPutObject(ctx, &s3.PutObjectInput{
		Bucket:        aws.String(bucket),
		Key:           aws.String(uploadKey),
		ContentType:   aws.String("image/jpeg"),
		ContentLength: aws.Int64(int64(len(payload))),
	}, s3.WithPresignExpires(5*time.Minute))
	if err != nil {
		t.Fatalf("presign put: %v", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPut, signed.URL, bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "image/jpeg")
	req.ContentLength = int64(len(payload))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("HTTP PUT presigned URL: %v", err)
	}
	_, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		t.Fatalf("presigned PUT status = %d, want 2xx", resp.StatusCode)
	}

	head, err := s3c.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String(bucket), Key: aws.String(uploadKey)})
	if err != nil {
		t.Fatalf("HeadObject after presigned PUT: %v", err)
	}
	if aws.ToString(head.ContentType) != "image/jpeg" {
		t.Fatalf("HeadObject ContentType = %q, want image/jpeg", aws.ToString(head.ContentType))
	}

	var keys []string
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		msgOut := must[*sqs.ReceiveMessageOutput](t)(sqsc.ReceiveMessage(ctx, &sqs.ReceiveMessageInput{
			QueueUrl:        aws.String(qURL),
			WaitTimeSeconds: 1,
		}))
		for _, m := range msgOut.Messages {
			var body struct {
				Event   string `json:"Event"`
				Records []struct {
					S3 struct {
						Object struct {
							Key string `json:"key"`
						} `json:"object"`
					} `json:"s3"`
				} `json:"Records"`
			}
			_ = json.Unmarshal([]byte(aws.ToString(m.Body)), &body)
			for _, rec := range body.Records {
				decoded, err := url.QueryUnescape(rec.S3.Object.Key)
				if err != nil {
					t.Fatalf("unescape key %q: %v", rec.S3.Object.Key, err)
				}
				keys = append(keys, decoded)
			}
		}
		if slices.Contains(keys, uploadKey) {
			break
		}
	}
	if !slices.Contains(keys, uploadKey) {
		t.Fatalf("expected %q in S3->SQS notification keys, got %v", uploadKey, keys)
	}
	for _, k := range keys {
		if strings.HasPrefix(k, "media/thumbs/") {
			t.Fatalf("unexpected notification for thumb prefix key %q", k)
		}
	}
}

// Tracing relies on this: with raw delivery, SNS copies message attributes (traceparent) to SQS.
func TestSNSRawDeliveryForwardsTraceparent(t *testing.T) {
	cfg := testConfig(t)
	ctx := context.Background()
	snsClient, sqsClient := sns.NewFromConfig(cfg), sqs.NewFromConfig(cfg)

	topic := must[*sns.CreateTopicOutput](t)(snsClient.CreateTopic(ctx, &sns.CreateTopicInput{Name: aws.String(uniqueName("traced"))}))
	t.Cleanup(func() { _, _ = snsClient.DeleteTopic(context.Background(), &sns.DeleteTopicInput{TopicArn: topic.TopicArn}) })
	url, arn := createQueue(t, sqsClient, "traced", nil)
	must[*sns.SubscribeOutput](t)(snsClient.Subscribe(ctx, &sns.SubscribeInput{
		TopicArn: topic.TopicArn, Protocol: aws.String("sqs"), Endpoint: aws.String(arn),
		Attributes: map[string]string{"RawMessageDelivery": "true", "FilterPolicy": `{"event_type":["post.created"]}`},
	}))

	const traceparent = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"
	must[*sns.PublishOutput](t)(snsClient.Publish(ctx, &sns.PublishInput{
		TopicArn: topic.TopicArn,
		Message:  aws.String(`{"id":"1","type":"post.created"}`),
		MessageAttributes: map[string]snstypes.MessageAttributeValue{
			"event_type":  {DataType: aws.String("String"), StringValue: aws.String("post.created")},
			"traceparent": {DataType: aws.String("String"), StringValue: aws.String(traceparent)},
		},
	}))

	out := must[*sqs.ReceiveMessageOutput](t)(sqsClient.ReceiveMessage(ctx, &sqs.ReceiveMessageInput{
		QueueUrl: aws.String(url), WaitTimeSeconds: 2, MessageAttributeNames: []string{"All"},
	}))
	if len(out.Messages) != 1 {
		t.Fatalf("got %d messages, want 1", len(out.Messages))
	}
	attrs := out.Messages[0].MessageAttributes
	if got := aws.ToString(attrs["traceparent"].StringValue); got != traceparent {
		t.Errorf("traceparent = %q, want %q (attributes %v)", got, traceparent, attrs)
	}
	if got := aws.ToString(attrs["event_type"].StringValue); got != "post.created" {
		t.Errorf("event_type = %q, want post.created", got)
	}
}

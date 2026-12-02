# Milestone 2B: Events and Notifications Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking. `CLAUDE.md` overrides both skills: do one step at a time, show the result, and pause for questions.

**Goal:** Replace the browser's feed fan-out call with SNS/SQS events, then add notification-service with a simple "X followed you" inbox.

**Architecture:** post-service saves each post and its event in one transaction, and a background loop publishes the event to SNS. user-service publishes new follows directly. SNS filters events into SQS queues read by feed-service (Redis sorted sets) and notification-service (DynamoDB); an audit queue gets a copy of everything.

**Tech Stack:** Go 1.27, AWS SDK for Go v2, pgx/v5, go-redis/v9, Moto 5.2.6 (local only), React + Vitest, Terraform, EKS Pod Identity, Argo CD, GitHub Actions.

**Spec:** `docs/superpowers/specs/2026-12-01-milestone-2b-events-notifications-design.md` (read it with this plan; § numbers below refer to it)

## Global Constraints

**Working rules**
- Work on local branch `milestone-2b`. Plan approval covers the local commits below. **Every push, apply and destroy needs its own approval.** Push only with `git push origin HEAD:main`.
- Tick each step here once it is proven. Every task's commit includes its ticks in this file.
- Read `git status` before every commit, and stage only that task's files plus this plan. End each commit message with the current Claude attribution line. Use the repo-local commit identity.
- Never commit Terraform plans or state, AWS credentials, or a LocalStack token.
- TDD: write the test, watch it fail, implement, watch it pass.
- **Every task ends by updating its learning note**, under these exact headings: `## What it is`, `## Why big tech uses it`, `## How it's wired here`, `## Interview talking points`, `## How to tear down`. Commit the note with the task. Notes:
  - **13** = `docs/learn/13-events-outbox-and-dlq.md`
  - **14** = `docs/learn/14-pod-identity.md`
  - **15** = `docs/learn/15-dynamodb-and-sns-fanout.md`

**Fixed values**
- Region `ap-southeast-1`. Use the `snapshot` prefix. No custom KMS key.
- Names: topic `snapshot-events`; queues `snapshot-feed`, `snapshot-feed-dlq`, `snapshot-notification`, `snapshot-notification-dlq`, `snapshot-audit`; table `snapshot-notifications`.
- Consumer queues: visibility timeout 30 s, `maxReceiveCount` 5, retention 345600 s (4 days). DLQ retention: 1209600 s (14 days). Audit retention: 3600 s. Subscriptions use raw message delivery and filter on the message attribute `event_type`; the audit subscription has no filter.
- Event JSON has `id`, `type`, `occurred_at` (UTC) and `data`. Create an event's ID and body once; every retry sends the same ones.
- Feeds keep 100 posts and return 50. Notifications return 50.
- Follow publishing is limited to 2 s in total, including retries. A failure still returns `204`.
- Do not tighten `author_id` validation. SNS, SQS and DynamoDB are not part of any health check.
- A background loop's `Run(ctx)` returns nil only after `ctx` is cancelled. Start loops and servers in one `errgroup` so an error in one stops them all. Close stores, clients and connections only after `g.Wait()` returns.
- Publishers start only after the queues, queue policies and subscriptions their events need are ready.
- Pinned versions:

| Dependency | Version |
|---|---|
| `github.com/aws/aws-sdk-go-v2` | v1.48.2 |
| `.../config` | v1.33.23 |
| `.../service/sns` | v1.48.2 |
| `.../service/sqs` | v1.53.2 |
| `.../service/dynamodb` | v1.74.3 |
| `github.com/google/uuid` | v1.6.0 |
| `golang.org/x/sync` | v0.25.0 |
| `motoserver/moto` | 5.2.6 |
| `amazon/aws-cli` | 2.42.4 |

**Local values:** In Compose, set these as literal values. Never use `${...}`, or Compose could pick up the host's credentials. The SDK reads `AWS_ENDPOINT_URL` itself, so the app needs no local-only code. On AWS, leave it unset.

```
AWS_ENDPOINT_URL=http://moto:5000   AWS_REGION=ap-southeast-1
AWS_ACCESS_KEY_ID=test              AWS_SECRET_ACCESS_KEY=test
EVENTS_TOPIC_ARN=arn:aws:sns:ap-southeast-1:123456789012:snapshot-events
FEED_QUEUE_URL=http://moto:5000/123456789012/snapshot-feed
NOTIFICATION_QUEUE_URL=http://moto:5000/123456789012/snapshot-notification
NOTIFICATIONS_TABLE=snapshot-notifications
```

## Review Focus

1. **One event keeps failing to publish:** later posts still go out (Task 3).
2. **A late event is older than everything in a full feed:** no newer post is pushed out (Task 5).
3. **A pod gets SIGTERM while handling a message:** it finishes and deletes the message (Task 6).
4. **The browser disconnects after the follow is saved:** the event is still published (Task 10).
5. **The user changes profile while notifications are loading:** one person's inbox never appears under another's name (Task 13).

## File Map

| Path | Responsibility |
|---|---|
| `local/moto-check/` | Go module that proves Moto behaves as this design needs; rerun it when Moto is upgraded |
| `local/aws-setup.sh` | Repeatable setup of Moto topics, queues, subscriptions and table |
| `events/*.json` | One example per event, used by publisher and consumer tests |
| `services/post-service/internal/posts/{events,relay,sns}.go` | Event format, outbox loop, SNS publishing (outbox SQL stays in `postgres.go`) |
| `services/feed-service/internal/feed/events.go` | Turns `post.created` into feed updates |
| `services/{feed,notification}-service/internal/consumer/consumer.go` | SQS loop. It is copied, as `httpserver` already is, because a shared module would add build and CI wiring |
| `services/user-service/internal/users/events.go` | Follow event format and SNS publishing |
| `services/notification-service/` | New service: `internal/notifications` (store, API, event handling), `consumer`, `httpserver`, `cmd/server` |
| `frontend/src/{Notifications.tsx,time.ts}` | Inbox panel; `timeAgo`, moved from `App.tsx` |
| `infra/env/{messaging,identity}.tf` | Topic, queues and table; one Pod Identity role per service |

---

## Execution (owner's choice, 2026-12-01)

Native, one step at a time, with **two extra independent reviews** besides the final whole-branch review. Each is done by a fresh reviewer who did not write the code, using superpowers:requesting-code-review with the spec, this plan and Review Focus. Fix Critical and Important findings test-first and rerun the affected suites. Show the owner all findings, fixes and deferred minor findings **before** asking to push.

---

# First half: feed events

### Task 1: Tool check and Moto check (stop here if it fails)

**Files:**
- Create: `local/moto-check/{go.mod,go.sum,moto_test.go}`, note 13
- Modify: `docker-compose.yml`, `CLAUDE.md`

**Interfaces:**
- Produces: Compose service `moto` on host port 5000; a go/no-go decision on Moto.

- [x] **Step 1:** Run `git switch -c milestone-2b`. If the approved plan is not committed yet, commit it as `docs(plan): add Milestone 2B plan`.
- [x] **Step 2:** Run `go version; docker version; terraform version; jq --version; yq --version; command -v tflint shellcheck`. At least `tflint` is missing. Ask before installing anything missing with Homebrew.
- [x] **Step 3:** In `CLAUDE.md`, add this milestone's design spec alongside the main one, point "Current plan" to this file, and say progress is tracked by its checkboxes. Remove the missing ledger line.
- [x] **Step 4:** Add `moto` to Compose with image `motoserver/moto:5.2.6`, ports `5000:5000`, and this health check: `["CMD", "python", "-c", "import socket; socket.create_connection(('localhost', 5000), 2)"]`. Run `docker compose up -d --wait moto`. Expected: healthy.
- [x] **Step 5:** Create the module at the pinned SDK versions and write the tests below. They skip unless `MOTO_ENDPOINT` is set. They use dummy credentials, the AWS SDK for Go v2 and uniquely named resources, and remove those resources in `t.Cleanup`. Queues use a 1-second visibility timeout.

| Test | Must assert |
|---|---|
| `TestSNSFilterAndRawDelivery` | After publishing `event_type=other`, then `event_type=post.created`, a queue filtered to `post.created` gets one message. Its body exactly equals the published JSON. A second queue with no filter gets both. |
| `TestLongPollAndRedelivery` | A 2 s poll of an empty queue takes at least 1.5 s. When a message is sent 1 s into a 5 s poll, the poll returns it within 4 s. If the message is not deleted, it is received again after 1 s. |
| `TestDeadLetterAfterFiveTries` | With `maxReceiveCount=5`, the message is received exactly 5 times without being deleted. The next receive is empty, and the DLQ contains the same body. |
| `TestDynamoDBConditionAndOrder` | A second `PutItem` with `attribute_not_exists(user_id)` returns `*types.ConditionalCheckFailedException`. A query on string keys `user_id` + `sk` with `ScanIndexForward=false` returns `sk` values `c, b, a`. |

- [x] **Step 6:** Run `cd local/moto-check && MOTO_ENDPOINT=http://localhost:5000 go test -count=1 -v ./...`. Expected: 4 PASS and 0 SKIP.
- [x] **Step 7 (gate):** If a test still fails after you have ruled out mistakes in the test, **stop, show the output and ask the owner about LocalStack.** Do not weaken a test or sign up for anything.
- [x] **Step 8:** Start note 13 (what Moto proves and what it cannot). Commit: `test(local): prove Moto supports the 2B event flow`.

### Task 2: Local messaging setup

**Files:**
- Create: `local/aws-setup.sh`
- Modify: `docker-compose.yml`, note 13

**Interfaces:**
- Consumes: `moto`.
- Produces: one-shot Compose service `aws-setup`. Publishers depend on it with `condition: service_completed_successfully`.

- [x] **Step 1:** Add `aws-setup`: image `amazon/aws-cli:2.42.4`, entrypoint `["/bin/bash", "/aws-setup.sh"]`, the script mounted read-only, the local AWS values, and `depends_on: moto: condition: service_healthy`. Run `docker compose run --rm aws-setup`. Expected: FAIL, because the script does not exist yet. If Docker created an empty `local/aws-setup.sh` directory, remove it with `rmdir`.
- [x] **Step 2:** Write `aws-setup.sh` with `set -euo pipefail`. Create `snapshot-feed-dlq`, then `snapshot-feed` with the fixed settings and redrive policy, then the topic, then the subscription. Set raw delivery and the filter `{"event_type":["post.created"]}` as part of the `subscribe` call. Print `local AWS ready` last. It must be safe to rerun.
- [x] **Step 3:** Run it twice, then check the result:

```bash
docker compose run --rm aws-setup && docker compose run --rm aws-setup
laws() { env -u AWS_PROFILE AWS_ACCESS_KEY_ID=test AWS_SECRET_ACCESS_KEY=test \
  AWS_REGION=ap-southeast-1 aws --endpoint-url http://localhost:5000 "$@"; }
laws sns list-subscriptions --query 'length(Subscriptions)'
laws sqs get-queue-attributes --queue-url http://localhost:5000/123456789012/snapshot-feed --attribute-names All
```

Expected: `local AWS ready` twice, 1 subscription, visibility `30`, retention `345600`, and a redrive policy with `maxReceiveCount` 5. Use this `laws` helper for **all** local AWS commands below so none of them can reach the real account.

- [x] **Step 4:** Update note 13. Commit: `feat(local): add repeatable SNS and SQS setup`.

### Task 3: post-service: save the post and event together

**Files:**
- Create: `events/post-created.json`, `services/post-service/internal/posts/{events.go,events_test.go}`
- Modify: `services/post-service/internal/posts/{schema.sql,postgres.go,postgres_test.go}`, `services/post-service/{go.mod,go.sum}`, `.github/workflows/post-service.yml`, note 13

**Interfaces:**
- Produces:

```go
type PostCreatedData struct {
	PostID   string `json:"post_id"`
	AuthorID string `json:"author_id"`
}
type Event struct {
	ID         string          `json:"id"`
	Type       string          `json:"type"`
	OccurredAt time.Time       `json:"occurred_at"`
	Data       PostCreatedData `json:"data"`
}
func NewPostCreated(eventID string, p Post) Event // Type "post.created", OccurredAt p.CreatedAt.UTC()

type OutboxMessage struct{ ID, Type, Payload string }
type PublishFunc func(ctx context.Context, m OutboxMessage) error
func (s *PostgresStore) SendNext(ctx context.Context, publish PublishFunc) (found bool, err error)
```

- [x] **Step 1:** Create the example. The time deliberately has fewer than six decimal places:

```json
{"id":"6f1c9a52-3b0e-4d57-9a3c-0d9f5b1f7a10","type":"post.created","occurred_at":"2026-12-01T08:30:00.12345Z","data":{"post_id":"0b8f7c1e-52a4-4d0e-8f55-3f1f3f0f9a01","author_id":"11111111-1111-1111-1111-111111111111"}}
```

- [x] **Step 2:** Write `TestPostCreated_MatchesExample`. Build the event from those values, with `CreatedAt` in a UTC+7 zone, and marshal it. Decode the result and `../../../../events/post-created.json` into `map[string]any`, and compare them with `reflect.DeepEqual`.
- [x] **Step 3:** Write these Postgres tests. They skip like the existing one and start with `TRUNCATE posts.posts, posts.outbox`:

```go
func TestPostgresOutbox_CreateIsAtomic(t *testing.T) {
	// Create with an author -> 1 post + 1 outbox row; its payload decodes to that post's ID, author and CreatedAt.
	// Create without an author -> 1 more post, 0 more outbox rows.
	// Then ALTER TABLE posts.outbox ADD CONSTRAINT force_fail CHECK (false) NOT VALID (dropped in t.Cleanup):
	// Create with an author returns an error, and neither row count changes.
}
func TestPostgresOutbox_TwoLoopsSkipLockedRows(t *testing.T) {
	// 2 events: inside the first SendNext callback, call SendNext again.
	// The nested call returns found=true with the OTHER event ID. Both rows then have sent_at.
}
func TestPostgresOutbox_FailureDoesNotBlockLaterRows(t *testing.T) {
	// 2 events: the first publish fails -> (true, err), and its sent_at stays NULL.
	// The next SendNext publishes the second event. Set the first row's next_attempt_at = now();
	// SendNext then publishes it with a byte-identical Payload.
}
func TestPostgresOutbox_FinishesWhenCancelledMidPublish(t *testing.T) {
	// Cancel the outer ctx inside the callback. The callback's ctx.Err() is nil, its deadline is
	// at most 5s away, and the row is marked sent.
}
func TestPostgresOutbox_EmptyReturnsNotFound(t *testing.T) {
	// SendNext on an empty outbox returns (false, nil) and never calls publish.
}
```

- [x] **Step 4:** Run `cd services/post-service && go test ./internal/posts/`. Expected: FAIL (`NewPostCreated` and `SendNext` are undefined).
- [x] **Step 5:** Add the schema. `payload` is `text` so retries send exactly the same bytes:

```sql
CREATE TABLE IF NOT EXISTS posts.outbox (
  id              uuid PRIMARY KEY,
  event_type      text NOT NULL,
  payload         text NOT NULL,
  created_at      timestamptz NOT NULL DEFAULT now(),
  next_attempt_at timestamptz NOT NULL DEFAULT now(),
  sent_at         timestamptz
);
CREATE INDEX IF NOT EXISTS outbox_unsent_idx ON posts.outbox (next_attempt_at, created_at) WHERE sent_at IS NULL;
```

- [x] **Step 6:** Implement the interfaces and change `Create` to use one transaction (`pgx.BeginFunc`) and `uuid.NewString()`. `SendNext` follows these rules:
  - Use one transaction per row: select one unsent row with `next_attempt_at <= now()`, ordered by `next_attempt_at, created_at`, using `LIMIT 1 FOR UPDATE SKIP LOCKED`.
  - Run everything under a 10 s limit on `context.WithoutCancel(ctx)`. Within that, limit `publish` to 5 s.
  - If publishing succeeds, set `sent_at`. If it fails, set `next_attempt_at` to 5 s from the current time (`clock_timestamp()`), **commit**, and return `(true, err)`.
- [x] **Step 7:** Run `docker compose up -d --wait postgres`, then `POSTS_TEST_DATABASE_URL='postgres://app:local@localhost:5433/snapshot?sslmode=disable' go test -count=1 -v ./internal/posts/`. Expected: all PASS, 0 SKIP.
- [x] **Step 8:** Add `events/post-created.json` to both `paths` lists in the workflow. Update note 13. Commit: `feat(post-service): save post events in a transactional outbox`.

### Task 4: post-service: publish outbox events

**Files:**
- Create: `services/post-service/internal/posts/{relay.go,relay_test.go,sns.go,sns_test.go}`
- Modify: `services/post-service/cmd/server/main.go`, `services/post-service/{go.mod,go.sum}`, `docker-compose.yml`, note 13

**Interfaces:**
- Consumes: `OutboxMessage`, `PublishFunc`, `SendNext`.
- Produces:

```go
type OutboxSender interface {
	SendNext(ctx context.Context, publish PublishFunc) (bool, error)
}
func NewRelay(store OutboxSender, publish PublishFunc, poll time.Duration, logger *slog.Logger) *Relay
func (r *Relay) Run(ctx context.Context) error

type SNSAPI interface {
	Publish(ctx context.Context, in *sns.PublishInput, opts ...func(*sns.Options)) (*sns.PublishOutput, error)
}
func NewSNSPublisher(client SNSAPI, topicARN string) PublishFunc
```

- [x] **Step 1:** Write these tests:

| Test | Must assert |
|---|---|
| `TestRelay_SendsBacklogWithoutWaiting` | With `poll=time.Hour`, a fake that returns `(true, nil)` 3 times, then `(false, nil)`, gets its 4th call within 1 s |
| `TestRelay_WaitsAndContinuesAfterError` | With `poll=20ms`, a fake that returns `(true, errors.New("sns down"))`, then `(false, nil)`, gets a 2nd call at least 20 ms after the 1st |
| `TestRelay_StopsOnCancel` | With `poll=time.Hour`, `Run` returns nil within 1 s of cancellation |
| `TestRelay_LogsEventIDAndType` | With a JSON logger, the success and failure logs both contain `event_id` and `event_type` |
| `TestSNSPublisher_SendsPayloadAndType` | `TopicArn` and `Message` exactly match the inputs. `MessageAttributes["event_type"]` has `DataType` `String` and the event type as `StringValue`. A client error is returned. |

- [x] **Step 2:** Run `go test ./internal/posts/ -run 'Relay|SNS'`. Expected: FAIL (`NewRelay` and `NewSNSPublisher` are undefined).
- [x] **Step 3:** Implement both. After a sent row, call `SendNext` again immediately. After an empty result or any error, wait for `poll`, stopping early if cancelled. Wrap `publish` so each result is logged with the event's ID and type.
- [x] **Step 4:** Run the Step 2 command again. Expected: PASS.
- [x] **Step 5:** In `main.go`, require `EVENTS_TOPIC_ARN` and `AWS_REGION`, with errors in the existing `X is required` style. Run the relay (`poll` = 1 s) and `RunWithGRPC` in one errgroup, and pass both its context. In Compose, give post-service the local AWS values and topic ARN, and make it depend on `aws-setup`.
- [x] **Step 6:** Prove it locally. Make sure nothing is already using host port 8080. feed-service does not read the queue yet, so the message stays there:

```bash
docker compose up -d --build post-service
curl -fsS -X POST localhost:8080/api/posts -H 'content-type: application/json' \
  -d '{"author_id":"11111111-1111-1111-1111-111111111111","caption":"outbox"}'
sleep 3
laws sqs receive-message --queue-url http://localhost:5000/123456789012/snapshot-feed \
  --visibility-timeout 0 --query 'Messages[0].Body' --output text | jq .
docker compose run --rm --no-deps -e EVENTS_TOPIC_ARN= post-service; echo "exit=$?"
```

Expected: the queue has the exact event JSON from §5. The last command logs `EVENTS_TOPIC_ARN is required` and exits with code 1.

- [x] **Step 7:** Run `go vet ./... && go test ./...`. Expected: PASS. Update note 13. Commit: `feat(post-service): publish outbox events to SNS`.

### Task 5: feed-service: handle events safely and remove the old endpoint

**Files:**
- Create: `services/feed-service/internal/feed/{events.go,events_test.go}`
- Modify: `services/feed-service/internal/feed/{feed.go,redis.go,redis_test.go,handler.go,handler_test.go}`, `.github/workflows/feed-service.yml`, notes 11 and 13

**Interfaces:**
- Consumes: `events/post-created.json`.
- Produces:

```go
// In Store, this replaces PushToFeeds:
AddToFeeds(ctx context.Context, userIDs []string, postID string, createdAt time.Time, maxLen int) error

func NewEventHandler(store Store, followers FollowerFetcher) func(ctx context.Context, body []byte) error
func NewHandler(store Store, posts PostHydrator, logger *slog.Logger) http.Handler // no longer needs followers
```

- [x] **Step 1:** Replace the Redis test with these, keeping the skip rule:

```go
func TestRedisStore_OrdersAndDeduplicates(t *testing.T) {
	// base := time.Date(2026, 12, 1, 8, 30, 0, 123450000, time.UTC)
	// For two users, add "new" at base+1µs, then "old" at base, then "new" again at base+1µs.
	// Both feeds = [new old]. Limit 1 = [new].
}
func TestRedisStore_LateOldPostDoesNotEvictNewer(t *testing.T) {
	// maxLen 3: add p2, p3, p4 at base+2s, +3s, +4s, then the late p1 at base+1s.
	// Feed = [p4 p3 p2].
}
func TestRedisStore_OldListKeyDoesNotConflict(t *testing.T) {
	// LPUSH feed:<user> "legacy", then AddToFeeds for <user> succeeds.
	// ListPostIDs returns only the new post.
}
```

- [x] **Step 2:** In `events_test.go`, write:

| Test | Must assert |
|---|---|
| `TestEventHandler_MatchesExample` | The example file's bytes add its post for each follower. `createdAt` equals `2026-12-01T08:30:00.12345Z`, and `maxLen` is 100. |
| `TestEventHandler_NoFollowersSucceeds` | Returns nil |
| `TestEventHandler_ReturnsDependencyErrors` | Follower and store errors are returned (`errors.Is`) |
| `TestEventHandler_RejectsBadEvents` | Returns an error without calling a dependency for `{`, `user.followed`, or a missing `id`, `occurred_at`, `post_id` or `author_id` |

Replace `TestFanout_SuccessAndErrorMapping` with `TestFanout_IsRemoved`, which asserts that `POST /api/feed/fanout` returns `404`. Update the fake store and helper to the new signatures.

- [x] **Step 3:** Run `cd services/feed-service && go test ./internal/feed/`. Expected: FAIL (the new functions are undefined).
- [x] **Step 4:** Implement the changes. Change the key prefix to `feed:v2:`. In one pipeline, use `ZADD` (score = `createdAt.UnixMicro()`) and `ZREMRANGEBYRANK key 0 -(maxLen+1)` for each user. Read with `ZREVRANGE 0 limit-1`. Remove the fan-out route and handler, and any code that only they used. Update the `NewHandler` call in `main.go`. **Keep the user-service connection for Task 6; until then, use `_ = followers` so the code compiles.**
- [x] **Step 5:** Run `docker compose up -d --wait redis`, then `FEED_TEST_REDIS_ADDR=localhost:6379 go test -count=1 -v ./...` and `go vet ./...`. Expected: all PASS, 0 SKIP.
- [x] **Step 6:** Add `events/post-created.json` to both workflow `paths` lists. Update notes 11 (lists → sorted sets) and 13 (duplicates and order). Commit: `feat(feed-service): handle post events and remove the fan-out endpoint`.

### Task 6: feed-service: read the queue

**Files:**
- Create: `services/feed-service/internal/consumer/{consumer.go,consumer_test.go}`
- Modify: `services/feed-service/cmd/server/main.go`, `services/feed-service/{go.mod,go.sum}`, `docker-compose.yml`, note 13

**Interfaces:**
- Consumes: `feed.NewEventHandler`.
- Produces (Task 12 copies this package):

```go
type SQSAPI interface {
	ReceiveMessage(ctx context.Context, in *sqs.ReceiveMessageInput, opts ...func(*sqs.Options)) (*sqs.ReceiveMessageOutput, error)
	DeleteMessage(ctx context.Context, in *sqs.DeleteMessageInput, opts ...func(*sqs.Options)) (*sqs.DeleteMessageOutput, error)
}
type Handler func(ctx context.Context, body []byte) error
func New(client SQSAPI, queueURL string, handle Handler, logger *slog.Logger) *Consumer
func (c *Consumer) Run(ctx context.Context) error
```

- [x] **Step 1:** Write these tests. The fake SQS client returns scripted results, then blocks until `ctx` is cancelled. Set the unexported `retryDelay` field to 10 ms:

| Test | Must assert |
|---|---|
| `TestConsumer_DeletesAfterSuccess` | Call order is handle, then delete, with the same receipt handle. The receive uses `MaxNumberOfMessages=1` and `WaitTimeSeconds=20`. The handler's deadline is at most 10 s away. |
| `TestConsumer_KeepsMessageAfterFailure` | When the handler fails, there is no delete, and the next message is still handled |
| `TestConsumer_ContinuesAfterAWSErrors` | After a receive error, and after a delete error, the next message is still handled. At least 10 ms passes after the receive error. |
| `TestConsumer_FinishesMessageOnShutdown` | Cancel `Run` while the handler is working. The handler's `ctx.Err()` is nil, the message is deleted using an active context, and `Run` returns nil. |
| `TestConsumer_CancelsLongPoll` | `Run` returns nil within 1 s of being cancelled during a receive |
| `TestConsumer_LogsEventIDAndType` | Success, handler-failure and delete-failure logs contain `event_id` and `event_type`. A malformed body is logged with its SQS `message_id` and does not cause a panic. |

- [x] **Step 2:** Run `go test ./internal/consumer/`. Expected: FAIL (the package has no implementation yet).
- [x] **Step 3:** Implement the consumer. Handle one message at a time, so none waits behind another in a batch. Give the handler 10 s and the delete 5 s, both based on `context.WithoutCancel(ctx)`. That is 15 s at most, below both the 30 s visibility timeout and the 20 s shutdown limit. `retryDelay` defaults to 2 s and applies after receive errors. Before handling, read only `id` and `type` from the body for the logs.
- [x] **Step 4:** Run the Step 2 command again. Expected: PASS.
- [x] **Step 5:** In `main.go`, require `FEED_QUEUE_URL` and `AWS_REGION`. Run the consumer and HTTP server in one errgroup. In Compose, give feed-service the local AWS values and queue URL, and make it depend on `aws-setup`.
- [x] **Step 6:** Run `go vet ./... && go test ./... && docker compose up -d --build && docker compose logs feed-service`. Expected: PASS; the service is running, with no repeated errors. Update note 13. Commit: `feat(feed-service): consume post events from SQS`.

### Task 7: Switch the UI and seed script, then prove the first half locally

**Files:**
- Modify: `frontend/src/{api.ts,App.tsx,App.test.tsx}`, `scripts/seed.sh`, note 13

**Interfaces:**
- Consumes: the working event flow from Tasks 3–6.

- [x] **Step 1:** Add the test `publishes as a profile without calling fan-out`. Create a profile, then post with that profile selected. Assert that the status text is exactly `Published` and that no fetched URL contains `/fanout`. Any other unmocked request returns 404.
- [x] **Step 2:** Run `cd frontend && npm test -- --run`. Expected: the new test FAILS because the UI still calls fan-out.
- [x] **Step 3:** Remove `fanoutPost` and the code that uses it. Always show `Published`. Run the tests and `npm run build`. Expected: PASS.
- [x] **Step 4:** In `seed.sh`, remove the fan-out call and collect all five post IDs. Check Bob's feed every 2 s, up to 60 times, until it contains **all five**. If time runs out, print `seed failed: not all posts reached bob's feed within 2 minutes` to stderr and exit with code 1. Failed requests count as attempts and must not end the script early.
- [x] **Step 5:** Run `bash -n scripts/seed.sh && shellcheck scripts/seed.sh`. Expected: no output. If the owner chose not to install shellcheck, skip that command and say so.
- [x] **Step 6:** Start the full stack and `npm run dev`. The seed script needs one base URL, and the Vite proxy provides it. **Ask before clearing local data:** Compose has no named volumes, so `docker compose down -v && docker compose up -d --build` removes only this project's demo data. Then run `scripts/seed.sh http://localhost:5173`. Expected: it succeeds. A second run without clearing the data should fail because `alice` already exists.
- [x] **Step 7:** Prove each case below and save the key output for note 13. Use Alice as the author and check Bob's feed:

| Case | Steps | Expected |
|---|---|---|
| Normal | Post in the UI as Alice | It reaches Bob's feed with no fan-out request |
| Old endpoint | `curl -s -o /dev/null -w '%{http_code}' -X POST localhost:8082/api/feed/fanout` | `404` |
| SNS down + restart | `docker compose stop moto`; post → `201`; `docker compose stop post-service`; `docker compose start moto`; `docker compose up -d --wait moto`; `docker compose run --rm aws-setup`; `docker compose start post-service` | The waiting post reaches Bob's feed |
| Consumer down | Stop feed-service, post, and check that the queue has 1 visible message. Start feed-service. | The post reaches Bob's feed and the queue empties |
| Bad author | Post as `not-a-real-id` and wait about 3 minutes | `snapshot-feed-dlq` has that event |

- [x] **Step 8:** Update note 13 with the results. Commit: `feat: switch feed updates from browser calls to events`.

### Task 8: AWS messaging and Pod Identity for the first half

**Files:**
- Create: `infra/env/{messaging.tf,identity.tf}`, `scripts/verify-clean_test.sh`, note 14
- Modify: `infra/env/{addons.tf,outputs.tf}`, `scripts/verify-clean.sh`

**Interfaces:**
- Produces: `aws_sns_topic.events`, `aws_sqs_queue.{feed,feed_dlq}`, `aws_sqs_queue_policy.feed`, `aws_sns_topic_subscription.feed`, `local.service_permissions`, `module.service_pod_identity`; outputs `events_topic_arn`, `feed_queue_url`, `feed_dlq_url`, `service_role_names`.

- [x] **Step 1:** In `messaging.tf`, create the topic, feed queue, DLQ, queue policy and subscription with the fixed settings. Set `sqs_managed_sse_enabled = true` on both queues. Leave the topic without a KMS key, and explain why in a comment. The queue policy allows `sqs:SendMessage` only from `sns.amazonaws.com`, only when `aws:SourceArn` equals the topic ARN. The subscription depends on the queue policy. **Nothing here depends on EKS**, so Terraform can create these resources early (SNS filter changes can take up to 15 minutes).
- [x] **Step 2:** Create `identity.tf`. Task 14 only adds entries to the map:

```hcl
locals {
  service_permissions = {
    post-service = [{ actions = ["sns:Publish"], resources = [aws_sns_topic.events.arn] }]
    feed-service = [{ actions = ["sqs:ReceiveMessage", "sqs:DeleteMessage"], resources = [aws_sqs_queue.feed.arn] }]
  }
}

module "service_pod_identity" {
  for_each = local.service_permissions
  source   = "terraform-aws-modules/eks-pod-identity/aws"
  version  = "~> 2.10"

  name                 = "${var.name}-${each.key}"
  attach_custom_policy = true
  policy_statements    = each.value

  associations = {
    this = {
      cluster_name    = module.eks.cluster_name
      namespace       = "snapshot"
      service_account = each.key
    }
  }
}
```

- [x] **Step 3:** In `addons.tf`, add these Argo CD parameters:
  - **post-service:** `env.AWS_REGION` and `env.EVENTS_TOPIC_ARN`
  - **feed-service:** `env.AWS_REGION` and `env.FEED_QUEUE_URL`

  Add `module.service_pod_identity`, the feed subscription and the feed queue policy to `argocd_apps.depends_on`. Explain both directions in a comment: they exist before the pods start, and are removed after the apps. Add the outputs; `service_role_names` is `{ for k, m in module.service_pod_identity : k => m.iam_role_name }`.
- [x] **Step 4:** Check Terraform without using AWS state, and check how the settings render:

```bash
export TF_DATA_DIR="$(mktemp -d)"
terraform -chdir=infra/env init -backend=false -input=false -lockfile=readonly
terraform fmt -check -recursive infra && terraform -chdir=infra/env validate
(cd infra/env && tflint --init && tflint)
unset TF_DATA_DIR
helm template feed-service deploy/charts/service -f deploy/values/feed-service.yaml \
  --set env.FEED_QUEUE_URL=https://sqs.example/1/snapshot-feed --set env.AWS_REGION=ap-southeast-1 \
  | grep -A1 -E 'FEED_QUEUE_URL|AWS_REGION|USER_GRPC_ADDR'
```

Expected: everything passes. All three settings appear, so the existing one was kept. If `tflint` is not installed, CI must pass before AWS session 1.

- [x] **Step 5:** Write `verify-clean_test.sh`. It puts fake `aws` and `sleep` commands first in `PATH` and asserts:

| Case | Expected |
|---|---|
| SQS returns a queue twice, then `None` | `clean: nothing billable left`, exit 0 |
| SQS always returns a queue | `LEFT: SQS queues`, exit 1 |
| SNS returns a `snapshot-events` topic | `LEFT: SNS topics`, exit 1 |
| DynamoDB returns a `snapshot-notifications` table | `LEFT: DynamoDB tables`, exit 1 |
| The SQS call fails | An `ERROR:` message, exit 2, and no `clean` message |

- [x] **Step 6:** Run `bash scripts/verify-clean_test.sh`. Expected: FAIL, because these checks do not exist yet.
- [x] **Step 7:** Add checks for topics (ARN contains `:snapshot`), queues (`--queue-name-prefix snapshot`) and tables (name starts with `snapshot`). Check queues up to 12 times, 10 s apart, because deleted ones can stay visible for 60 s. If one is still there after the last check, report it as `LEFT`. An AWS error must still exit with code 2. Run the test again. Expected: PASS.
- [x] **Step 8:** Write note 14, including the order of Pod Identity links and pods. Commit: `feat(infra): add feed messaging and per-service Pod Identity`.

### Task 9: AWS session 1

**Files:**
- Modify: notes 13 and 14; `deploy/values/user-service.yaml` (changed, then restored, through Git)

Run `export AWS_PROFILE=quang-son-free-acc AWS_REGION=ap-southeast-1` first. **Each step marked ASK needs a separate yes. If anything fails after `make up`, the environment is still costing credits: tell the owner, then ask whether to fix it or run `make down`.**

- [x] **Step 1:** Run the full test suite for each changed service, the frontend tests and the Terraform checks. Run `make verify-clean`. Expected: all PASS, and `clean: nothing billable left`.
- [x] **Review gate (extra review 1):** Have a fresh reviewer check everything from the branch's starting commit to `HEAD`. Follow the Execution section. Do not push until this is done.
- [x] **Step 2:** Check that the account is still on the Free plan and how many credits remain. Look up current regional prices and tell the owner the expected session cost. Run `git fetch origin && git rebase origin/main`, then show the commits to be pushed. **ASK** to push, then push.
- [x] **Step 3:** Save the pushed SHA. Wait for every triggered workflow to pass (`gh run list -R PhamNhatQuang207/snapshot --commit <sha>`). Run `git fetch origin && git rebase origin/main`. Check that `deploy/values/{post,feed,user}-service.yaml` all have the SHA's first 12 characters as their image tag (user-service is included because of the invalid-ID fix). **Do not continue until they do.**
- [x] **Step 4:** Review the real plan in a private folder outside the repo. Plans contain secrets, so do not print sensitive values or the raw JSON, and always delete the folder afterwards:

```bash
plan_dir="$(mktemp -d)"
terraform -chdir=infra/env init -input=false
terraform -chdir=infra/env plan -input=false -out="$plan_dir/env.tfplan"
terraform -chdir=infra/env show "$plan_dir/env.tfplan" | grep -nE 'aws_(sns|sqs|iam|eks_pod)|sns:|sqs:|Plan:'
rm -rf "$plan_dir"
```

Expected: no changes or destroys, because the environment is down. Compare every planned role and queue policy with §8. Some ARNs will not be known yet; Step 6 checks the real ones.

- [x] **Step 5:** **ASK** to apply, stating the expected cost, then run `make up`. It makes its own plan, so do not change any code after the Step 4 review. Expected: it finishes, and the seed script confirms that all 5 posts reached Bob's feed. If seeding fails, rerunning `make up` skips it. **A successful rerun does not prove that events work**; check the feed separately.
- [x] **Step 6:** Prove permissions:
  - For each role in `terraform -chdir=infra/env output -json service_role_names`, run `aws iam list-attached-role-policies` and `aws iam list-role-policies`. Read each attached policy with `get-policy` and `get-policy-version`. Expected: only the §8 actions, on exact ARNs.
  - Check the feed queue's real policy. Expected: only this SNS topic can send.
  - Check the **names** of the environment variables in the post and feed pods (`kubectl -n snapshot get pods -o json | jq -r '.items[].spec.containers[].env[]?.name' | sort -u`). Expected: `AWS_CONTAINER_CREDENTIALS_FULL_URI` is there, and `AWS_ACCESS_KEY_ID` is not. Check that the two secrets loaded by `envFrom` have no AWS key names either, without printing their values.
- [x] **Step 7:** Through CloudFront, post in the UI as Alice. Expected: it reaches Bob's feed, and the browser makes no fan-out request. Find the same `event_id` in the post-service and feed-service logs.
- [x] **Step 8 (outage exercise):** Do this **before** the bad-author demo. Explain that the users API will be down, then:
  1. Save the IDs of Alice and Bob. Run `yq -i '.replicas = 0' deploy/values/user-service.yaml`, and commit it as `chore(exercise): stop user-service`. Save the commit's SHA after any rebase. **ASK**, then push.
  2. Run `kubectl -n argocd annotate application user-service argocd.argoproj.io/refresh=normal --overwrite`. Wait until user-service has no pods.
  3. Post as Alice using the API. Wait about 3 minutes, until the feed DLQ contains that post's event. Inspect it with `--visibility-timeout 0`.
  4. Run `git revert --no-commit <saved-sha>`, and commit it as `chore(exercise): restore user-service`. **ASK**, then push. Refresh Argo CD and wait for `kubectl -n snapshot rollout status deploy/user-service`. Both user-service pods must be ready.
  5. Get both queue ARNs. Run `aws sqs start-message-move-task --source-arn <feed-dlq-arn> --destination-arn <feed-queue-arn>`. Check `list-message-move-tasks` until it reports `COMPLETED`. Expected: the post reaches Bob's feed, and the DLQ is empty.
- [x] **Step 9:** Post as `not-a-real-id`. Expected: after about 3 minutes, the feed DLQ contains that event. Explain why a redrive would not fix it.
- [x] **Step 10:** Save the key results without account secrets. **ASK** to destroy, then run `make down`, followed by `make verify-clean`. Expected: `clean: nothing billable left`. Report the remaining credits; billing data can be delayed.
- [x] **Step 11:** Add the results to notes 13 and 14. Commit: `docs(learn): record first-half AWS results`.

---

# Second half: notifications

### Task 10: user-service: announce new follows

**Files:**
- Create: `events/user-followed.json`, `services/user-service/internal/users/{events.go,events_test.go}`, note 15
- Modify: `services/user-service/internal/users/{user.go,postgres.go,handler.go,fake_store_test.go,handler_test.go,postgres_test.go}`, `services/user-service/cmd/server/main.go`, `services/user-service/{go.mod,go.sum}`, `.github/workflows/user-service.yml`, `local/aws-setup.sh`, `docker-compose.yml`

**Interfaces:**
- Produces:

```go
type UserFollowedData struct {
	FollowerID string `json:"follower_id"`
	FolloweeID string `json:"followee_id"`
}
type Event struct {
	ID         string           `json:"id"`
	Type       string           `json:"type"`
	OccurredAt time.Time        `json:"occurred_at"`
	Data       UserFollowedData `json:"data"`
}
func NewUserFollowed(eventID, followerID, followeeID string, createdAt time.Time) Event

type EventPublisher interface{ Publish(ctx context.Context, e Event) error }
// SNSAPI is the same one-method interface as in post-service's sns.go.
func NewSNSPublisher(client SNSAPI, topicARN string) EventPublisher

// In Store. created is false if the follow already existed:
Follow(ctx context.Context, followerID, followeeID string) (createdAt time.Time, created bool, err error)

func NewHandler(store Store, publisher EventPublisher, logger *slog.Logger) http.Handler
```

- [x] **Step 1:** Extend `aws-setup.sh`, which must still be safe to rerun:
  - Create `snapshot-notification-dlq`, then `snapshot-notification` with the fixed settings, then its subscription filtered to `user.followed`.
  - Create `snapshot-audit` with 3600 s retention, no DLQ and an unfiltered subscription. Both new subscriptions use raw delivery.
  - Create a `PAY_PER_REQUEST` table with string keys `user_id` (HASH) and `sk` (RANGE), only if it does not exist. Wait until it is ready.

  Run it twice. Expected: both runs succeed. `laws` shows 3 subscriptions and 1 table.
- [x] **Step 2:** Create the example. Its time also has fewer than six decimal places:

```json
{"id":"c2a7e0d4-8b1f-4c39-b6a5-7e9d2f4a1b22","type":"user.followed","occurred_at":"2026-12-01T09:15:00.5Z","data":{"follower_id":"22222222-2222-2222-2222-222222222222","followee_id":"11111111-1111-1111-1111-111111111111"}}
```

- [x] **Step 3:** Write these tests:

| Test | Must assert |
|---|---|
| `TestUserFollowed_MatchesExample` | The same comparison as in Task 3, with a UTC+7 input time |
| `TestSNSPublisher_SendsEventAndType` | `TopicArn` is correct. `Message` decodes to the event, and the `event_type` attribute is the String `user.followed`. A client error is returned. |
| `TestFollow_PublishesOnlyNewFollows` | Follow twice → 1 event with the right IDs, a non-empty UUID and the store's `createdAt`. Unfollow, then follow again → a second event with a different ID. Every response is `204`. |
| `TestFollow_RejectedFollowPublishesNothing` | Self-follow and unknown-user requests publish 0 events |
| `TestFollow_PublishFailureStillReturns204` | Returns `204`. The error log contains `event_id` and `event_type`. The store still has the follow. |
| `TestFollow_LogsPublishedEvent` | The success log contains `event_id` and `event_type` |
| `TestFollow_PublishSurvivesDisconnect` | With an already-cancelled request context and a fake store that ignores cancellation, the publisher's `ctx.Err()` is nil and its deadline is at most 2 s away |
| `TestFollow_SlowPublishIsBounded` | If the publisher blocks until `ctx.Done()`, the response is `204` in under 3 s |

Extend the Postgres test. The first follow returns `created=true` and a non-zero time. Following again returns `false`. After an unfollow, following again returns `true`. The self-follow and unknown-user errors do not change.

- [x] **Step 4:** Run `cd services/user-service && go test ./internal/users/`. Expected: FAIL (the new names are undefined).
- [x] **Step 5:** Implement the changes. Add `RETURNING created_at` to the existing `ON CONFLICT DO NOTHING` insert. `pgx.ErrNoRows` means the follow already existed, so check for it **before** calling `mapPgError`. Publish under one 2 s limit on `context.WithoutCancel(r.Context())`. SDK retries use the same context, so they stay within the limit.
- [x] **Step 6:** In `main.go`, require `EVENTS_TOPIC_ARN` and `AWS_REGION`. In Compose, give user-service the local AWS values and topic ARN, and make it depend on `aws-setup`.
- [x] **Step 7:** Run `USERS_TEST_DATABASE_URL='postgres://app:local@localhost:5433/snapshot?sslmode=disable' go test -count=1 -v ./... && go vet ./...`. Expected: all PASS, 0 SKIP.
- [x] **Step 8:** Add `events/user-followed.json` to both workflow `paths` lists. Start note 15 (direct publishing compared with the outbox). Commit: `feat(user-service): announce new follows`.

### Task 11: notification-service: inbox storage and API

**Files:**
- Create: `services/notification-service/{go.mod,go.sum}`, `services/notification-service/internal/notifications/{notification.go,dynamo.go,dynamo_test.go,handler.go,handler_test.go}`
- Modify: note 15

**Interfaces:**
- Produces (module `github.com/PhamNhatQuang207/snapshot/services/notification-service`, Go 1.27.3):

```go
const ListLimit = 50

type Notification struct {
	ID        string    `json:"id"`
	Type      string    `json:"type"`
	ActorID   string    `json:"actor_id"`
	CreatedAt time.Time `json:"created_at"`
}
type Store interface {
	Add(ctx context.Context, recipientID string, n Notification) error // storing it again succeeds
	List(ctx context.Context, recipientID string, limit int) ([]Notification, error) // newest first
}
type DynamoAPI interface {
	PutItem(ctx context.Context, in *dynamodb.PutItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error)
	Query(ctx context.Context, in *dynamodb.QueryInput, opts ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error)
}
func NewDynamoStore(client DynamoAPI, table string) *DynamoStore
func sortKey(createdAt time.Time, eventID string) string
func NewHandler(store Store, logger *slog.Logger) http.Handler
```

- [x] **Step 1:** Write these store tests. `TestDynamoStore_Integration` skips unless `NOTIFICATIONS_TEST_DYNAMODB_ENDPOINT` is set, and creates and deletes its own uniquely named table:

```go
func TestSortKey_FixedWidth(t *testing.T) {
	// 09:15:00.5 UTC on 2026-12-01, event "e1" -> "2026-12-01T09:15:00.500000Z#e1".
	// The same moment in UTC+7 gives the same key.
	// Keys at .500000 and .500001 sort in time order; so do keys at .000000 and .100000.
}
func TestDynamoStore_Integration(t *testing.T) {
	// For alice, add n1 at .5s, n3 at .500002s, n2 at .500001s, then n2 again (nil error).
	// For bob, add other. List(alice, 50) = [n3 n2 n1] with every field intact.
	// List(alice, 2) = [n3 n2]. List(nobody, 50) is a non-nil empty slice.
}
func TestDynamoStore_ReturnsOtherErrors(t *testing.T) {
	// With a fake client, Add and List return non-condition errors (errors.Is).
}
```

- [x] **Step 2:** Write these API tests:

| Request | Must assert |
|---|---|
| `GET /healthz`, `GET /readyz` | `200` with `{"status":"ok"}` and `{"status":"ready"}`, even when the fake store fails. The store is never called. |
| `GET /api/notifications` (missing or blank `user_id`) | `400 {"error":"user_id is required"}` |
| Normal list | `200`, with items exactly as in the §7 response shape, in the store's order. The store receives limit 50 and a deadline at most 3 s away. |
| Empty inbox, including a nil slice from the store | `200`, and the body contains `"notifications":[]` |
| Store error | `503 {"error":"notifications unavailable"}`. The real error is logged but not returned. |

- [x] **Step 3:** Run `cd services/notification-service && go test ./...`. Expected: FAIL (the new names are undefined).
- [x] **Step 4:** Implement it. Format the sort key's time in UTC with the layout `2006-01-02T15:04:05.000000Z`. Each item has string attributes `user_id`, `sk`, `event_id`, `type`, `actor_id` and `created_at` (same time layout). `Add` uses `attribute_not_exists(user_id)` and treats `ConditionalCheckFailedException` as success. `List` queries by `user_id` with `ScanIndexForward=false` and the given limit. Use the pinned SDK versions.
- [x] **Step 5:** Run `docker compose up -d --wait moto`, then `NOTIFICATIONS_TEST_DYNAMODB_ENDPOINT=http://localhost:5000 go test -count=1 -v ./... && go vet ./...`. Use static dummy credentials in the integration test. Expected: all PASS, 0 SKIP.
- [x] **Step 6:** Update note 15 (why these keys suit this query). Commit: `feat(notification-service): add DynamoDB inbox and API`.

### Task 12: notification-service: read events and run the service

**Files:**
- Create: `services/notification-service/internal/notifications/{events.go,events_test.go}`, `services/notification-service/internal/{consumer,httpserver}/` (copied from feed-service with their tests), `services/notification-service/cmd/server/main.go`, `services/notification-service/Dockerfile`, `deploy/values/notification-service.yaml`, `.github/workflows/notification-service.yml`
- Modify: `services/notification-service/{go.mod,go.sum}`, `docker-compose.yml`, note 15

**Interfaces:**
- Consumes: Task 6's consumer API; Task 11's `Store`, `Notification` and `NewHandler`.
- Produces: `func NewEventHandler(store Store) func(ctx context.Context, body []byte) error`; image `notification-service` on port 8080 (local host port 8083).

- [x] **Step 1:** Write these tests:

| Test | Must assert |
|---|---|
| `TestEventHandler_MatchesExample` | The bytes of `user-followed.json` call `Add` for recipient `1111…`. The notification has the event's ID, type `user.followed`, actor `2222…`, and a time equal to `2026-12-01T09:15:00.5Z`. |
| `TestEventHandler_ReturnsStoreError` | The store error is returned (`errors.Is`) |
| `TestEventHandler_RejectsBadEvents` | Returns an error and makes 0 store calls for `{`, `post.created`, or a missing `id`, `occurred_at`, `follower_id` or `followee_id` |

- [x] **Step 2:** Run `go test ./internal/notifications/ -run EventHandler`. Expected: FAIL (`NewEventHandler` is undefined). Implement it and run the test again. Expected: PASS.
- [x] **Extra check (from review 1):** Test that `DynamoStore.Add` stops soon after its context deadline when a local server never replies. The consumer's time limits depend on this.
- [x] **Step 3:** Copy both packages and their tests from feed-service, changing only import paths if needed. In `main.go`, require `NOTIFICATION_QUEUE_URL`, `NOTIFICATIONS_TABLE` and `AWS_REGION`, and default `PORT` to 8080. Run the consumer and HTTP server in one errgroup, with the same 5 s header timeout and 20 s shutdown limit as feed-service. Run `go vet ./... && go test ./...`. Expected: PASS.
- [x] **Step 4:** Add the remaining files:
  - **Dockerfile:** follow feed-service's, but remove `gen/go` because this service does not use gRPC. Keep the repo root as the build context.
  - **Workflow:** copy `feed-service.yml` and change every service name and path. Set both `paths` lists to `services/notification-service/**`, `events/user-followed.json` and the workflow itself.
  - **Values file:** use the same ECR registry, with repository `notification-service` and `tag: ""`. CI sets the tag before AWS session 2. Keep the default two pods, and add no secret or gRPC settings.
  - **Compose:** use port `8083:8080`, the local AWS values, the queue URL and the table name. Make it depend on `aws-setup`.
- [x] **Step 5:** Run `docker compose up -d --build`. Create two users with the API and have one follow the other. Then run `curl -fsS "localhost:8083/api/notifications?user_id=<followee>" | jq .`. Expected: one notification with the right `actor_id`. The audit queue has an event with the same ID.
- [x] **Step 6:** Run `docker compose run --rm --no-deps -e NOTIFICATIONS_TABLE= notification-service; echo "exit=$?"`. Expected: it logs `NOTIFICATIONS_TABLE is required` and exits with code 1.
- [x] **Step 7:** Run `helm template notification-service deploy/charts/service -f deploy/values/notification-service.yaml --set image.tag=test`. Expected: 2 replicas, HTTP probes, no gRPC Service and no ExternalSecret. Update note 15. Commit: `feat(notification-service): consume follow events`.

### Task 13: Notifications tab, seed check and local proof

**Files:**
- Create: `frontend/src/{Notifications.tsx,Notifications.test.tsx,time.ts}`
- Modify: `frontend/src/{api.ts,App.tsx,App.test.tsx,index.css}`, `frontend/vite.config.ts`, `scripts/seed.sh`, note 15

**Interfaces:**
- Consumes: the §7 API response shape.
- Produces:

```ts
export type Notification = { id: string; type: string; actor_id: string; created_at: string }
export async function listNotifications(userId: string): Promise<Notification[]>
export function timeAgo(iso: string): string // moved unchanged to time.ts
export default function Notifications(props: { userId: string; users: User[]; onChooseProfile: () => void })
```

- [x] **Step 1:** Write these component tests:

| Test | Must assert |
|---|---|
| `lists notifications in API order` | `Bob followed you` appears before `Chi followed you`, and each has a relative time |
| `shows Someone for an unknown follower` | `Someone followed you` |
| `shows an empty inbox` | `No notifications yet` |
| `asks for a profile` | With `userId=""`, `Choose profile` calls `onChooseProfile`, and nothing is fetched |
| `refreshes` | Clicking `Refresh notifications` fetches again and shows the new item |
| `shows an error and can retry` | A `503` shows `notifications unavailable` in an alert. Refreshing successfully clears it. |
| `never shows another profile's inbox` | Start loading Alice's inbox but delay its response. Change to Bob, whose response arrives first, then let Alice's finish: only Bob's inbox appears. Also, once Alice's inbox is showing, changing to Bob hides it before Bob's response arrives. Repeat the delayed-response check for an Alice **Refresh**. |

In `App.test.tsx`, add `opens the Notifications tab`. With a profile selected, click the tab. The inbox appears, the tab has `aria-selected="true"`, and the post list is hidden. Return to All Posts, and the posts are visible again.

- [x] **Step 2:** Run `cd frontend && npm test -- --run`. Expected: FAIL (the component and tab do not exist).
- [x] **Step 3:** Implement the UI. Move `timeAgo`, and add `'notifications'` to `FeedTab`. Show the panel only while its tab is open, so opening the tab loads it. Key `Notifications` by the selected user's ID so React resets its state when that changes. Responses from an unmounted panel or an older request must be ignored. Use `displayedPosts = []` on this tab so the post keyboard controls do nothing. Reuse the existing button, empty-state, avatar and banner styles. Check that all three tabs fit on mobile. Proxy `/api/notifications` to `http://localhost:8083` in Vite.
- [x] **Step 4:** Run `npm test -- --run && npm run build`. Expected: PASS.
- [x] **Step 5:** In `seed.sh`, after the feed check, check Alice's inbox every 2 s, up to 60 times, for a `user.followed` notification with Bob's ID as `actor_id`. If time runs out, print `seed failed: alice's notification did not arrive within 2 minutes` to stderr and exit with code 1. Failed requests count as attempts. Repeat Task 7 Step 5.
- [x] **Step 6:** **ASK** before clearing the local demo data again. Rebuild the stack and run the seed script through Vite. Expected: success. Then prove each case:

| Case | Expected |
|---|---|
| Select Alice and open Notifications | `Bob followed you` |
| Create Chi, follow Alice as Chi, then return to Alice's inbox and refresh | `Chi followed you` is first |
| Follow Alice as Chi again **through the API**, without unfollowing | `204`, and no new notification |
| Unfollow and follow again | The old notification stays, and a second one appears |
| Send `not-json` straight to `snapshot-notification` using `laws`, and wait about 3 minutes | It reaches `snapshot-notification-dlq`, and later follows still work |
| Check the tab at phone width and with the keyboard | It is usable, with no overlap |

- [x] **Step 7:** Update note 15, including that **anyone can read anyone's inbox until Cognito**. Commit: `feat(frontend): add a notifications inbox`.

### Task 14: AWS setup for the second half

**Files:**
- Modify: `infra/bootstrap/variables.tf`, `infra/env/{messaging,identity,edge,addons,outputs}.tf`, `scripts/up.sh`, notes 14 and 15

**Interfaces:**
- Consumes: Task 8's Terraform names.
- Produces: `aws_sqs_queue.{notification,notification_dlq,audit}`, `aws_sqs_queue_policy.{notification,audit}`, `aws_sns_topic_subscription.{notification,audit}`, `aws_dynamodb_table.notifications`, `aws_lb_target_group.notification_service`; outputs `notification_queue_url`, `notification_dlq_url`, `audit_queue_url`, `notifications_table`, `notification_service_target_group_arn`.

- [x] **Step 1:** Add `notification-service` to the default `ecr_repositories` list. **Do not apply it yet.**
- [x] **Step 2:** Add the notification queue and its DLQ, the audit queue, queue policies and subscriptions. Follow the pattern and fixed values from Task 8. The audit queue keeps messages for 3600 s and has no DLQ or filter. Add the `PAY_PER_REQUEST` table with string keys `user_id` and `sk`, and `deletion_protection_enabled = false`. None of these resources depends on EKS.
- [x] **Step 3:** Add exactly these entries to `service_permissions`:

```hcl
user-service = [{ actions = ["sns:Publish"], resources = [aws_sns_topic.events.arn] }]
notification-service = [
  { actions = ["sqs:ReceiveMessage", "sqs:DeleteMessage"], resources = [aws_sqs_queue.notification.arn] },
  { actions = ["dynamodb:PutItem", "dynamodb:Query"], resources = [aws_dynamodb_table.notifications.arn] },
]
```

- [x] **Step 4:** In `edge.tf`, copy the feed-service target group and rule. Name the target group `snapshot-notification-service`, which is within the 32-character limit. Route `/api/notifications` and `/api/notifications/*` with priority 40.
- [x] **Step 5:** In `addons.tf`, give user-service `env.AWS_REGION` and `env.EVENTS_TOPIC_ARN`. Copy the feed-service app as `notification-service` with its own values file and target group ARN, plus `env.AWS_REGION`, `env.NOTIFICATION_QUEUE_URL` and `env.NOTIFICATIONS_TABLE`. Add the new subscriptions, queue policies and table to `argocd_apps.depends_on`. Add the outputs.
- [x] **Step 6:** In `up.sh`, add notification-service to the Argo CD wait. Also require `200` from `/api/notifications?user_id=probe` in the API wait. Update the Terraform progress message.
- [x] **Step 7:** Repeat Task 8 Step 4's Terraform checks for `infra/env`, using a fresh temporary `TF_DATA_DIR`. Use another for `infra/bootstrap`. Run `bash -n scripts/up.sh`, `shellcheck scripts/up.sh` (with the same exception as Task 7) and `bash scripts/verify-clean_test.sh`. Expected: all PASS.
- [x] **Step 8:** Update notes 14 and 15. Commit: `feat(infra): add notification-service, its inbox table and the audit queue`.

### Task 15: AWS session 2

**Files:**
- Modify: notes 14 and 15

The setup, approval and failure rules from Task 9 apply.

- [x] **Step 1:** Run every service's tests, the frontend tests and build, the Terraform checks and `make verify-clean`. Expected: all PASS, and `clean: nothing billable left`.
- [x] **Review gate (extra review 2):** Have a fresh reviewer check everything since AWS session 1's code push, including how it works with the first half. Follow the Execution section. Do not apply the bootstrap change or push until this is done.
- [x] **Step 2:** Check the plan type and remaining credits. Look up current prices, including ECR storage, and tell the owner the expected cost.
- [x] **Step 3 (bootstrap first):** Create a private temporary folder outside the repo. Run `terraform -chdir=infra/bootstrap init -input=false`, then save a bootstrap plan in that folder. Expected: 2 to add (ECR repository and lifecycle policy), 1 to change (CI's push policy) and 0 to destroy. **If it differs, stop.** Show the plan summary, **ASK** to apply, and apply that **saved** plan. Delete the folder, whether or not the apply happened.
- [x] **Step 4:** Rebase on `origin/main` and show the commits. **ASK** to push, then push. As in Task 9 Step 3, wait for every workflow to pass, then rebase. Check that `deploy/values/{user,notification}-service.yaml` both have the pushed SHA's first 12 characters as their image tag.
- [x] **Step 5:** Review the environment plan as in Task 9 Step 4, but add `aws_dynamodb` and `dynamodb:` to the search. Check all four service roles and all three queue policies against §8. Expected: no changes or destroys. **ASK** to apply, then run `make up`. Expected: the seed script confirms both Bob's feed and Alice's notification.
- [x] **Step 6:** Repeat Task 9 Step 6 for all four roles, all three queue policies and the pods of all four services. user-service, post-service and feed-service load secrets with `envFrom`, so check those key names too. Expected: only the §8 permissions, and no AWS access keys.
- [x] **Step 7:** Through CloudFront, create a **new** user and follow Alice. Her inbox shows the new notification after a refresh. Save its ID as `event_id`, then look for it in the audit queue:

```bash
audit_url="$(terraform -chdir=infra/env output -raw audit_queue_url)"
for _ in $(seq 1 10); do
  aws sqs receive-message --queue-url "$audit_url" --max-number-of-messages 10 \
    --visibility-timeout 0 --wait-time-seconds 2 --query 'Messages[].Body' --output json
done | jq -r '.[]? | fromjson | select(.id == "'"$event_id"'") | "\(.type) \(.id)"' | sort -u
```

Expected: one line, `user.followed <event_id>`. SQS may not return every message on each call, so repeat the command if needed. This shows that the event in Alice's inbox also reached the audit queue. Find the same ID in the user-service and notification-service logs.

- [x] **Step 8:** Repeat Task 9 Step 7 to show that the first half still works.
- [x] **Step 9:** Save the key results. **ASK** to destroy, then run `make down` and `make verify-clean`. Expected: `clean: nothing billable left`. Report the remaining credits, then explain that only the bootstrap layer remains, including its new ECR repository and stored images.
- [x] **Step 10:** Add the results to notes 14 and 15. Commit: `docs(learn): record second-half AWS results`.

### Task 16: Wrap up

**Files:**
- Modify: `README.md`, `CLAUDE.md`, `docs/learn/00-overview.md`, notes 13–15, this plan

- [x] **Step 1:** Update the README's status, AWS flow, layout, local setup, tests and release steps for all four services, Moto and events. Note that the linked architecture diagram does not include them if it is still out of date.
- [x] **Step 2:** Update the services, local stack, test commands and milestone status in `CLAUDE.md`. Add notes 13–15 to `00-overview.md` if it lists the notes.
- [x] **Step 3:** Check that notes 13–15 use the exact headings and explain:
  - why follows do not use an outbox
  - that nothing cleans up sent outbox rows, and what production would do
  - that an SNS → SQS delivery can fail without a subscription DLQ
  - that inboxes are public until Cognito
  - why publishers wait for subscriptions
- [x] **Step 4:** Check each §2 goal and each row of the §9 proof table against saved results. Report anything that was not proven. Do not tick it.
- [x] **Final review:** Have a fresh reviewer check the whole branch, from its starting commit to `HEAD`. Follow the Execution section. If a fix changes anything already proven on AWS, tell the owner what needs testing again and **ASK** before starting another AWS session.
- [x] **Step 5:** Commit: `docs: complete Milestone 2B`. Show the commits that have not been pushed, then **ASK** before pushing. The environment is down, so this push must not run `make up`.
- [x] **Step 6:** Ask the owner to choose the order of the remaining milestones, using the Milestone 1 roadmap (Cognito before photos, plus HPA). Do not start the next milestone. *(Owner chose 2026-12-02: Cognito → photos + thumbnail Lambda → observability → HPA + resilience demos → Ansible.)*

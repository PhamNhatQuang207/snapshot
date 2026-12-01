# 15 · DynamoDB and SNS Fan-Out

## What it is

- **Direct publishing vs. outbox:** user-service publishes `user.followed` straight to SNS after the database write succeeds, instead of writing to an outbox table first.
- **SNS fan-out:** one event published to `snapshot-events` can go to multiple SQS queues at once—filtered queues for real consumers (`snapshot-feed`, `snapshot-notification`) and an unfiltered audit queue (`snapshot-audit`) that receives every event.
- **DynamoDB:** a managed NoSQL key-value/document store used here for notification-service's per-user inbox (`snapshot-notifications`).

## Why big tech uses it

- **Matching reliability to cost:** a lost `post.created` event leaves a post out of followers' feeds forever, so post-service pays for an outbox table and relay loop. A lost `user.followed` event only costs one notification (the follow itself and future posts still work), so direct publishing avoids extra app complexity and demonstrates choosing the right trade-off.
- **Fan-out without coupling:** publishers emit one event to SNS without knowing which queues (or how many) listen to it. Adding an audit queue or a future analytics consumer takes zero changes in user-service or post-service.

## How it's wired here

- **Direct follow publishing (`user-service`):**
  - `users.Follow` runs `INSERT INTO users.follows ... ON CONFLICT DO NOTHING RETURNING created_at`. Only when Postgres returns a row (`created = true`) does `user-service` publish `user.followed` with `occurred_at = created_at`. Re-following without unfollowing produces no row and no duplicate notification; unfollowing and following again inserts a new row and sends a new event.
  - Publishing runs under `context.WithTimeout(context.WithoutCancel(r.Context()), 2*time.Second)` so a browser closing the tab right after the follow saves does not cancel the SNS call, while an SNS outage can add at most 2 seconds (including SDK retries) to `POST /api/users/{id}/follow`.
  - If SNS fails, user-service logs the error with `event_id` and `event_type` and still returns `204`—the follow already succeeded in Postgres.
- **Contract check:** `events/user-followed.json` is tested by both user-service (publisher) and notification-service (consumer), and triggers CI for both services.
- **DynamoDB inbox (`notification-service`):**
  - **Keys follow the query:** the app asks "give me the newest 50 notifications for user X." So `user_id` is the **partition key** (keeps one person's inbox together on one logical partition) and `sk` (`<UTC time>#<event_id>`) is the **sort key** (sorts chronologically and prevents collisions if two follows happen in the same microsecond). Reading newest-first is a single `Query` on `user_id = :u` with `ScanIndexForward = false` and `Limit = 50`.
  - **Fixed-width UTC timestamps:** Go's `RFC3339Nano` omits trailing zeros (`.5Z` vs `.500000Z`), and lexicographical sort treats `#` (ASCII 35) vs `0`–`9` (ASCII 48–57) differently when lengths vary. Formatting with `2006-01-02T15:04:05.000000Z` guarantees every timestamp is the same width in UTC, so string order matches time order.
  - **Idempotent writes:** `PutItem` uses `ConditionExpression: attribute_not_exists(user_id)` (which DynamoDB evaluates against the full `(user_id, sk)` primary key) and treats `ConditionalCheckFailedException` as success. A repeated SQS message writes nothing twice and deletes cleanly.
  - **Health checks:** `/healthz` and `/readyz` never call DynamoDB, so an AWS outage won't take both pods out of service or require extra IAM permissions.
- **SQS consumer (`notification-service`):**
  - Reads `snapshot-notification` one message at a time (`MaxNumberOfMessages=1`, `WaitTimeSeconds=20`) with a 10 s handler limit and 5 s delete limit under `context.WithoutCancel(ctx)`, safely below the 30 s visibility timeout and 20 s shutdown limit.
  - `TestDynamoStore_AddStopsAtDeadline` proved against an unresponsive local HTTP server that `DynamoStore.Add` stops promptly at its 200 ms context deadline (under 1 s total), so the consumer's timeout holds with the real AWS SDK v2 client.
- **SNS fan-out (`snapshot-audit` & multi-consumer `post.created`):**
  - `snapshot-events` fans out to `snapshot-feed` (filter `post.created`), `snapshot-notification` (filter `user.followed`, `post.created`), and `snapshot-audit` (no filter, 1-hour retention, no DLQ). One `post.created` event is delivered to **three** queues at once: `snapshot-feed`, `snapshot-notification`, and `snapshot-audit`.
  - When `notification-service` receives `post.created`, the event only carries `post_id` and `author_id` (not the follower list). So `notification-service` calls `user-service` over gRPC (`GetFollowers`, 2 s timeout) to fetch the recipients and writes one DynamoDB notification per follower ("Events announce; gRPC answers questions").
  - Publishers still start only after all subscriptions and queue policies are created (`aws-setup` locally, Terraform `depends_on` for `argocd_apps`), because an event published to SNS before a subscription exists—or whose SNS → SQS delivery fails when there is no subscription DLQ—is never delivered to that queue.
- **No login yet:** there is no authentication yet, so anyone who can reach the site can act as any user and read anyone's notifications. This is acceptable for demo data until Cognito is added.
- **AWS wiring (`infra/env/` & `infra/bootstrap/`):**
  - `infra/bootstrap/variables.tf` adds the `notification-service` ECR repository (which also grants CI push access automatically).
  - `infra/env/messaging.tf` adds `snapshot-notification` + `snapshot-notification-dlq` (visibility 30 s, `maxReceiveCount` 5, retention 4 days / 14 days), `snapshot-audit` (retention 1 hour, unfiltered subscription, no DLQ), queue policies restricting `sqs:SendMessage` to `sns.amazonaws.com` with `aws:SourceArn = snapshot-events`, and the `PAY_PER_REQUEST` DynamoDB table `snapshot-notifications` (`deletion_protection_enabled = false`).
  - `infra/env/edge.tf` adds target group `snapshot-notification-service` and ALB listener rule priority 40 for `/api/notifications` and `/api/notifications/*`.
  - `infra/env/addons.tf` passes `AWS_REGION` + `EVENTS_TOPIC_ARN` to `user-service`, adds the `notification-service` Argo CD app with `AWS_REGION`, `NOTIFICATION_QUEUE_URL`, and `NOTIFICATIONS_TABLE`, and puts all queue policies, subscriptions, Pod Identity links, and DynamoDB table in `argocd_apps.depends_on`.

### Second-half results on the local stack (2026-12-01)

| Test | Result |
|---|---|
| `scripts/seed.sh` through Vite | Seeded Bob following Alice and 5 posts; waited until both Bob's feed and Alice's notification arrived |
| Alice's Notifications tab | Showed `Bob followed you` |
| Chi created and followed Alice, then refreshed | `Chi followed you` appeared above `Bob followed you` |
| Chi followed Alice again without unfollowing | Returned `204`, inbox count stayed 2 (no duplicate event published) |
| Chi unfollowed and followed again | Old notification stayed and a new one appeared (count became 3) |
| `not-json` sent directly to `snapshot-notification` | Failed 5 times (~3 minutes) and moved to `snapshot-notification-dlq`; later follow from Dan still arrived (count became 4) |
| Phone width (`375x812`) & keyboard | All 3 tabs and `Refresh notifications` worked by keyboard with no overlap or horizontal overflow |

### Second-half results on AWS (session 2, 2026-12-01)

| Test | Result |
|---|---|
| `make up` + `scripts/seed.sh` | Applied in ~14m32s (`130 added`). Seed confirmed both Bob's Home Feed (5 posts) and Alice's Notifications inbox (`Bob followed you`) through CloudFront. |
| Follow flow through CloudFront + audit queue | Created `Charlie`, followed `@alice` -> Alice's Notifications tab showed `Charlie followed you`. The same `event_id` (`d7f5f08e-5f04-4606-9447-02a73becf6b6`) appeared in `snapshot-audit` (`user.followed`), `user-service` logs, and `notification-service` logs (**40 ms** later). |
| First-half post flow through CloudFront | Alice posted `"Hello from AWS session 2"` (`post_id = b5c26e10-9bb4-42cf-a1c2-871de90918f2`) with zero `/fanout` browser requests; it reached Bob's feed (`01 / 06`). The same `event_id` (`8e73c85e-508b-478f-8f37-0de7b58a1532`) appeared in `snapshot-audit`, `post-service` logs, and `feed-service` logs (**33 ms** later). |
| Extended `post.created` fan-out via Pub/Sub + gRPC `GetFollowers` | Alice posted `"New post notification live on AWS"` (`post_id = cf5690ae-fb9b-431c-bf2b-8f1770f7ac1e`) -> both Bob and Charlie saw `Alice shared a new moment` at the top of their Notifications tab on CloudFront. The same `event_id` (`7f95f4bb-5820-401b-aefc-8cc30c4c08d1`) reached all 3 queues/consumers: `post-service` -> `feed-service` (**39 ms**), `notification-service` (**87 ms**, calling `user-service` gRPC `GetFollowers`), and `snapshot-audit`. |
| Teardown & credits | `make down` destroyed all 130 resources in ~12.5 minutes and `make verify-clean` printed `clean: nothing billable left`. `aws freetier get-account-plan-state` reported `187.58 USD` remaining (AWS billing updates lag behind usage). Only `infra/bootstrap` remains (state bucket, `snapshot-github-actions` OIDC role, 4 ECR repos + stored images). |

## Interview talking points

- "Why did you use an outbox for posts but direct SNS publishing for follows?" — Both solve different cost-of-loss trade-offs. Losing a post event breaks feeds permanently, so the outbox guarantees delivery. Losing a follow notification is minor (the follow row is safe in Postgres), and bounding the SNS call to 2 seconds with `context.WithoutCancel` keeps the API fast and resilient without building a second outbox.
- "How did you design your DynamoDB keys?" — Starting from the access pattern ("newest 50 notifications for one user"): `user_id` as partition key and `<fixed-width UTC timestamp>#<event_id>` as sort key, queried with `ScanIndexForward=false` and `Limit=50`. Fixed-width microseconds avoid `RFC3339Nano` trailing-zero sorting bugs, and `attribute_not_exists(user_id)` makes SQS redelivery idempotent.

## How to tear down

- Locally, `docker compose stop moto` clears the Moto topic, queues, subscriptions and DynamoDB table.
- On AWS, `make down` destroys the Argo CD apps first (so finalizers and pods stop cleanly), then removes the Pod Identity roles/links, queues, subscriptions, topic, and DynamoDB table (`deletion_protection_enabled = false`). `make verify-clean` checks for leftover `snapshot` topics, queues (polling up to 2 minutes for SQS's 60 s deletion visibility delay), and tables. Only `infra/bootstrap` (S3 state bucket, GitHub OIDC role, all 4 ECR repositories and their stored images) remains between sessions.

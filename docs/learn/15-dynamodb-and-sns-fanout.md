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

## Interview talking points

- "Why did you use an outbox for posts but direct SNS publishing for follows?" — Both solve different cost-of-loss trade-offs. Losing a post event breaks feeds permanently, so the outbox guarantees delivery. Losing a follow notification is minor (the follow row is safe in Postgres), and bounding the SNS call to 2 seconds with `context.WithoutCancel` keeps the API fast and resilient without building a second outbox.

## How to tear down

- Locally, `docker compose stop moto` clears the Moto topic, queues, subscriptions and DynamoDB table.

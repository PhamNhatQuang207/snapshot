# Milestone 2B: Events and Notifications

Date: 2026-12-01
Status: Approved by the owner on 2026-12-01
Parent spec: `2026-10-26-devops-learning-platform-design.md` (still binding; this document adds the detail for Milestone 2B)

Decisions are labelled **Owner** (the owner chose it), **Reviewed** (Claude proposed it, the owner reviewed the proposal and asked for no changes) or **New call** (Claude added it while writing this document; the owner approved it with the document). The main new calls are listed in §11. Facts about existing code or AWS carry no label.

## 1. Intent and the why

Today the browser creates a post and then makes a second call, `POST /api/feed/fanout`, to update followers' feeds. If the tab closes between the two calls, the post exists but never reaches those feeds. The endpoint is also public.

Milestone 2B moves this work to the backend using events, then adds a fourth service, notification-service. Like the rest of the project, it is a **learning vehicle**: the owner wants to understand event-driven AWS well enough to explain it in an interview. Breadth and understanding matter more than depth.

**Success** = the owner can demonstrate and explain:
- why a post and its announcement can get out of step, and how an outbox fixes that
- why the same message can arrive twice or out of order, and why that does no harm here
- how a message reaches a dead-letter queue, and how to move it back after a fix
- how a pod gets narrow AWS permissions without keys
- how SNS delivers one event to several queues
- how DynamoDB keys follow from the question the app asks

## 2. Goals, non-goals, anti-goals

**Goals**
- **First half:** `post.created` travels post-service → outbox → SNS → SQS → feed-service → Redis. The browser's fan-out call and its endpoint are removed.
- **Second half:** `user.followed` travels user-service → SNS → SQS → notification-service → DynamoDB, and appears in a Notifications tab.
- Both consumer queues have a dead-letter queue (DLQ).
- The four services have their own Pod Identity roles with least-privilege permissions.
- An audit queue shows one event reaching two queues.
- Everything except Pod Identity and real IAM and queue policies is tested locally before AWS is used.
- `up → down → up` still works with the same resource names.

**Non-goals**
- Likes, comments and their events; photos; Cognito; HPA; metrics, traces or alerts.
- Unread counts, read/unread state, live updates, pagination, or deleting notifications.
- Adding older posts to a feed after a follow, or removing posts after an unfollow.
- Strict ordering or exactly-once delivery (no FIFO topics or queues).
- A separate DLQ for failed SNS → SQS deliveries. The end-to-end checks test that delivery works. The learning note explains the gap.
- Cleaning up sent outbox rows. The database is wiped every session; the learning note explains what production would do.

**Anti-goals**
- A post that is saved but can never be announced because of a crash or SNS outage (a lost *follow* announcement is accepted; see §4).
- Repeated messages that create duplicate feed entries or duplicate notifications.
- Long-lived AWS keys, or real AWS credentials in the local stack.
- App code crowding out the infrastructure work.
- Anything left behind that bills, or that breaks the next `make up`.

## 3. Constraints

- All rules in `CLAUDE.md` and the parent spec apply: one step at a time, TDD, Free plan, public repo, and asking before pushes, applies and destroys.
- The Free plan ends on **2027-02-17**. There are enough credits for this milestone, so time is tighter than money.
- **No login yet.** Anyone who can reach the site can act as any user and read anyone's notifications. This is acceptable for demo data until Cognito. The learning note must say so.
- **No custom KMS key** (parent rule: keep teardown clean).
- Standard SQS queues can deliver a message more than once and out of order.
- post-service accepts an empty `author_id` and otherwise checks only its length. user-service rejects an ID that is not a UUID. The DLQ demo depends on this, so **do not tighten `author_id` validation in 2B**.
- `GET /api/users` returns only the newest 50 users.
- Pods cannot read the region from instance metadata, so any pod that uses an AWS SDK needs `AWS_REGION` set explicitly.
- Pods receive Pod Identity settings only when they start.

## 4. Approaches

The owner chose between these in conversation.

**Announcing a post**

| Option | Trade-off |
|---|---|
| Publish right after saving | Least code, but a crash or SNS outage can lose the event |
| **Outbox (Owner: chosen)** | One more table and a background loop, but the event survives both. It may be sent twice, so the consumer must handle repeats |

Why: closing this gap is the purpose of 2B.

**Announcing a follow**

| Option | Trade-off |
|---|---|
| **Publish right after saving (Owner: chosen)** | Less code, but the notification can be lost |
| Outbox again | Closes the gap, but needs a copied loop or a shared Go module |

Why: a lost event costs only one notification; the follow and future posts still work. Building a second outbox would add more app code than new learning. Using both approaches also shows how to match reliability to the cost of losing an event.

**Notifications UI**

| Option | Trade-off |
|---|---|
| **Simple list (Owner: chosen)** | Covers the main DynamoDB lessons, but nothing says there is something new |
| List plus unread count | More realistic, but mostly extra app work |

Live pop-ups were ruled out as too much app work for 2B.

**Showing SNS fan-out.** By design, each real event has one consumer, so the services alone would not show one event reaching several queues. Claude proposed an audit queue to show it, and the **Owner chose to keep it**.

## 5. How it fits together

```
                         ┌─ post.created  → feed queue ─────────→ feed-service → Redis
post-service ─ outbox ─┐ │                  └─ 5 failed tries → feed DLQ
                       ├─┤ SNS
user-service ─ direct ─┘ ├─ user.followed → notification queue → notification-service → DynamoDB
                         │                  └─ 5 failed tries → notification DLQ
                         └─ everything    → audit queue (no consumer, 1-hour retention)
```

feed-service still uses gRPC to get followers when it handles an event and to get posts when someone reads a feed. Events announce; gRPC answers questions.

### Event format

- Events are JSON. They carry only IDs and a time (Reviewed). These are the exact shapes (New call):

```json
{"id": "<uuid>", "type": "post.created", "occurred_at": "<UTC time>",
 "data": {"post_id": "<uuid>", "author_id": "<author id>"}}

{"id": "<uuid>", "type": "user.followed", "occurred_at": "<UTC time>",
 "data": {"follower_id": "<uuid>", "followee_id": "<uuid>"}}
```

- `occurred_at` is the `created_at` value of the post or follow row (New call).
- An event's ID and body are created once. Every publish retry sends the same ID and body, or consumers could not recognise a repeat (New call).
- Publishers also set an SNS message attribute, `event_type`. Subscriptions filter on it. **Raw message delivery** is on, so each SQS body is exactly the JSON above (New call).
- **Contract check (New call):** the repo keeps one example JSON file per event. Publisher and consumer tests both use that file, so a mismatch fails a test without needing a shared Go module. A change to an example must trigger CI for every service that uses it.

## 6. First half: feed events

### post-service: outbox
- Saving a post with an author also saves an outbox row **in the same database transaction**. Posts without an author get no row (Reviewed).
- `POST /api/posts` never waits for SNS and keeps its current response.
- Both pods run the background loop. Each skips rows locked by the other, using `FOR UPDATE SKIP LOCKED` (Reviewed).
- A row is marked as sent only after SNS accepts it. A crash between those steps sends the event again, which is expected.
- Publishing has a time limit so a slow SNS call cannot hold row locks indefinitely. One failing row must not permanently block the others. While SNS is down, the loop waits between attempts and keeps trying (New call).
- In normal conditions, a new row is picked up within about one second (New call).

### feed-service: consumer
- It runs inside the existing feed-service pods and uses long polling (Reviewed).
- For each event, it gets the author's followers over gRPC, updates Redis, and **only then** deletes the message (Reviewed). An author with no followers counts as success.
- If any step fails, the message stays in the queue and SQS delivers it again. A malformed event or unexpected type is treated the same way and ends up in the DLQ (New call).
- Work on each message must finish within its visibility timeout. If messages are received in batches, time spent waiting behind other messages counts too (New call).

### Redis feeds
- Each feed becomes a **sorted set**: the member is the post ID and the score is the post's creation time (Reviewed). Adding the same post twice leaves one entry, and a late event lands in the right place.
- Scores use Unix **microseconds**. This matches Postgres precision, and a Redis score can store current values exactly (New call).
- Feeds still keep the newest 100 posts, and reads still return at most 50.
- Sorted sets use a new key prefix. Existing local `feed:<id>` keys are lists, and Redis rejects sorted-set commands on them. Old local feeds are not migrated (New call).

### Removing the old path
- Remove `POST /api/feed/fanout`, its tests, the frontend call and the seed script call.
- The UI shows "Published" without a follower count (Reviewed).
- After posting, the seed script waits, with a time limit, until **all** seeded posts are in Bob's feed. If time runs out, it fails with a clear message (Reviewed; waiting for every post is a New call).

## 7. Second half: notifications

### user-service: publisher
- The database write must report whether the follow is **new**. Only a new follow is announced (Reviewed). Following, unfollowing and following again creates two events, and so two notifications (Reviewed).
- After the follow is saved, user-service publishes with a limit of **2 seconds in total, including retries** (the time limit is Owner; 2 seconds is a New call). If the browser disconnects after the follow is saved, publishing continues (New call).
- If publishing fails, user-service logs the error and event ID, and **the follow still succeeds** with the same `204` response. A crash before publishing can lose the event without a log entry. The owner accepted this risk.

### notification-service
- A new Go service with its own module, Dockerfile, CI workflow, values file and Argo CD app, following the existing services. It runs two pods that read the queue and serve HTTP. It does not use gRPC (Reviewed).
- It handles only `user.followed`; `followee_id` is the recipient. It deletes a message only after DynamoDB has stored the notification, or has confirmed that it is already stored. The failure and visibility-timeout rules from §6 also apply (New call).
- `GET /api/notifications?user_id=...` returns the newest 50 (Reviewed). An empty inbox returns an empty list. A missing `user_id` returns `400`. The response shape is a New call:

```json
{"notifications": [{"id": "<event id>", "type": "user.followed",
                    "actor_id": "<follower id>", "created_at": "<UTC time>"}]}
```

- `/healthz` and `/readyz` do not call DynamoDB. If they did, an AWS outage could make both pods unready, and the check could need more permissions. API requests return a clear server error if DynamoDB fails (New call).

### DynamoDB
- One pay-per-request table in `infra/env`, removed by `make down` (Reviewed). Deletion protection is off (New call).

| Key | Value | Purpose |
|---|---|---|
| Partition key | recipient's user ID | Keeps one person's inbox together |
| Sort key | `<occurred_at>#<event id>` | Sorts by time, with no clashes between events |

- The time in the sort key is **UTC with a fixed number of decimal places**. Go's `RFC3339Nano` format drops trailing zeros, so its text does not always sort in time order (New call).
- A repeated event has the same key. A conditional write makes the duplicate check explicit: "already exists" counts as success (the stable key is Reviewed; the conditional write is a New call).

### Frontend
- A third tab, **Notifications**, loads when opened, when Refresh is pressed, or when the selected user changes while it is open (the selected-user case is a New call). With no user selected, it asks the visitor to choose one (New call).
- It shows "*name* followed you" and how long ago, newest first. Names come from users the UI has already loaded (Reviewed). If the follower is not among them, it shows "Someone followed you" (New call).
- Unfollowing does not remove an old notification (Reviewed).
- The Vite development proxy needs the new route.

### Audit queue
- It is subscribed to **every** event, has no consumer or DLQ, and keeps messages for **one hour** (Owner chose to keep this proposal). Pods have no access to it. The owner inspects it with their own AWS CLI profile (New call).
- The notification queue normally empties quickly, so the demo compares event IDs. The same ID should appear in the audit queue **and** in notification-service's DynamoDB data or logs.
- It is added in the second half, so it will not contain events from before its subscription existed (New call).

## 8. Rules for both halves

### Queues

| Setting | Value | Label |
|---|---|---|
| Failed tries before the DLQ | 5 | Reviewed |
| Wait between tries (visibility timeout) | 30 seconds | Reviewed |
| Consumer queue retention | 4 days | New call |
| DLQ retention | 14 days, longer than its source queue because moving to a standard DLQ does not reset a message's age | New call |
| Queue encryption | SQS-managed, with no KMS key to maintain | New call |

If a dependency such as Redis, user-service or DynamoDB is down, each retry uses one of the five tries. A few minutes of downtime can therefore send **good** messages to the DLQ. They must be moved back after the fix. If a consumer is completely down, it makes no attempts, so messages wait in its queue until they expire.

### Permissions

| Who | Allowed |
|---|---|
| post-service, user-service | Publish to this SNS topic |
| feed-service | Receive and delete messages from the feed queue |
| notification-service | Receive and delete messages from its queue; `PutItem` and `Query` on its table |
| All three subscribed queues (through their queue policies) | Accept messages sent by SNS only from this topic |

Permissions name exact resources, with no `*` resources. Add another queue action only if the chosen client needs it, and explain why in a comment (New call). In Terraform, Argo CD apps depend on the Pod Identity links. The links therefore exist before the pods start, and are removed after the apps during teardown (creation order is Reviewed; teardown order is a New call).

### Startup order
SNS accepting an event does not mean that a queue received it. If the topic exists but the queue's subscription does not, SNS can accept the event and deliver it nowhere. The outbox would still mark it as sent. Publishers must therefore start **after** the queues, queue policies and subscriptions their events need are ready (New call):
- **On AWS:** Argo CD apps depend on these resources as well as the Pod Identity links. The messaging resources do not depend on EKS, so Terraform can create them early. This matters because AWS says changes to SNS filters can take up to 15 minutes to take full effect.
- **Locally:** publishers wait for the Moto setup to finish. After a Moto restart, stop the publishers, run the setup again, and then start them.

### Background loops and configuration
- **Errors:** a temporary AWS error must not stop a loop or the HTTP server. The loop logs it, waits and retries. If a loop stops unexpectedly, the process exits so Kubernetes can restart it (New call).
- **Health checks:** SNS and SQS are not part of liveness or readiness, so an SNS or SQS outage does not take the API offline (New call).
- **Shutdown:** on SIGTERM, loops stop taking new work. Current work must finish or be safe to retry within the existing 20-second app shutdown limit. Long polls must be cancelled promptly. Dependencies close only after the loops and servers that use them have stopped (New call).
- **Logs:** publishing, handling and failure logs include the event ID and type, so one event can be followed across services (New call).
- **Settings:** a missing topic, queue, table or region setting stops the service at startup with a clear error. Terraform passes the resource values through Argo CD, as it already does for target group ARNs. They are not secrets (New call).

### Local stack
- **Moto**, an account-free AWS simulator, stands in for SNS, SQS and DynamoDB (Reviewed). Its image version is pinned. Setup can be run repeatedly and recreates any resources lost when Moto restarts (New call).
- Local services use dummy credentials and an explicit local endpoint. Docker Compose does not pass through the host's AWS credentials or profile. On AWS, the endpoint override is unset (New call).
- **The plan's first task is a Moto check, before any product code** (Reviewed). Using Go and the AWS SDK for Go v2, it must prove:
  1. filtered SNS → SQS delivery, including the `event_type` attribute and raw delivery
  2. long polling, and redelivery of a message that was not deleted
  3. a move to the DLQ after five failed tries
  4. a DynamoDB conditional write, and a query that returns newest first
- If any check fails, **stop and ask the owner**. LocalStack is the fallback, but it needs an account and token. The token must never be committed.
- Moto cannot prove that real IAM, queue policies or Pod Identity are correct. The AWS sessions test those.

### AWS and scripts
- **Bootstrap:** add the `notification-service` ECR repository. Apply this change, with approval, **before** pushing code that makes CI publish the image. CI's push permission is built from the repository list, so it includes the new repository automatically.
- **Routing:** add a load balancer target group and rule for `/api/notifications`.
- **`make up`:** wait for notification-service and its API. The seed script also waits, with a time limit, for Alice's notification that Bob followed her. If time runs out, it fails with a clear message (Reviewed; the API wait, time limit and failure message are New calls).
- **`verify-clean`:** also check for leftover topics, queues and tables with the `snapshot` prefix. A deleted SQS queue can stay visible, and its name unavailable, for up to 60 seconds. The check must allow for that delay without hiding a real leftover (Reviewed; handling the delay is a New call).

## 9. Delivery and proof

### Order
1. Check Moto.
2. Build the first half, test it locally, then run **AWS session 1**.
3. Build the second half, test it locally, then run **AWS session 2**.

Before each AWS session:
1. Check current prices, tell the owner the expected cost, and get approval.
2. For session 2, apply the bootstrap change with approval.
3. Push with approval. Wait for CI to pass **and** commit the new image tags. Otherwise, Argo CD may start an old image with the new configuration.
4. Run `make up` only after the owner has approved the apply.

Each session ends with `make down` and a clean `make verify-clean`. Ask the owner before destroying anything.

### What must be shown

| Where | Proof |
|---|---|
| **First half: automated tests** | The post and outbox row are saved together or not at all. Two loops skip each other's locked rows. An SNS failure leaves the row unsent, and it is sent later. Repeated and out-of-order events leave the feed correct. A failed Redis update does not delete the message. |
| **First half: local stack** | A post reaches a follower's feed without a browser fan-out call, and the old endpoint is gone. With Moto stopped, posting still works. Then stop post-service, restart Moto, run the setup again, and start post-service. The waiting event reaches the feed, which also shows that the outbox survives a service restart. With feed-service stopped, a message waits; after feed-service restarts, the message reaches the feed. A post from `not-a-real-id` reaches the feed DLQ. |
| **AWS session 1** | The flow works through CloudFront. Publishing and consuming work through Pod Identity without AWS keys. The bad-author demo and outage exercise below work. |
| **Second half: automated tests** | Only new follows publish an event. A failed publish still returns `204`. A repeated event creates one notification. A failed DynamoDB write does not delete the message. The inbox is in the right order, including when times have trailing zeros. |
| **Second half: local stack** | Following someone creates a notification that appears after opening the tab or pressing Refresh. Following them again without unfollowing first does not create another. Frontend tests cover the list, the empty state, no selected user, errors and "Someone followed you". A malformed message sent straight to the notification queue reaches its DLQ. |
| **AWS session 2** | The notification flow works through CloudFront and Pod Identity. The same follow event ID appears in the audit queue and in notification-service's data or logs. The first-half flow still works. |
| **Permissions (both sessions)** | Review every role in that session's Terraform plan against §8. Confirm in AWS that each role has only its intended policies. |

CI must pass for every changed service, the frontend and Terraform.

### Outage exercise (AWS session 1, New call)
Argo CD's self-heal would undo a manual `kubectl scale`, so this exercise makes the change through Git. The users API will be unavailable while user-service is stopped. **Ask before each push.**

1. Commit `replicas: 0` for user-service, push it, and wait until its pods are gone.
2. Create a post with a **valid** author who has a follower. Wait for its message to reach the feed DLQ.
3. Revert the commit, push it, and wait until user-service is ready.
4. With the owner's CLI profile, start an SQS redrive to move messages back to the feed queue. Confirm that the post reaches the follower's feed.

The bad-author message has no fix in 2B. If it is in the DLQ during the redrive, it will fail again and return there. Either run this exercise first, or use the bad message to show that **a redrive helps only after the cause is fixed**.

### Learning notes and cleanup
- Write these notes using the five standard headings (topics Reviewed; timing is a New call):
  - **First half:** events, outbox and DLQs; then Pod Identity
  - **Second half:** DynamoDB and SNS fan-out
- Update the README's status and AWS flow. In `CLAUDE.md`, update the design spec, current plan and service layout, and remove the missing progress file link. Track progress with the plan's checkboxes.
- After 2B, agree on the order of the remaining milestones. The Milestone 1 roadmap does Cognito before photos and includes HPA. This document does not change that roadmap.

## 10. Left to the builder

- Go package layout, internal interfaces, and the exact outbox columns and index, following the repo's conventions.
- Batch sizes, concurrency, retry delays and other time limits, within the rules above.
- Terraform file layout and resource names, using the `snapshot` prefix.
- How the local setup script runs, local ports, and where the event examples live.
- SNS topic encryption, if it works with this design without a custom KMS key.
- Frontend component structure and styling that fit the current UI.
- Learning note filenames and how to split the plan into small tasks.

## 11. Main new calls

These choices were first proposed in this document and approved with it. Smaller ones are labelled where they appear.

1. **Event contract:** the JSON shapes, the `event_type` attribute, raw delivery, and example files shared by publisher and consumer tests.
2. **Follow time limit:** publishing can add at most 2 seconds to a follow request.
3. **Health checks:** SNS, SQS and DynamoDB outages do not make pods unhealthy. Background loops keep retrying, and the process exits if a loop stops unexpectedly.
4. **Message retention:** 4 days in consumer queues and 14 days in DLQs.
5. **Unknown follower:** show "Someone followed you" if the UI has not loaded that user.
6. **Outage exercise:** stop and restore user-service through two approved Git pushes.
7. **Startup order:** publishers start only after the queues, policies and subscriptions their events need are ready; otherwise, an event can be marked as sent without reaching a queue.
8. **Data details:** microsecond scores and a new key prefix in Redis; fixed-width times and conditional writes in DynamoDB.

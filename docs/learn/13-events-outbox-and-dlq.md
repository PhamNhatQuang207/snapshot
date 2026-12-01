# 13 · Events, the Outbox and Dead-Letter Queues

## What it is

- **SNS topic:** a loudspeaker. A service announces an event once, and SNS copies it to every subscribed queue whose filter matches.
- **SQS queue:** an inbox. Messages wait there until a consumer handles **and deletes** them.
- **Visibility timeout:** when a consumer receives a message, SQS hides it for a while. If the consumer doesn't delete it in time, it becomes visible again. This is how retries work.
- **Dead-letter queue (DLQ):** where a message goes after too many failed tries, so it can be inspected without being retried forever.
- **Transactional outbox:** saves a "to announce" note in the **same database transaction** as the post. A background loop sends the note later. It's like an out-tray with a courier who keeps trying.
- **Moto:** an AWS simulator that runs on your machine. We use it for SNS, SQS and DynamoDB, with no AWS account and at no cost.

## Why big tech uses it

- The service making an announcement doesn't need to know who is listening, or whether they are running right now.
- A database and SNS can't share one transaction, so saving to one and then calling the other always leaves a gap. This is called the **dual-write problem**. The outbox fixes it by saving the post and its event together.
- Testing against a simulator is fast and free, and it can't touch real data. Teams still test on real AWS, because a simulator can't prove everything.

## How it's wired here

- `docker-compose.yml` runs Moto 5.2.6 on port 5000. It keeps everything **in memory**, so a restart clears its topics, queues and tables.
- `local/moto-check` uses the real AWS SDK for Go to check the behaviour this design depends on. It uses dummy credentials and a fixed local endpoint, so it can't reach a real AWS account. Rerun it whenever the Moto version changes:

  ```bash
  docker compose up -d --wait moto
  cd local/moto-check && MOTO_ENDPOINT=http://localhost:5000 go test -count=1 -v ./...
  ```

- `local/aws-setup.sh` creates the `snapshot-events` topic, the `snapshot-feed` queue, its DLQ and the subscription (and later in the milestone adds `snapshot-notification`, `snapshot-notification-dlq`, `snapshot-audit`, and the `snapshot-notifications` DynamoDB table, covered in note 15). Compose runs it as a one-shot `aws-setup` container. It is safe to rerun, and refuses to run against anything except Moto.
- **Order matters.** SNS accepts an event even when no queue is subscribed, and that event is then lost. Services that publish wait for `aws-setup` to finish locally (and in Terraform, `argocd_apps` depends on the queues, queue policies, and subscriptions). After a Moto restart, stop the publishers, run `docker compose run --rm aws-setup`, then start them again.
- **SNS → SQS delivery vs. consumer DLQs.** Our DLQs (`snapshot-feed-dlq`, `snapshot-notification-dlq`) only catch failures *after* a message has already landed in SQS and a consumer fails 5 times. If SNS itself cannot deliver to a queue (for example due to a misconfigured queue policy or a deleted queue), SNS retries briefly and then drops the message unless that **SNS subscription** has its own subscription DLQ (`redrive_policy`). We skip subscription DLQs in 2B and prove SNS → SQS delivery end-to-end on AWS instead.

- **Saving (`posts.Create`):** one transaction inserts the post and a row in `posts.outbox`. If either insert fails, neither is saved. Posts without an author get no row.
- **Sending (`posts.SendNext`):** locks one due row with `FOR UPDATE SKIP LOCKED`, publishes it, then marks it as sent. A second pod **skips** the locked row and takes the next one. If publishing fails, the row moves back 5 seconds so the others can still go.
- **Background loop (`posts.Relay`):** sends waiting events one after another. When the outbox is empty or a send fails, it waits a second and tries again. SNS or database errors never stop the loop, so the API stays up during an SNS outage.
- **Publishing (`posts.NewSNSPublisher`):** sends the saved JSON unchanged, plus an `event_type` **message attribute**. SNS filters on that attribute by default, not on the JSON body.
- **Starting and stopping:** an `errgroup` runs the loop alongside the HTTP and gRPC servers. If one fails, the others stop and the process exits, so Kubernetes restarts it. The database pool closes only after they have all stopped.
- **Local or AWS:** the code is the same. Locally, `AWS_ENDPOINT_URL` points the SDK to Moto. On AWS it isn't set, so the SDK uses the real service.
- **Following one event:** logs include `event_id` and `event_type`. In the local test, the event was published about a second after the post was created, and its log ID matched the message in the queue.
- **Same event on every retry:** the event's ID and JSON are saved once as text. A crash after publishing but before the commit sends it again, and the matching ID lets a consumer recognise the repeat.
- **Shutdown:** a send that has already started can finish, for up to 10 seconds (5 for the publish itself).
- **Contract check:** post-service builds its event in a test and compares it with `events/post-created.json`. feed-service's tests use the same file. Changing it triggers CI.
- **Reading the queue (`consumer.Consumer`):** runs inside each feed-service pod. Long polling waits up to 20 seconds for a message, so there are fewer empty responses to pay for. A message is deleted **only after** it has been handled.
- **One message at a time:** SQS starts a message's visibility timeout when it's received. In a batch, that time could run out while a message waited behind the others, so another pod might handle it too. Handling takes at most 10 seconds and deleting at most 5, well under the 30-second timeout.
- **Time limits work only if the libraries obey them.** By default, go-redis ignores the context's deadline while reading and writing. An independent review found that slow Redis replies could stretch handling to about 21 seconds. Our own test gave an unresponsive Redis call a 0.2-second limit, but it took 5 seconds to stop. `ContextTimeoutEnabled: true` fixes this, and that test now checks it.
- **Consumer shutdown:** SIGTERM ends a long poll immediately, but a message that is already being handled is finished and deleted. If a pod is killed before that, SQS delivers the message again.
- **Handling an event (`feed.NewEventHandler`):** checks the event, gets the author's followers over gRPC, then updates their Redis feeds. A malformed or unexpected event returns an error instead of being ignored, so it ends up in the DLQ where we can see it.
- **Repeats and late events:** each feed is a sorted set (note 11), so a repeated event changes nothing and a late one goes in its proper place. Operations that are safe to repeat are called **idempotent**.
- **Cleanup:** nothing deletes sent rows because `make down` wipes the database. Production would delete them regularly in small batches, or use partitions and drop old ones.

Run the outbox tests in a separate database, because they empty the posts tables:

```bash
docker compose up -d --wait postgres
docker compose exec -T postgres psql -U app -d snapshot -c 'CREATE DATABASE snapshot_test'   # once
cd services/post-service && \
  POSTS_TEST_DATABASE_URL='postgres://app:local@localhost:5433/snapshot_test?sslmode=disable' \
  go test -count=1 -v ./internal/posts/
```

| Queue setting | Value | Why |
|---|---|---|
| Visibility timeout | 30 seconds | Enough time to handle one message, but short enough to retry soon |
| Tries before the DLQ | 5 | Handles brief failures without retrying a bad message forever |
| Retention | 4 days (DLQ: 14 days) | Moving a message to a standard DLQ doesn't reset its age, so the DLQ must keep messages for longer |

| Proven with Moto (2026-12-01, 4 of 4 passed) | Needs real AWS |
|---|---|
| SNS filters by `event_type`, and raw delivery keeps the JSON unchanged | IAM permissions and Pod Identity |
| Long polling waits for messages, and undeleted messages come back | Queue policies that control who can send |
| After 5 failed tries, a message moves to the DLQ | Real timing, such as how quickly SNS filter changes take effect |
| DynamoDB rejects a duplicate conditional write and can return newest first | AWS limits, outages and costs |

### First-half results on the local stack (2026-12-01)

| Test | Result |
|---|---|
| Post from a real browser | One `POST /api/posts` request and no fan-out request. The page showed "Published", and the post reached Bob's feed. |
| Seed script | All 5 posts reached Bob's feed in about 2 seconds |
| Old `POST /api/feed/fanout` endpoint | `404` |
| SNS down, then post-service restarted | Posting still returned `201`, both services stayed ready, and the outbox kept 1 unsent row. Once Moto was back and set up again, the post reached the feed and no unsent rows were left. |
| feed-service down | The message waited in the queue. After feed-service restarted, the post reached the feed in about 2 seconds. |
| Post from `not-a-real-id` | Failed exactly 5 times in just under 3 minutes, then moved to the DLQ |

**A stopped consumer can still receive a message.** Our first test posted right after feed-service stopped, and the message was **in flight** instead of visible. Our best explanation is that Moto kept the old long poll open for up to 20 seconds, so it received the message and hid it for 30 seconds. When we waited 25 seconds before posting, the message stayed visible, which fits that explanation. The first post still reached the feed once its timeout ended. A lost connection or crash can also leave a message received but not handled, using up one of its 5 tries.

**The bad-author test also found a bug.** user-service returned an internal error instead of saying the ID was invalid. Postgres reports this error while rows are being read (`rows.Err()`), but the code only checked for it when the query started. The fake database in the tests hid the problem, so the new test uses real Postgres.

### First-half results on AWS (session 1, 2026-12-01)

| Test | Result |
|---|---|
| Seed script | All 5 posts reached Bob's feed through real SNS and SQS |
| Post from a real browser through CloudFront | No fan-out request, and the post reached Bob's feed. feed-service logged the event as handled **37 ms** after post-service logged it as published, with the same `event_id`. |
| user-service stopped through Git | The users API returned `503`, but creating and viewing posts still worked. A **good** message failed 5 times, exactly 30 seconds apart, then moved to the DLQ. |
| user-service restored, then the message moved back | Restoring user-service didn't deliver the message. Moving it back did: the post was in Bob's feed once, in the right place by time. |
| Post from `not-a-real-id` | Failed 5 times with `invalid user_id`, then moved to the DLQ. Moving it back wouldn't help, because the ID would still be invalid. |

**We stopped user-service through Git because Argo CD undoes manual changes.** With self-heal on, it would reverse a `kubectl scale` to match Git. We pushed `replicas: 0`, then reverted that commit.

**A pod can be ready before other services have reconnected.** After we moved the message back, it failed three more times and worked on the fourth of its five tries. feed-service took more than 75 seconds to reach user-service again, even though both pods were ready and the users API was working.

- **What we saw:** each failed call returned `Unavailable: no children to pick from`, which means gRPC had no addresses to use.
- **Likely cause (from grpc-go v1.85.0's code, not confirmed by the logs):** a headless Service with no ready pods has no addresses. After each failed update, gRPC's DNS resolver waits longer before trying again: about 1 second at first, then up to about 2 minutes. During the outage of about 9 minutes, those waits had time to grow. Each feed-service pod has its own timer, and CoreDNS can also cache answers for up to 30 seconds.
- **What to do:** before moving messages back, check that **each consumer can reach the service that failed**. Ready pods alone don't prove that. Moving messages back too soon can use up their tries again. In a normal rolling update this is much less likely, because some pods stay ready.

To move messages from the DLQ back to the main queue:

```bash
aws sqs start-message-move-task --source-arn <dlq-arn> --destination-arn <queue-arn>
aws sqs list-message-move-tasks --source-arn <dlq-arn>   # wait for COMPLETED, then check the app too
```

`COMPLETED` means only that the messages were moved. It doesn't mean they were handled.

## Interview talking points

- "How do you test AWS code locally?" — First, I check that the simulator supports the exact behaviour we rely on, using the same SDK as the services. I test the application flow against it, then test IAM and networking on real AWS.
- "What happens if a consumer crashes while handling a message?" — It hasn't deleted the message, so SQS makes it visible again after the visibility timeout. The same message can arrive twice, so handling it again must be safe.

- "How do you save data and publish an event reliably?" — I save both the data and the event to the database in one transaction, then a separate loop publishes the event. It can be sent more than once, but a crash or SNS outage can't lose it before SNS accepts it. Consumers handle repeats.
- "How do several pods share the outbox?" — They use `FOR UPDATE SKIP LOCKED`. Each pod locks a different row instead of waiting for the others.

- "SQS can deliver a message twice. How do you handle that?" — I make the work idempotent, so doing it again has the same result. Here, adding the same post ID to a sorted set changes nothing, so feeds don't need a separate list of handled messages.

- "You set a timeout, but a call still hangs. Why?" — The library might ignore the context's deadline, or use its own timeouts and retries. I test it against a server that never replies. A fake dependency can't show this, because it doesn't use the real library.
- "How do you choose a visibility timeout?" — It has to be longer than the slowest normal handling time, including any wait in a batch. If it's too short, two workers handle the same message. If it's too long, retries after a crash are slow.

- "When is a message in a DLQ safe to retry?" — Only after fixing what made it fail. If a service was down, moving the message back works once the service recovers. If the message itself is bad, it will fail again.

- "Tell me about an incident you learned from." — In a practice outage, I stopped a service. A good message failed five times in two minutes and went to the DLQ. After restoring the service, I moved the message back, but it failed three more times and almost used up its tries again. The pods were ready, but the consumer hadn't reconnected. gRPC's DNS retry delay was the likely cause. Now I check that consumers can reach the service before moving messages back, not just that its pods are ready.

## How to tear down

- `docker compose stop moto` stops Moto and clears its data. It creates nothing on AWS.

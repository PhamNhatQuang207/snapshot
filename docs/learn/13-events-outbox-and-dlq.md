# 13 · Events, the Outbox and Dead-Letter Queues

## What it is

- **SNS topic:** a loudspeaker. A service announces an event once, and SNS copies it to every subscribed queue whose filter matches.
- **SQS queue:** an inbox. Messages wait there until a consumer handles **and deletes** them.
- **Visibility timeout:** when a consumer receives a message, SQS hides it for a while. If the consumer doesn't delete it in time, it becomes visible again. This is how retries work.
- **Dead-letter queue (DLQ):** where a message goes after too many failed tries, so it can be inspected without being retried forever.
- **Moto:** an AWS simulator that runs on your machine. We use it for SNS, SQS and DynamoDB, with no AWS account and at no cost.

## Why big tech uses it

- The service making an announcement doesn't need to know who is listening, or whether they are running right now.
- Testing against a simulator is fast and free, and it can't touch real data. Teams still test on real AWS, because a simulator can't prove everything.

## How it's wired here

- `docker-compose.yml` runs Moto 5.2.6 on port 5000. It keeps everything **in memory**, so a restart clears its topics, queues and tables.
- `local/moto-check` uses the real AWS SDK for Go to check the behaviour this design depends on. It uses dummy credentials and a fixed local endpoint, so it can't reach a real AWS account. Rerun it whenever the Moto version changes:

  ```bash
  docker compose up -d --wait moto
  cd local/moto-check && MOTO_ENDPOINT=http://localhost:5000 go test -count=1 -v ./...
  ```

- `local/aws-setup.sh` creates the `snapshot-events` topic, the `snapshot-feed` queue, its DLQ and the subscription. Compose runs it as a one-shot `aws-setup` container. It is safe to rerun, and refuses to run against anything except Moto.
- **Order matters.** SNS accepts an event even when no queue is subscribed, and that event is then lost. Services that publish wait for `aws-setup` to finish. After a Moto restart, stop the publishers, run `docker compose run --rm aws-setup`, then start them again.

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

## Interview talking points

- "How do you test AWS code locally?" — First, I check that the simulator supports the exact behaviour we rely on, using the same SDK as the services. I test the application flow against it, then test IAM and networking on real AWS.
- "What happens if a consumer crashes while handling a message?" — It hasn't deleted the message, so SQS makes it visible again after the visibility timeout. The same message can arrive twice, so handling it again must be safe.

## How to tear down

- `docker compose stop moto` stops Moto and clears its data. It creates nothing on AWS.

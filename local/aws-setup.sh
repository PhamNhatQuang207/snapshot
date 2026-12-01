#!/usr/bin/env bash
# Create Snapshot's local messaging resources in Moto. Safe to rerun, e.g. after Moto restarts.
# Runs inside the aws-setup Compose service, which supplies the local endpoint and dummy credentials.
set -euo pipefail

# Refuse to run anywhere but against Moto, so this can never create resources in a real account.
if [ "${AWS_ENDPOINT_URL:-}" != "http://moto:5000" ]; then
  echo "AWS_ENDPOINT_URL must be http://moto:5000; run this with: docker compose run --rm aws-setup" >&2
  exit 1
fi

queue_arn() { # queue_arn <queue url>
  aws sqs get-queue-attributes --queue-url "$1" --attribute-names QueueArn \
    --query 'Attributes.QueueArn' --output text
}

consumer_queue() { # consumer_queue <name>: creates <name>-dlq and <name>, prints the queue's ARN
  local name="$1" dlq_url dlq_arn url
  dlq_url="$(aws sqs create-queue --queue-name "$name-dlq" \
    --attributes MessageRetentionPeriod=1209600 --query QueueUrl --output text)"
  dlq_arn="$(queue_arn "$dlq_url")"
  # RedrivePolicy is JSON inside JSON, so its quotes are escaped.
  url="$(aws sqs create-queue --queue-name "$name" --attributes "{
    \"VisibilityTimeout\": \"30\",
    \"MessageRetentionPeriod\": \"345600\",
    \"RedrivePolicy\": \"{\\\"deadLetterTargetArn\\\":\\\"$dlq_arn\\\",\\\"maxReceiveCount\\\":\\\"5\\\"}\"
  }" --query QueueUrl --output text)"
  queue_arn "$url"
}

subscribe() { # subscribe <queue arn> <attributes json>
  aws sns subscribe --topic-arn "$topic_arn" --protocol sqs --notification-endpoint "$1" \
    --attributes "$2" >/dev/null
}

feed_arn="$(consumer_queue snapshot-feed)"

topic_arn="$(aws sns create-topic --name snapshot-events --query TopicArn --output text)"
subscribe "$feed_arn" \
  '{"RawMessageDelivery":"true","FilterPolicy":"{\"event_type\":[\"post.created\"]}"}'

echo "local AWS ready"

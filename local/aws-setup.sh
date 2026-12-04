#!/usr/bin/env bash
# Create Snapshot's local messaging and DynamoDB resources in Moto. Safe to rerun, e.g. after Moto restarts.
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
notif_arn="$(consumer_queue snapshot-notification)"
audit_url="$(aws sqs create-queue --queue-name snapshot-audit \
  --attributes MessageRetentionPeriod=3600 --query QueueUrl --output text)"
audit_arn="$(queue_arn "$audit_url")"

topic_arn="$(aws sns create-topic --name snapshot-events --query TopicArn --output text)"
subscribe "$feed_arn" \
  '{"RawMessageDelivery":"true","FilterPolicy":"{\"event_type\":[\"post.created\"]}"}'
subscribe "$notif_arn" \
  '{"RawMessageDelivery":"true","FilterPolicy":"{\"event_type\":[\"user.followed\",\"post.created\"]}"}'
subscribe "$audit_arn" '{"RawMessageDelivery":"true"}'

if ! aws dynamodb describe-table --table-name snapshot-notifications >/dev/null 2>&1; then
  aws dynamodb create-table \
    --table-name snapshot-notifications \
    --billing-mode PAY_PER_REQUEST \
    --attribute-definitions \
      AttributeName=user_id,AttributeType=S \
      AttributeName=sk,AttributeType=S \
    --key-schema \
      AttributeName=user_id,KeyType=HASH \
      AttributeName=sk,KeyType=RANGE \
    >/dev/null
fi
aws dynamodb wait table-exists --table-name snapshot-notifications

if ! aws s3api head-bucket --bucket snapshot-media >/dev/null 2>&1; then
  aws s3api create-bucket --bucket snapshot-media \
    --create-bucket-configuration LocationConstraint=ap-southeast-1 >/dev/null
fi
# Locally Vite's /media proxy stands in for CloudFront OAC, so allow Moto to serve GET /media/*
# directly (on AWS, infra/env/media.tf keeps public access blocked and allows only CloudFront OAC).
aws s3api delete-public-access-block --bucket snapshot-media >/dev/null 2>&1 || true
aws s3api put-bucket-policy --bucket snapshot-media --policy '{
  "Version": "2012-10-17",
  "Statement": [{
    "Effect": "Allow",
    "Principal": "*",
    "Action": "s3:GetObject",
    "Resource": "arn:aws:s3:::snapshot-media/media/*"
  }]
}'
aws s3api put-bucket-cors --bucket snapshot-media --cors-configuration '{
  "CORSRules": [{
    "AllowedOrigins": ["http://localhost:5173"],
    "AllowedMethods": ["GET", "HEAD", "PUT"],
    "AllowedHeaders": ["*"],
    "ExposeHeaders": ["ETag"],
    "MaxAgeSeconds": 3600
  }]
}'

thumb_arn="$(consumer_queue snapshot-thumbnails)"
aws s3api put-bucket-notification-configuration --bucket snapshot-media --notification-configuration "{
  \"QueueConfigurations\": [{
    \"QueueArn\": \"$thumb_arn\",
    \"Events\": [\"s3:ObjectCreated:*\"],
    \"Filter\": {\"Key\": {\"FilterRules\": [{\"Name\": \"prefix\", \"Value\": \"media/uploads/\"}]}}
  }]
}"

echo "local AWS ready"

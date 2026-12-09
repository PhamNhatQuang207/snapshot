#!/usr/bin/env bash
# Demo 3: Inject one intentionally malformed JSON payload directly into snapshot-feed, wait for
# feed-service to fail maxReceiveCount=5 attempts, confirm the message arrived in snapshot-feed-dlq,
# and delete it so the DLQ returns cleanly to 0.
# Usage: scripts/demos/demo-poison-dlq.sh
set -euo pipefail
source "$(dirname "$0")/lib.sh"

demo_resolve_sqs_urls

max_attempts="${MAX_ATTEMPTS:-24}"
poll_interval="${POLL_INTERVAL:-5}"
marker="poison-demo-$(date +%s)-$$"
# Deliberately truncated JSON (invalid syntax + missing required fields) so consumer fails deterministically.
payload="{\"poison\":true,\"marker\":\"$marker\""

echo "Sending poison message ($marker) to $FEED_QUEUE_URL..."
demo_sqs_aws sqs send-message --queue-url "$FEED_QUEUE_URL" --message-body "$payload" >/dev/null

echo "Waiting up to ${max_attempts} polls for 5 delivery attempts -> DLQ ($FEED_DLQ_URL)..."
found_receipt=""

for _ in $(seq 1 "$max_attempts"); do
  resp="$(demo_sqs_aws sqs receive-message \
    --queue-url "$FEED_DLQ_URL" \
    --max-number-of-messages 10 \
    --wait-time-seconds 5)"
  found_receipt="$(jq -r --arg m "$marker" '.Messages[]? | select(.Body | contains($m)) | .ReceiptHandle' <<<"$resp" | head -n1)"
  if [ -n "$found_receipt" ]; then
    echo "Poison message ($marker) arrived in DLQ."
    break
  fi
  sleep "$poll_interval"
done

if [ -z "$found_receipt" ]; then
  echo "Timed out after ${max_attempts} polls waiting for $marker in $FEED_DLQ_URL" >&2
  exit 1
fi

demo_sqs_aws sqs delete-message --queue-url "$FEED_DLQ_URL" --receipt-handle "$found_receipt"
remaining="$(demo_sqs_aws sqs get-queue-attributes \
  --queue-url "$FEED_DLQ_URL" \
  --attribute-names ApproximateNumberOfMessages \
  --query 'Attributes.ApproximateNumberOfMessages' --output text)"
echo "Poison message deleted from DLQ cleanly (ApproximateNumberOfMessages=$remaining)."

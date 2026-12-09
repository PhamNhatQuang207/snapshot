#!/usr/bin/env bash
# Tests demo-poison-dlq.sh with fake `aws` and `sleep` binaries so it never hits AWS or waits.
# Usage: bash scripts/demos/demo-poison-dlq_test.sh
set -euo pipefail
cd "$(dirname "$0")/../.."

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
mkdir "$tmp/bin"

cat > "$tmp/bin/aws" <<'FAKE'
#!/usr/bin/env bash
set -euo pipefail
printf '%s\n' "$*" >> "$STATE.calls"

while [[ "${1:-}" == --* ]]; do
  case "$1" in
    --endpoint-url|--region)
      shift 2
      ;;
    *)
      break
      ;;
  esac
done

case "$1 $2" in
  "sqs send-message")
    body=""
    while [ $# -gt 0 ]; do
      if [ "$1" = "--message-body" ]; then
        body="$2"
        break
      fi
      shift
    done
    printf '%s' "$body" > "$STATE.sent"
    echo '{"MessageId":"fake-msg-1"}'
    ;;
  "sqs receive-message")
    polls=$(($(cat "$STATE.polls" 2>/dev/null || echo 0) + 1))
    echo "$polls" > "$STATE.polls"
    if [ "${DLQ_NEVER_ARRIVES:-0}" = "1" ] || [ "$polls" -lt "${ARRIVE_ON_POLL:-3}" ]; then
      echo '{}'
    else
      sent="$(cat "$STATE.sent")"
      jq -n --arg body "$sent" '{Messages: [{MessageId: "dlq-1", ReceiptHandle: "rh-poison-123", Body: $body}]}'
    fi
    ;;
  "sqs delete-message")
    printf '%s\n' "$*" > "$STATE.deleted"
    ;;
  "sqs get-queue-attributes")
    if [ -f "$STATE.deleted" ]; then
      echo '0'
    else
      echo '1'
    fi
    ;;
  *)
    echo "unexpected aws call: $*" >&2
    exit 1
    ;;
esac
FAKE

cat > "$tmp/bin/sleep" <<'FAKE'
#!/usr/bin/env bash
echo "$1" >> "$STATE.sleeps"
FAKE
chmod +x "$tmp/bin/aws" "$tmp/bin/sleep"

reset_state() {
  rm -f "$tmp/state.calls" "$tmp/state.polls" "$tmp/state.sent" "$tmp/state.deleted" "$tmp/state.sleeps"
}

# 1) Happy path: poison message sent, arrives in DLQ on poll 3, deleted cleanly.
reset_state
out="$(env PATH="$tmp/bin:$PATH" STATE="$tmp/state" \
  FEED_QUEUE_URL="https://sqs.test/1/snapshot-feed" \
  FEED_DLQ_URL="https://sqs.test/1/snapshot-feed-dlq" \
  ARRIVE_ON_POLL=3 POLL_INTERVAL=1 MAX_ATTEMPTS=10 \
  scripts/demos/demo-poison-dlq.sh 2>&1)"

if [[ "$out" != *"arrived in DLQ"* ]] || [[ "$out" != *"deleted"* ]]; then
  echo "FAIL happy path output unexpected: $out" >&2
  exit 1
fi
if ! grep -q "rh-poison-123" "$tmp/state.deleted"; then
  echo "FAIL happy path did not delete exact ReceiptHandle" >&2
  exit 1
fi
# Payload must be invalid JSON (so feed-service cannot unmarshal it).
if jq -e . "$tmp/state.sent" >/dev/null 2>&1; then
  echo "FAIL sent payload must be invalid JSON, got: $(cat "$tmp/state.sent")" >&2
  exit 1
fi
echo "ok   poison message lands in DLQ and is cleaned up"

# 2) Timeout path: exits non-zero if message never arrives in DLQ.
reset_state
code=0
out_fail="$(env PATH="$tmp/bin:$PATH" STATE="$tmp/state" \
  FEED_QUEUE_URL="https://sqs.test/1/snapshot-feed" \
  FEED_DLQ_URL="https://sqs.test/1/snapshot-feed-dlq" \
  DLQ_NEVER_ARRIVES=1 POLL_INTERVAL=1 MAX_ATTEMPTS=2 \
  scripts/demos/demo-poison-dlq.sh 2>&1)" || code=$?
if [ "$code" -eq 0 ]; then
  echo "FAIL timeout path should exit non-zero" >&2
  exit 1
fi
echo "ok   timeout fails cleanly when DLQ message does not arrive"

# 3) Moto endpoint forwarding.
reset_state
env PATH="$tmp/bin:$PATH" STATE="$tmp/state" \
  MOTO_ENDPOINT="http://localhost:5000" \
  FEED_QUEUE_URL="http://localhost:5000/000000000000/snapshot-feed" \
  FEED_DLQ_URL="http://localhost:5000/000000000000/snapshot-feed-dlq" \
  ARRIVE_ON_POLL=1 POLL_INTERVAL=1 MAX_ATTEMPTS=5 \
  scripts/demos/demo-poison-dlq.sh >/dev/null
if ! grep -q -- "--endpoint-url http://localhost:5000" "$tmp/state.calls"; then
  echo "FAIL MOTO_ENDPOINT was not forwarded to aws --endpoint-url" >&2
  exit 1
fi
echo "ok   MOTO_ENDPOINT sets --endpoint-url"

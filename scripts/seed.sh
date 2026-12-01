#!/usr/bin/env bash
# Create demo users, a follow and posts, then wait for the posts to reach the follower's feed
# through SNS and SQS (data is wiped on every `make down`).
# Usage: scripts/seed.sh https://dxxxx.cloudfront.net
set -euo pipefail

base="${1:?usage: $0 <base_url>}"

alice_id="$(curl -fsS -X POST "$base/api/users" \
  -H 'content-type: application/json' \
  -d '{"username":"alice","display_name":"Alice"}' | jq -er '.id')"

bob_id="$(curl -fsS -X POST "$base/api/users" \
  -H 'content-type: application/json' \
  -d '{"username":"bob","display_name":"Bob"}' | jq -er '.id')"

follow_code="$(curl -s -o /dev/null -w '%{http_code}' -X POST "$base/api/users/$alice_id/follow" \
  -H 'content-type: application/json' \
  -d "$(jq -n --arg f "$bob_id" '{follower_id: $f}')")"
if [ "$follow_code" != 204 ]; then
  echo "seed follow failed -> HTTP $follow_code" >&2
  exit 1
fi

captions=(
  "Sunrise over the Saigon river"
  "First deploy through Argo CD"
  "Coffee, code, Kubernetes"
  "Terraform plan: 0 to destroy"
  "Hello from EKS in Singapore"
)

post_ids=()
for caption in "${captions[@]}"; do
  resp="$(curl -sS -w '\n%{http_code}' -X POST "$base/api/posts" \
    -H 'content-type: application/json' \
    -d "$(jq -n --arg a "$alice_id" --arg c "$caption" '{author_id: $a, caption: $c}')")"
  code="${resp##*$'\n'}"
  body="${resp%$'\n'*}"
  if [ "$code" != 201 ]; then
    echo "seed failed: \"$caption\" -> HTTP $code" >&2
    exit 1
  fi
  post_id="$(jq -er '.id' <<<"$body")"
  post_ids+=("$post_id")
done

# Feeds update in the background, so wait for all the posts. A failed request counts as one try.
feed_ready=0
for _ in $(seq 1 60); do
  feed="$(curl -fsS --max-time 10 "$base/api/feed?user_id=$bob_id" 2>/dev/null || true)"
  # True only if every seeded post ID is in the feed.
  if jq -e '($ARGS.positional - [.posts[].id]) == []' --args "${post_ids[@]}" <<<"$feed" >/dev/null 2>&1; then
    feed_ready=1
    break
  fi
  sleep 2
done
if [ "$feed_ready" -ne 1 ]; then
  echo "seed failed: not all posts reached bob's feed within 2 minutes" >&2
  exit 1
fi

# Notifications also arrive asynchronously via SNS and SQS; failed requests count as attempts.
notif_ready=0
for _ in $(seq 1 60); do
  inbox="$(curl -fsS --max-time 10 "$base/api/notifications?user_id=$alice_id" 2>/dev/null || true)"
  if jq -e --arg bob "$bob_id" '.notifications[]? | select(.type == "user.followed" and .actor_id == $bob)' <<<"$inbox" >/dev/null 2>&1; then
    notif_ready=1
    break
  fi
  sleep 2
done
if [ "$notif_ready" -ne 1 ]; then
  echo "seed failed: alice's notification did not arrive within 2 minutes" >&2
  exit 1
fi

echo "seeded 2 users (bob follows alice) and ${#captions[@]} posts"

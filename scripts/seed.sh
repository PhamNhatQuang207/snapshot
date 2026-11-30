#!/usr/bin/env bash
# Create demo users, follow relation, posts, and fanout entries so a fresh environment
# populates both Explore and Home Feed (data is wiped on every `make down`).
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
  fanout_code="$(curl -s -o /dev/null -w '%{http_code}' -X POST "$base/api/feed/fanout" \
    -H 'content-type: application/json' \
    -d "$(jq -n --arg a "$alice_id" --arg p "$post_id" '{author_id: $a, post_id: $p}')")"
  if [ "$fanout_code" != 200 ]; then
    echo "seed fanout failed for post $post_id -> HTTP $fanout_code" >&2
    exit 1
  fi
done
echo "seeded 2 users (bob follows alice) and ${#captions[@]} posts"

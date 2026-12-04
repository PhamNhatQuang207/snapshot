#!/usr/bin/env bash
# Log in as the demo users alice and bob, make bob follow alice, give alice 5 posts, then wait
# for them to reach bob's feed (through SNS and SQS) and for alice's "bob followed you".
# Safe to rerun: a rerun after a failure creates only what's missing and always redoes the checks.
#
# Usage: scripts/seed.sh http://localhost:5173          (local: fake login server on :8090)
#        scripts/seed.sh https://dxxxx.cloudfront.net   (AWS: Cognito, IDs from Terraform)
# Never prints passwords or tokens.
set -euo pipefail

base="${1:?usage: $0 <base_url>}"
cd "$(dirname "$0")/.."

# token <username>: an access token for a demo user.
if [[ "$base" =~ ^https?://(localhost|127\.0\.0\.1)(:|/|$) ]]; then
  token_url="${AUTH_TOKEN_URL:-http://localhost:8090/default/token}"
  token() { # the fake server's password grant; local/mock-oauth2/config.json maps the username
    curl -fsS -X POST "$token_url" \
      --data-urlencode grant_type=password --data-urlencode "username=$1" \
      --data-urlencode password=local --data-urlencode client_id=snapshot-local \
      --data-urlencode scope=openid | jq -er '.access_token'
  }
else
  tf() { terraform -chdir=infra/env output -raw "$1"; }
  pool_id="$(tf cognito_user_pool_id)"
  client_id="$(tf cognito_client_id)"
  password="$(tf demo_password)"
  token() { # Cognito's admin login: needs our own AWS credentials, not a password form
    aws cognito-idp admin-initiate-auth --region ap-southeast-1 \
      --user-pool-id "$pool_id" --client-id "$client_id" --auth-flow ADMIN_USER_PASSWORD_AUTH \
      --auth-parameters "$(jq -n --arg u "$1" --arg p "$password" '{USERNAME: $u, PASSWORD: $p}')" \
      --query AuthenticationResult.AccessToken --output text
  }
fi

alice_token="$(token alice)"
bob_token="$(token bob)"

# GET /api/me creates the profile on first use and returns its ID.
alice_id="$(curl -fsS -H "Authorization: Bearer $alice_token" "$base/api/me" | jq -er '.id')"
bob_id="$(curl -fsS -H "Authorization: Bearer $bob_token" "$base/api/me" | jq -er '.id')"

follow_code="$(curl -s -o /dev/null -w '%{http_code}' -X POST \
  -H "Authorization: Bearer $bob_token" "$base/api/users/$alice_id/follow")"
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

declare -A caption_fixtures=(
  ["Sunrise over the Saigon river"]="scripts/fixtures/saigon-sunrise.jpg"
  ["Hello from EKS in Singapore"]="scripts/fixtures/eks-cluster.jpg"
)

# Only create the captions alice doesn't have yet, so a rerun doesn't duplicate posts.
existing="$(curl -fsS "$base/api/posts" | jq -c --arg a "$alice_id" '[.posts[] | select(.author_id == $a)]')"
created=0
for caption in "${captions[@]}"; do
  if jq -e --arg c "$caption" 'any(.[]; .caption == $c)' <<<"$existing" >/dev/null; then
    continue
  fi
  media_key=""
  fixture="${caption_fixtures[$caption]:-}"
  if [ -n "$fixture" ]; then
    size_bytes="$(wc -c < "$fixture")"
    signed="$(curl -fsS -X POST "$base/api/posts/upload-url" \
      -H "Authorization: Bearer $alice_token" -H 'content-type: application/json' \
      -d "$(jq -n --argjson sz "$size_bytes" '{content_type: "image/jpeg", size_bytes: $sz}')")"
    upload_url="$(jq -er '.upload_url' <<<"$signed")"
    media_key="$(jq -er '.media_key' <<<"$signed")"
    curl -fsS -X PUT -H "Content-Type: image/jpeg" --data-binary @"$fixture" "$upload_url" >/dev/null
  fi
  post_body="$(jq -n --arg c "$caption" --arg k "$media_key" 'if $k == "" then {caption: $c} else {caption: $c, media_key: $k} end')"
  resp="$(curl -sS -w '\n%{http_code}' -X POST "$base/api/posts" \
    -H "Authorization: Bearer $alice_token" -H 'content-type: application/json' \
    -d "$post_body")"
  code="${resp##*$'\n'}"
  if [ "$code" != 201 ]; then
    echo "seed failed: \"$caption\" -> HTTP $code" >&2
    exit 1
  fi
  created=$((created + 1))
done

# The IDs and thumbnail URLs of alice's seeded posts, old and new.
all_posts_json="$(curl -fsS "$base/api/posts")"
mapfile -t post_ids < <(
  jq -r --arg a "$alice_id" --args '.posts[] | select(.author_id == $a and (.caption | IN($ARGS.positional[]))) | .id' "${captions[@]}" <<<"$all_posts_json"
)
mapfile -t thumb_urls < <(
  jq -r --arg a "$alice_id" --args '.posts[] | select(.author_id == $a and (.caption | IN($ARGS.positional[])) and (.thumb_url // "") != "") | .thumb_url' "${captions[@]}" <<<"$all_posts_json"
)
if [ "${#post_ids[@]}" -lt "${#captions[@]}" ]; then
  echo "seed failed: expected ${#captions[@]} posts by alice, found ${#post_ids[@]}" >&2
  exit 1
fi
if [ "${#thumb_urls[@]}" -lt "${#caption_fixtures[@]}" ]; then
  echo "seed failed: expected at least ${#caption_fixtures[@]} photo posts with thumb_url, found ${#thumb_urls[@]}" >&2
  exit 1
fi

# Feeds update in the background, so wait for all the posts. A failed request counts as one try.
feed_ready=0
for _ in $(seq 1 60); do
  feed="$(curl -fsS --max-time 10 -H "Authorization: Bearer $bob_token" "$base/api/feed" 2>/dev/null || true)"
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
  inbox="$(curl -fsS --max-time 10 -H "Authorization: Bearer $alice_token" "$base/api/notifications" 2>/dev/null || true)"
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

# Thumbnails are generated asynchronously (Lambda on AWS, thumbnail-worker locally).
for thumb in "${thumb_urls[@]}"; do
  thumb_ready=0
  for _ in $(seq 1 30); do
    code="$(curl -s --max-time 10 -o /dev/null -w '%{http_code}' "$base$thumb" || true)"
    if [ "$code" = 200 ]; then
      thumb_ready=1
      break
    fi
    sleep 2
  done
  if [ "$thumb_ready" -ne 1 ]; then
    echo "seed failed: thumbnail $base$thumb did not return 200 within 1 minute" >&2
    exit 1
  fi
done

echo "seeded: bob follows alice; alice has ${#post_ids[@]} posts ($created new, ${#thumb_urls[@]} with photos); feed, inbox, and thumbnails checked"

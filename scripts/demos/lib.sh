#!/usr/bin/env bash
# Shared helpers for Snapshot resilience demos. Never prints passwords or JWTs.

DEMO_ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
DEMO_REGION="${AWS_REGION:-ap-southeast-1}"
DEMO_K6_IMAGE="${K6_IMAGE:-grafana/k6:2.4.0}"

demo_tf_output() {
  terraform -chdir="$DEMO_ROOT_DIR/infra/env" output -raw "$1"
}

demo_resolve_base_url() {
  local arg="${1:-${BASE_URL:-}}"
  if [ -n "$arg" ]; then
    printf '%s\n' "${arg%/}"
    return
  fi
  local domain
  domain="$(demo_tf_output cloudfront_domain)"
  printf 'https://%s\n' "$domain"
}

demo_is_local_url() {
  [[ "$1" =~ ^https?://(localhost|127\.0\.0\.1)(:|/|$) ]]
}

# Prints only the access token to stdout; callers capture it into a variable and never echo it.
demo_get_bob_token() {
  local base="$1"
  if demo_is_local_url "$base"; then
    local token_url="${AUTH_TOKEN_URL:-http://localhost:8090/default/token}"
    curl -fsS -X POST "$token_url" \
      --data-urlencode grant_type=password \
      --data-urlencode username=bob \
      --data-urlencode password=local \
      --data-urlencode client_id=snapshot-local \
      --data-urlencode scope=openid | jq -er '.access_token'
    return
  fi

  local pool_id client_id password
  pool_id="$(demo_tf_output cognito_user_pool_id)"
  client_id="$(demo_tf_output cognito_client_id)"
  password="$(demo_tf_output demo_password)"

  aws cognito-idp admin-initiate-auth --region "$DEMO_REGION" \
    --user-pool-id "$pool_id" --client-id "$client_id" \
    --auth-flow ADMIN_USER_PASSWORD_AUTH \
    --auth-parameters "$(jq -n --arg u "bob" --arg p "$password" '{USERNAME: $u, PASSWORD: $p}')" \
    --query AuthenticationResult.AccessToken --output text
}

demo_sqs_aws() {
  if [ -n "${MOTO_ENDPOINT:-}" ]; then
    aws --endpoint-url "$MOTO_ENDPOINT" --region "$DEMO_REGION" "$@"
  else
    aws --region "$DEMO_REGION" "$@"
  fi
}

demo_resolve_sqs_urls() {
  if [ -z "${FEED_QUEUE_URL:-}" ]; then
    if [ -n "${MOTO_ENDPOINT:-}" ]; then
      FEED_QUEUE_URL="$(demo_sqs_aws sqs get-queue-url --queue-name snapshot-feed --query QueueUrl --output text)"
    else
      FEED_QUEUE_URL="$(demo_tf_output feed_queue_url)"
    fi
  fi
  if [ -z "${FEED_DLQ_URL:-}" ]; then
    if [ -n "${MOTO_ENDPOINT:-}" ]; then
      FEED_DLQ_URL="$(demo_sqs_aws sqs get-queue-url --queue-name snapshot-feed-dlq --query QueueUrl --output text)"
    else
      FEED_DLQ_URL="$(demo_tf_output feed_dlq_url)"
    fi
  fi
  export FEED_QUEUE_URL FEED_DLQ_URL
}

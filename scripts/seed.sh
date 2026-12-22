#!/usr/bin/env bash
# Log in as the demo users alice and bob so their profiles exist in user-service.
# Leaves feeds, posts, and notifications empty. Safe to rerun.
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

users_json="$(curl -fsS "$base/api/users")"
if ! jq -e --arg a "$alice_id" --arg b "$bob_id" '([.users[].id] | index($a) != null) and ([.users[].id] | index($b) != null)' <<<"$users_json" >/dev/null; then
  echo "seed failed: expected alice ($alice_id) and bob ($bob_id) in $base/api/users" >&2
  exit 1
fi

echo "seeded: demo accounts alice ($alice_id) and bob ($bob_id) ready"

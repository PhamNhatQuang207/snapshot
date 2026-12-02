#!/usr/bin/env bash
# Proves the local fake login server (mock-oauth2 in docker-compose.yml) issues access tokens shaped
# like Cognito's, so the services' token checks behave the same locally and on AWS.
# Rerun it whenever the mock-oauth2-server image is upgraded.
# Usage: local/auth-check.sh   (needs: docker compose up -d mock-oauth2)
set -euo pipefail

base="${AUTH_BASE:-http://localhost:8090/default}"
client=snapshot-local
redirect=http://localhost:5173/
failed=0

ok() { echo "ok   $1"; }
fail() { echo "FAIL $1"; failed=1; }

# Base64url-decode a token's payload (the middle part).
claims() {
  local p
  p="$(cut -d. -f2 <<<"$1" | tr '_-' '/+')"
  while [ $((${#p} % 4)) -ne 0 ]; do p="$p="; done
  base64 -d <<<"$p"
}

# expect_claims <label> <token> <sub> <username>
expect_claims() {
  local label="$1" c
  c="$(claims "$2")"
  if jq -e --arg sub "$3" --arg user "$4" --arg iss "$base" --arg client "$client" \
    '.sub == $sub and .username == $user and .token_use == "access" and .client_id == $client and .iss == $iss' \
    <<<"$c" >/dev/null; then
    ok "$label"
  else
    fail "$label: $c"
  fi
}

# Interactive login with PKCE, as the browser does it: GET the login page, submit the form,
# take the code from the redirect, exchange it for tokens.
interactive_token() {
  local user="$1" verifier challenge location code
  verifier="$(openssl rand -hex 32)"
  challenge="$(printf '%s' "$verifier" | openssl dgst -binary -sha256 | base64 | tr '+/' '-_' | tr -d '=')"
  local q="client_id=$client&response_type=code&scope=openid+profile&state=s1&code_challenge=$challenge&code_challenge_method=S256&redirect_uri=$redirect"
  curl -fsS -o /dev/null "$base/authorize?$q"
  location="$(curl -fsS -o /dev/null -w '%{redirect_url}' -X POST "$base/authorize?$q" \
    --data-urlencode "username=$user")"
  code="$(sed -n 's/.*[?&]code=\([^&]*\).*/\1/p' <<<"$location")"
  [ -n "$code" ] || { echo "no code in redirect: $location" >&2; return 1; }
  curl -fsS -X POST "$base/token" \
    --data-urlencode grant_type=authorization_code --data-urlencode "code=$code" \
    --data-urlencode "redirect_uri=$redirect" --data-urlencode "client_id=$client" \
    --data-urlencode "code_verifier=$verifier" | jq -er '.access_token'
}

# Non-interactive login for scripts (the seed): resource-owner password grant.
script_token() {
  curl -fsS -X POST "$base/token" \
    --data-urlencode grant_type=password --data-urlencode "username=$1" \
    --data-urlencode password=local --data-urlencode "client_id=$client" \
    --data-urlencode scope=openid | jq -er '.access_token'
}

if issuer="$(curl -fsS "$base/.well-known/openid-configuration" | jq -er '.issuer')" && [ "$issuer" = "$base" ]; then
  ok "discovery issuer is $base"
else
  fail "discovery issuer: ${issuer:-unreachable}"
fi

for pair in alice:11111111-1111-4111-8111-111111111111 bob:22222222-2222-4222-8222-222222222222; do
  user="${pair%%:*}" sub="${pair#*:}"
  if t="$(interactive_token "$user")"; then expect_claims "interactive login as $user" "$t" "$sub" "$user"; else fail "interactive login as $user"; fi
done

if t="$(script_token bob)"; then
  expect_claims "script login as bob" "$t" 22222222-2222-4222-8222-222222222222 bob
else
  fail "script login as bob"
fi

exit "$failed"

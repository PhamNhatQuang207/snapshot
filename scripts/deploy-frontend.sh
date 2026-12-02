#!/usr/bin/env bash
# Test, build and publish the React app: S3 upload + CloudFront cache invalidation.
# Bucket and distribution change on every `make up`, so they are read from SSM at run time.
set -euo pipefail

# Prints the parameter's value, or nothing if it doesn't exist (env is down).
# Any other error (expired credentials, missing permission...) fails the script instead of
# being mistaken for "env is down".
param() {
  local out
  if out="$(aws ssm get-parameter --name "/snapshot/$1" --query Parameter.Value --output text 2>&1)"; then
    echo "$out"
  elif ! grep -q ParameterNotFound <<<"$out"; then
    echo "$out" >&2
    return 1
  fi
}
bucket="$(param web_bucket)"
distribution="$(param cloudfront_distribution_id)"
if [ -z "$bucket" ] || [ -z "$distribution" ]; then
  echo "env is down, skipping frontend deploy"
  exit 0
fi

# Login settings are baked into the build (Vite replaces import.meta.env.VITE_* at build time).
VITE_AUTH_AUTHORITY="$(param auth_authority)"
VITE_AUTH_CLIENT_ID="$(param auth_client_id)"
VITE_AUTH_LOGOUT_URL="$(param auth_logout_url)"
if [ -z "$VITE_AUTH_AUTHORITY" ] || [ -z "$VITE_AUTH_CLIENT_ID" ] || [ -z "$VITE_AUTH_LOGOUT_URL" ]; then
  echo "login settings missing from SSM (/snapshot/auth_*); apply infra/env first" >&2
  exit 1
fi
export VITE_AUTH_AUTHORITY VITE_AUTH_CLIENT_ID VITE_AUTH_LOGOUT_URL

cd "$(dirname "$0")/../frontend"
npm ci
npm test
npm run build

# --delete removes files from old builds; hashed asset names mean old and new builds don't collide.
aws s3 sync dist "s3://$bucket" --delete
# Tell CloudFront to drop its cached copies so visitors get the new index.html right away.
aws cloudfront create-invalidation --distribution-id "$distribution" --paths "/*" --query Invalidation.Id --output text

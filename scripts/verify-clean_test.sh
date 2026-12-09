#!/usr/bin/env bash
# Tests verify-clean.sh with fake `aws` and `sleep` commands, so it never contacts AWS or really waits.
# Usage: bash scripts/verify-clean_test.sh
set -euo pipefail
cd "$(dirname "$0")/.."

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
mkdir "$tmp/bin"

# Every AWS query finds nothing unless the test sets one of these:
#   SQS_LEFT=<n>  the first n list-queues calls return a queue ("always" for every call)
#   SQS_ERROR=1   list-queues fails
#   TOPIC, TABLE  what list-topics or list-tables returns
#   POOL          what list-user-pools returns
#   ROLES         every IAM role name, unfiltered (the script picks out ours)
#   BUCKETS       every S3 bucket name, unfiltered (the script picks out web/media, never tfstate)
#   LAMBDAS       what lambda list-functions returns
#   LOG_GROUPS    what logs describe-log-groups returns
#   KEYPAIRS      what ec2 describe-key-pairs returns
cat > "$tmp/bin/aws" <<'FAKE'
#!/usr/bin/env bash
case "$1 $2" in
  "sqs list-queues")
    if [ -n "${SQS_ERROR:-}" ]; then
      echo "AccessDenied" >&2
      exit 254
    fi
    calls=$(($(cat "$STATE" 2>/dev/null || echo 0) + 1))
    echo "$calls" > "$STATE"
    if [ "${SQS_LEFT:-0}" = always ] || [ "$calls" -le "${SQS_LEFT:-0}" ]; then
      echo "https://sqs.test/1/snapshot-feed"
    else
      echo "None"
    fi ;;
  "sns list-topics") echo "${TOPIC:-}" ;;
  "dynamodb list-tables") echo "${TABLE:-}" ;;
  "cognito-idp list-user-pools") echo "${POOL:-}" ;;
  "iam list-roles") echo "${ROLES:-AWSServiceRoleForAmazonEKS}" ;;
  "s3api list-buckets") echo "${BUCKETS:-snapshot-tfstate-668302078083}" ;;
  "lambda list-functions") echo "${LAMBDAS:-}" ;;
  "logs describe-log-groups") echo "${LOG_GROUPS:-}" ;;
  "ec2 describe-key-pairs") echo "${KEYPAIRS:-}" ;;
  *) echo "None" ;;
esac
FAKE
cat > "$tmp/bin/sleep" <<'FAKE'
#!/usr/bin/env bash
echo "$1" >> "$STATE.sleeps"
FAKE
chmod +x "$tmp/bin/aws" "$tmp/bin/sleep"

failed=0
# expect <name> <exit code> <text that must appear> <text that must not appear> [VAR=value...]
expect() {
  local name="$1" want_code="$2" want="$3" unwanted="$4" code=0 output
  shift 4
  rm -f "$tmp/state" "$tmp/state.sleeps"
  output="$(env PATH="$tmp/bin:$PATH" STATE="$tmp/state" "$@" scripts/verify-clean.sh 2>&1)" || code=$?
  if [ "$code" -eq "$want_code" ] && [[ "$output" == *"$want"* ]] && [[ "$output" != *"$unwanted"* ]]; then
    echo "ok   $name"
  else
    echo "FAIL $name: exit $code (want $want_code), output: $output"
    failed=1
  fi
}

clean="clean: nothing billable left"
expect "nothing left" 0 "$clean" "LEFT"
# Deleted queues can stay listed for up to 60 seconds.
expect "deleted queues disappear after 2 checks" 0 "$clean" "LEFT" SQS_LEFT=2
if [ "$(cat "$tmp/state.sleeps" 2>/dev/null | wc -l)" -ne 2 ]; then
  echo "FAIL the script should wait once after each of the 2 checks that found a queue"
  failed=1
fi
expect "a real leftover queue is reported" 1 "LEFT: SQS queues" "clean:" SQS_LEFT=always
expect "a leftover topic is reported" 1 "LEFT: SNS topics" "clean:" TOPIC=arn:aws:sns:ap-southeast-1:1:snapshot-events
expect "a leftover table is reported" 1 "LEFT: DynamoDB tables" "clean:" TABLE=snapshot-notifications
expect "a leftover user pool is reported" 1 "LEFT: Cognito user pools" "clean:" POOL=ap-southeast-1_AbC123
expect "a leftover service role is reported" 1 "LEFT: IAM roles: snapshot-feed-service" "clean:" \
  ROLES="AWSServiceRoleForAmazonEKS	snapshot-github-actions	snapshot-feed-service"
expect "the permanent CI role is not a leftover" 0 "$clean" "LEFT" ROLES="AWSServiceRoleForAmazonEKS	snapshot-github-actions"
expect "a leftover media bucket is reported" 1 "LEFT: S3 buckets: snapshot-media-123" "clean:" \
  BUCKETS="snapshot-tfstate-668302078083	snapshot-media-123"
expect "the permanent tfstate bucket is not a leftover" 0 "$clean" "LEFT" BUCKETS="snapshot-tfstate-668302078083"
expect "a leftover lambda function is reported" 1 "LEFT: Lambda functions: snapshot-thumbnail" "clean:" LAMBDAS=snapshot-thumbnail
expect "a leftover lambda log group is reported" 1 "LEFT: CloudWatch log groups: /aws/lambda/snapshot-thumbnail" "clean:" LOG_GROUPS=/aws/lambda/snapshot-thumbnail
# A key pair left behind makes the next `make up` fail: the name snapshot-admin is fixed.
expect "a leftover key pair is reported" 1 "LEFT: Key pairs: snapshot-admin" "clean:" KEYPAIRS=snapshot-admin
expect "an SQS error is never reported as clean" 2 "ERROR:" "clean:" SQS_ERROR=1

exit "$failed"

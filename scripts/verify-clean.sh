#!/usr/bin/env bash
# After `make down`: ask AWS directly whether anything billable from the env layer is left.
# Exits 1 and lists what it found; prints "clean: nothing billable left" otherwise.
set -euo pipefail

export AWS_REGION=ap-southeast-1
found=0

check() { # check <label> <aws command...>: runs the query; any AWS error aborts (never "clean" by mistake)
  local label="$1" items
  shift
  if ! items="$("$@")"; then
    echo "ERROR: could not check $label (credentials or permissions?)" >&2
    exit 2
  fi
  if [ -n "${items// /}" ] && [ "$items" != "None" ]; then
    echo "LEFT: $label: $items"
    found=1
  fi
}

check "EKS clusters" aws eks list-clusters --query 'clusters' --output text
check "NAT gateways" aws ec2 describe-nat-gateways --filter Name=state,Values=available,pending --query 'NatGateways[].NatGatewayId' --output text
check "Elastic IPs" aws ec2 describe-addresses --query 'Addresses[].PublicIp' --output text
check "Load balancers" aws elbv2 describe-load-balancers --query "LoadBalancers[?starts_with(LoadBalancerName, 'snapshot')].LoadBalancerName" --output text
check "RDS instances" aws rds describe-db-instances --query "DBInstances[?starts_with(DBInstanceIdentifier, 'snapshot')].DBInstanceIdentifier" --output text
check "ElastiCache replication groups" aws elasticache describe-replication-groups --query "ReplicationGroups[?starts_with(ReplicationGroupId, 'snapshot')].ReplicationGroupId" --output text
check "ElastiCache cache clusters" aws elasticache describe-cache-clusters --query "CacheClusters[?starts_with(CacheClusterId, 'snapshot')].CacheClusterId" --output text
check "EC2 instances" aws ec2 describe-instances --filters Name=tag:project,Values=snapshot Name=instance-state-name,Values=running,pending --query 'Reservations[].Instances[].InstanceId' --output text
# Detached disks keep billing; Kubernetes volumes are a classic orphan after a cluster is deleted.
check "Unattached EBS volumes" aws ec2 describe-volumes --filters Name=status,Values=available --query 'Volumes[].VolumeId' --output text
# The admin box's key pair has a fixed name: a leftover one makes the next `make up` fail.
check "Key pairs" aws ec2 describe-key-pairs --filters Name=key-name,Values='snapshot-*' --query 'KeyPairs[].KeyName' --output text
check "CloudFront distributions" aws cloudfront list-distributions --query "DistributionList.Items[?Comment=='snapshot'].Id" --output text

# Idle topics, queues and tables cost little or nothing, but leftovers would make the next `make up` fail.
check "SNS topics" aws sns list-topics --query "Topics[?contains(TopicArn, ':snapshot')].TopicArn" --output text
check "DynamoDB tables" aws dynamodb list-tables --query "TableNames[?starts_with(@, 'snapshot')]" --output text
# A leftover pool keeps its demo users and login domain; an IAM role left behind blocks the next apply.
check "Cognito user pools" aws cognito-idp list-user-pools --max-results 60 --query "UserPools[?starts_with(Name, 'snapshot')].Id" --output text
leftover_roles() { # roles named snapshot*, except the bootstrap layer's CI role, which is meant to stay
  local names name
  names="$(aws iam list-roles --query 'Roles[].RoleName' --output text)" || return 1
  for name in $names; do
    if [[ "$name" == snapshot* && "$name" != snapshot-github-actions ]]; then
      printf '%s ' "$name"
    fi
  done
}
check "IAM roles" leftover_roles
leftover_buckets() { # disposable buckets only; keep the bootstrap tfstate bucket untouched
  local names name
  names="$(aws s3api list-buckets --query 'Buckets[].Name' --output text)" || return 1
  for name in $names; do
    if [[ "$name" == snapshot-web-* || "$name" == snapshot-media-* ]]; then
      printf '%s ' "$name"
    fi
  done
}
check "S3 buckets" leftover_buckets
check "Lambda functions" aws lambda list-functions --query "Functions[?starts_with(FunctionName, 'snapshot')].FunctionName" --output text
check "CloudWatch log groups" aws logs describe-log-groups --log-group-name-prefix /aws/lambda/snapshot --query 'logGroups[].logGroupName' --output text

list_queues() { aws sqs list-queues --queue-name-prefix snapshot --query 'QueueUrls' --output text; }
# SQS can list a deleted queue for up to 60 seconds. Wait up to 110 seconds (12 checks, 10 seconds
# apart); anything still listed after that is a real leftover. `check` reports any AWS error.
for _ in $(seq 1 11); do
  queues="$(list_queues 2>/dev/null)" || break
  if [ -z "$queues" ] || [ "$queues" = "None" ]; then
    break
  fi
  echo "waiting for deleted SQS queues to disappear..."
  sleep 10
done
check "SQS queues" list_queues

if [ "$found" -eq 0 ]; then
  echo "clean: nothing billable left"
fi
exit "$found"

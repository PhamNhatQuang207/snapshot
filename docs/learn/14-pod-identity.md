# 14 · EKS Pod Identity: AWS Permissions Without Keys

## What it is

- **The problem:** post-service needs AWS permission to publish to SNS. Putting an access key in the pod is risky: keys leak, last until someone replaces them, and are easy to copy.
- **Pod Identity:** links a Kubernetes **service account** to an AWS **IAM role**. Any pod using that service account gets short-lived credentials for the role, and AWS renews them automatically. It's like a staff badge that is renewed throughout the day, instead of a key you could copy.
- **Least privilege:** each role allows only the actions its service needs, on only the resources it needs.
- **Queue policy:** SNS isn't one of our pods, so Pod Identity doesn't cover it. A policy on the **queue** says who can send to it.

## Why big tech uses it

- There are no access keys to store, rotate or leak. Short-lived credentials limit the damage if one gets out.
- Each service has its own role. If someone breaks into feed-service, its role doesn't let them publish events or read another service's queue.
- CloudTrail, AWS's activity log, shows which role made each request.
- **Pod Identity or IRSA?** IRSA (IAM Roles for Service Accounts) is the older way to do this. It needs an OIDC provider for each cluster, and each role must name that cluster in its trust policy. Pod Identity uses an agent on each node and a simple link, so one role can be reused across clusters.

## How it's wired here

**`infra/env/identity.tf`** creates one role per service from a single list, so every permission is in one place:

| Service | Allowed actions | On |
|---|---|---|
| post-service | `sns:Publish` | `snapshot-events` topic |
| user-service | `sns:Publish` | `snapshot-events` topic |
| feed-service | `sqs:ReceiveMessage`, `sqs:DeleteMessage` | `snapshot-feed` queue |
| notification-service | `sqs:ReceiveMessage`, `sqs:DeleteMessage` | `snapshot-notification` queue |
| notification-service | `dynamodb:PutItem`, `dynamodb:Query` | `snapshot-notifications` table |

1. The shared Helm chart gives each service its own service account in the `snapshot` namespace.
2. Terraform links that service account to the role.
3. When a pod starts, EKS adds `AWS_CONTAINER_CREDENTIALS_FULL_URI` and a token. The AWS SDK uses them to get credentials from the Pod Identity agent on the node. **Our code doesn't handle credentials at all.**

**Order matters.** EKS adds these settings **only when a pod starts**. A pod that starts before its link exists has no AWS permissions until it's restarted. Argo CD's apps therefore depend on the links in Terraform. During `make down`, the apps are removed first and the links afterwards.

**Region:** EKS limits access to instance metadata, so pods can't use it to look up their region. Terraform passes `AWS_REGION` through Argo CD, along with the topic ARN or queue URL. None of these are secrets.

**`infra/env/messaging.tf`** lets SNS send to the feed queue, but only when `aws:SourceArn` is our topic. Without that condition, SNS could deliver messages from **someone else's** topic. This is called the **confused deputy** problem: a trusted service is tricked into acting for the wrong person.

**What we can test, and where:** Moto can't check any of this. We review the planned permissions in Terraform before each AWS session, then check the real roles and queue policies once it's running.

### What we checked on AWS (session 1, 2026-12-01)

We checked the real permissions after setup, because the plan couldn't show their final ARNs:

| Check | Result |
|---|---|
| post-service role | Only `sns:Publish`, on the exact `snapshot-events` ARN. No inline policies. |
| feed-service role | Only `sqs:ReceiveMessage` and `sqs:DeleteMessage`, on the exact `snapshot-feed` ARN. No inline policies. |
| Feed queue policy | Only SNS can send, and only when `aws:SourceArn` is our topic |
| All 4 post-service and feed-service pods | All had `AWS_CONTAINER_CREDENTIALS_FULL_URI` on their first start, with no restarts. That fits creating the links before the pods. |
| Access keys | No AWS key names in the pod settings or loaded secrets. We checked only the names, so no secret values were shown. |
| Real publishing and reading | Both worked using these roles |
| Teardown | `make down` removed all 112 resources in about 13 minutes, and `verify-clean` found nothing left. A separate check found no leftover service roles or policies, only the permanent CI role. |

## Interview talking points

- "How do your pods get AWS permissions?" — With EKS Pod Identity. Each service account is linked to its own least-privilege role, and the SDK gets short-lived credentials automatically. We don't store access keys.
- "A pod gets `AccessDenied`, but its IAM policy looks right. What do you check?" — Whether the link uses the right namespace and service account, and whether the pod started **after** the link was created. Then I check that the agent is running, and compare the role and exact resource ARN with the request.
- "Why does a queue need a policy if our roles already have permissions?" — Our roles control what our pods can do. SNS isn't one of our pods, so the queue's own policy has to allow it to send. The `aws:SourceArn` condition limits that to our topic.

## How to tear down

- `make down` removes the apps, then the roles, links, topic and queues. These resources are in the `env` layer, so nothing is left running.
- `make verify-clean` also looks for leftover topics, queues and tables. SQS can list a deleted queue for up to 60 seconds, so the script checks up to 12 times over about 2 minutes before reporting it as left over.

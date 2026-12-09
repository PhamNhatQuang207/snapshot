# 21. How Production Would Differ

## What it is

Snapshot is built like a production system, but it runs on a Free-plan AWS account, is rebuilt every study session, and has one user. Some choices were made deliberately for cost, speed or the lack of a domain name. This note collects those **lab trade-offs** in one place. Each one is mentioned in its own note (01–20) or in a Terraform comment, and here it sits next to what a production team would do instead.

Knowing the gap is the point. "I chose X because of Y, and in production I'd do Z" is a much stronger interview answer than "I did X".

## Why big tech uses it

Every real system is a list of trade-offs between cost, speed, safety and simplicity. Senior engineers are expected to name the trade-off, the risk it carries, and the trigger that would make them change it. Production-readiness reviews at large companies are essentially this table, filled in for a service before it takes real traffic.

## How it's wired here

### Network and edge

| Lab choice | Why here | Production |
|---|---|---|
| CloudFront → ALB over **plain HTTP** (note 05) | no domain, so no ACM certificate | custom domain, ACM certificate on CloudFront and the ALB, `https-only` to the origin, a secret header or VPC origin so only CloudFront reaches the ALB |
| No **WAF**, no access logs (05) | cost, nothing to protect | AWS WAF managed rules and rate limits on CloudFront; ALB and CloudFront access logs to S3 |
| **One NAT gateway** (03) | saves ~$0.06/h | one NAT per AZ, so losing an AZ doesn't cut the other's internet access |
| **Public EKS API endpoint** (03) | `kubectl` from a laptop | private endpoint (VPN / Direct Connect), or at least `endpoint_public_access_cidrs` limited to office IPs |
| One region | cost | multi-AZ everywhere, plus a second region with a tested failover plan for critical services |

### Compute and Kubernetes

| Lab choice | Why here | Production |
|---|---|---|
| **Spot-only** nodes, 3 × `c7i-flex.large` (03, 19) | Free-plan instance limits, ~70% cheaper | a mix: on-demand base capacity plus spot for stateless burst, often with **Karpenter** choosing instance types; separate node pools for system workloads |
| Fixed 3–4 nodes, no cluster autoscaler (19) | predictable cost | Karpenter or Cluster Autoscaler so HPA's new pods always find room |
| HPA on CPU only (19) | `metrics-server` is enough for the demo | KEDA or `prometheus-adapter` scaling on requests/s or SQS queue depth |
| Plain gRPC between services, no **mTLS** (12, 16) | traffic stays inside private subnets | a service mesh (Istio, Linkerd) or SPIFFE identities for mutual TLS and per-service authorization |
| Argo CD watches a **public repo**, admin via port-forward (06) | simplest GitOps setup | private repo with a deploy key, SSO for the Argo CD UI, separate projects and RBAC per team, progressive delivery (Argo Rollouts canaries) |

### Data

| Lab choice | Why here | Production |
|---|---|---|
| RDS with **no backups**, no final snapshot, no deletion protection, single-AZ (04) | data is disposable, rebuilt every session | 7–35 days of backups with point-in-time restore, deletion protection, Multi-AZ, restores tested regularly |
| Secrets deleted instantly (`recovery_window_in_days = 0`) (04) | the next `make up` reuses the names | 7–30 day recovery window and automatic rotation |
| DB password lives in Terraform state (04) | one generated password | RDS-managed master password in Secrets Manager, or IAM database authentication |
| Single-node ElastiCache Redis (11, 12) | cost | a replication group with automatic failover across AZs |
| Outbox rows never cleaned up (13) | `make down` wipes the DB | batch deletes or partitioned tables, plus an alert on relay lag |
| Fan-out on write for every user (11) | 2 demo users | hybrid fan-out: pull on read for accounts with huge follower counts |

### Security and identity

| Lab choice | Why here | Production |
|---|---|---|
| Admin box reachable over **SSH**, from the owner's IP (20) | teaches the classic Ansible model | no inbound port: **SSM Session Manager** (and the `aws_ssm` Ansible connection), every session logged |
| Admin box role has **cluster-admin** on EKS (20) | it's the admin box | a narrower policy or namespace scope; full admin only through a break-glass role with alerts |
| Tokens in browser `localStorage` (16) | simple SPA login | a backend-for-frontend keeping tokens in HttpOnly cookies |
| checkov runs in **soft-fail** mode (07) | the lab trade-offs above would fail every run | hard-fail with documented, reviewed exceptions per finding |
| CI role limited to `main`, one account (07) | one environment | separate AWS accounts per environment (dev / staging / prod) under AWS Organizations, with SCPs (not allowed on this Free plan) |

### Observability and operations

| Lab choice | Why here | Production |
|---|---|---|
| Loki and Tempo single-replica with **ephemeral storage** (18) | data only needs to live for a session | S3-backed object storage with retention policies, multiple replicas, or a managed service (Grafana Cloud, Amazon Managed Prometheus/Grafana) |
| Grafana via `kubectl port-forward`, generated admin password (18) | nothing public | SSO (e.g. Cognito, Okta) behind an internal load balancer |
| One alert rule, no paging (18) | demo of the mechanism | SLOs with error budgets, alerts routed through Alertmanager to PagerDuty/Opsgenie, runbooks linked from every alert |
| Environment created and destroyed per session (08, 09) | cost: ~$0.32/h | long-lived prod and staging, plus **ephemeral environments per pull request** built the same way |
| Admin box configured after boot by Ansible from a laptop (20) | shows Ansible end to end | golden AMIs baked with Packer + Ansible, playbooks run from AWX / Ansible Automation Platform with audit logs |

## Interview talking points

- "Every shortcut in this project is written down with its production alternative. The two biggest are plain HTTP between CloudFront and the ALB, because I had no domain, and no RDS backups, because the data was rebuilt every session."
- "The cost drivers were NAT, EKS and the nodes, so I used one NAT gateway and spot nodes and destroyed the environment after every session. In production I'd keep the redundancy and save money with right-sizing, Savings Plans and spot for stateless workloads instead."
- "On security, the first things I'd change are the public EKS endpoint, the SSH bastion (to SSM), checkov's soft-fail, and the cluster-admin role on the admin box."
- "On the operational side, the step up is SLOs with paging and runbooks, durable storage for logs and traces, and separate AWS accounts per environment."

## How to tear down

Nothing to tear down: this note describes the differences and doesn't create anything.

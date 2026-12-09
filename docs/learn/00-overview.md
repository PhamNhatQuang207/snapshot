# 00 · Project overview

## What it is

Snapshot is a mini photo-sharing app (four Go services + React) whose real purpose is to practise the infrastructure and delivery pipeline used at big tech companies. See the design: `docs/superpowers/specs/2026-10-26-devops-learning-platform-design.md`.

```
services/      Four Go microservices: post-service, user-service, feed-service, notification-service
frontend/      React app (Vite)
infra/         Terraform: bootstrap (kept) and env (created/destroyed each session)
deploy/        Helm chart + values that Argo CD deploys
.github/       CI/CD pipelines
docs/learn/    these notes, one per topic
```

## Why big tech uses it

Every piece maps to something you'd meet at a large company: infrastructure as code, containers on Kubernetes, GitOps, CI with security scanning, event-driven services, and observability. The app is deliberately small so the attention goes to those.

## How it's wired here

Two Terraform layers:

- **bootstrap**: created once and kept (state bucket, ECR image registry, GitHub CI role). Costs pennies.
- **env**: everything else (network, EKS, RDS, ElastiCache Redis, SNS/SQS/DLQs, DynamoDB, Pod Identity, ALB, CloudFront, Argo CD, the observability stack). Created at the start of a study session and destroyed at the end, because it costs ~$0.32/hour while running.

### Notes index

| # | Note | # | Note |
|---|---|---|---|
| 00 | Project overview (this note) | 12 | `12-grpc-on-kubernetes-and-elasticache.md` |
| 01 | `01-go-microservice-and-containers.md` | 13 | `13-events-outbox-and-dlq.md` |
| 02 | `02-terraform-basics-and-state.md` | 14 | `14-pod-identity.md` |
| 03 | `03-vpc-and-eks.md` | 15 | `15-dynamodb-and-sns-fanout.md` |
| 04 | `04-rds-secrets-and-addons.md` | 16 | `16-cognito-and-jwt.md` |
| 05 | `05-edge-cloudfront-alb.md` | 17 | `17-s3-presigned-uploads-and-lambda.md` |
| 06 | `06-helm-and-argocd.md` | 18 | `18-observability.md` |
| 07 | `07-ci-cd-github-actions.md` | 19 | `19-hpa-and-resilience.md` |
| 08 | `08-session-routine.md` | 20 | `20-ansible.md` |
| 09 | `09-teardown.md` | 21 | `21-how-prod-would-differ.md` (all lab trade-offs in one table) |
| 10 | `10-protobuf-grpc-and-buf.md` | 22 | `22-career-roadmap.md` (skills covered, what next, certifications) |
| 11 | `11-redis-and-feed-fanout.md` | | |

Suggested reading order for a refresher before an interview: 00 → 21 (the trade-offs) → 03, 06, 07 (the platform) → 13, 18, 19 (the hard parts) → 22.

## Project status

**Complete (2026-12-09).** All seven milestones are built and were proven on AWS. The `env` layer is destroyed. The `bootstrap` layer (state bucket, ECR, GitHub CI role) remains until it is cleaned up before the Free-plan credits end on **2027-02-17** (steps in the README).

Session routine: `make up` → study / build → `make down`.

## Probe results

2026-10-26: created a bare EKS control plane (`infra/probes/eks`) on the **Free account plan**. It reached `ACTIVE` after 13 minutes, then was destroyed (2.5 minutes). **Go: EKS is available on this account**, so the k3s fallback is not needed.

## Interview talking points

- "I split Terraform into a long-lived bootstrap layer and a disposable environment layer, so I could tear everything down nightly and keep costs near zero."
- "Before committing to EKS I ran a cheap probe, because account-level restrictions are cheaper to discover first than last."

## How to tear down

`make down` destroys the env layer; the README section "Before the free credits end" removes the bootstrap layer. The probe directory is self-contained: `cd infra/probes/eks && terraform destroy`.

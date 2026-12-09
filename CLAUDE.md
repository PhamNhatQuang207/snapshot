# CLAUDE.md

Guidance for Claude Code (and other agents) working in this repo. Human-facing overview: `README.md`.

## What this project is

A learning project. The owner is a fullstack engineer learning DevOps. Snapshot (a mini Instagram: Go microservices + React) exists to practise Terraform, EKS, GitOps, CI/CD and AWS. Breadth and understanding matter more than depth.

- Design spec (binding): `docs/superpowers/specs/2026-10-26-devops-learning-platform-design.md`
- Milestone 2B design (binding): `docs/superpowers/specs/2026-12-01-milestone-2b-events-notifications-design.md`
- Milestone 3 design (binding): `docs/superpowers/specs/2026-12-02-milestone-3-cognito-auth-design.md`
- Milestone 4 design (binding): `docs/superpowers/specs/2026-12-04-milestone-4-photo-uploads-design.md`
- Milestone 5 design (binding): `docs/superpowers/specs/2026-12-07-milestone-5-observability-design.md`
- Milestone 6 design (binding): `docs/superpowers/specs/2026-12-09-milestone-6-hpa-resilience-design.md`
- Milestone 7 design (binding): `docs/superpowers/specs/2026-12-09-milestone-7-ansible-and-wrap-up-design.md`
- Completed milestones: Milestone 1 (thin slice), Milestone 2A (gRPC + Redis feeds), Milestone 2B (SNS/SQS events, outbox, DLQs, Pod Identity, DynamoDB, notifications), Milestone 3 (Cognito OIDC + JWT auth, `pkg/auth`, `mock-oauth2`, migration advisory locks), Milestone 4 (S3 presigned photo uploads, CloudFront `/media/*` OAC, Go thumbnail Lambda + DLQ, local `thumbnail-worker`), Milestone 5 (observability: OpenTelemetry in `pkg/telemetry`, Prometheus + Grafana + Loki + Tempo + OTel Collector locally and on EKS, CloudWatch in Grafana via Pod Identity, RED dashboard, `SnapshotHighErrorRate` alert), Milestone 6 (HPA + resilience demos: EKS `metrics-server`, `feed-service` HPA `2–6` omitting `Deployment.spec.replicas` for Argo CD, PDB `minAvailable: 1` on all 4 services, repeatable Docker `k6` load/kill-pod and SQS poison-message DLQ scripts), Milestone 7 (Ansible admin box: `t3.micro` bastion in `infra/env`, roles `base`/`hardening`/`tools`/`kubeconfig`, `amazon.aws.aws_ec2` dynamic inventory, `make admin`, container idempotency test in CI; wrap-up notes 21–22)
- **Project status: complete (2026-12-09).** No remaining milestones. The owner keeps the bootstrap layer and deletes it before the credits expire (README "Before the free credits end").
- Latest plan: `docs/superpowers/plans/2026-12-09-milestone-7-ansible-and-wrap-up.md` (its checkboxes track progress)

## How to work with the owner

- **One step at a time.** Say what you're about to do and why, in plain language (analogies welcome), do only that step, show the result, then pause for questions. Never batch many actions silently.
- Avoid unexplained jargon.
- After each plan task, write or update a note in `docs/learn/NN-topic.md` with the headings: What it is / Why big tech uses it / How it's wired here / Interview talking points / How to tear down.

## Hard rules

- **GitHub:** push only to the personal account repo `PhamNhatQuang207/snapshot`, never the work account. Work on a branch per milestone (e.g. `milestone-5`), never directly on `main`. Push the branch (`git push -u origin <branch>`) and open a pull request into `main` (`gh pr create --base main`); the owner reviews and merges. Never push to `main` directly.
- **Commit identity:** repo-local `PhamNhatQuang207 <156569397+PhamNhatQuang207@users.noreply.github.com>`.
- **No long-lived AWS keys** in the repo or CI. CI uses GitHub OIDC → `snapshot-github-actions` role.
- **AWS Free plan** (credits expire 2027-02-17):
  - Only free-tier-eligible instance types launch (`c7i-flex.large`, `m7i-flex.large`, `t3.micro/small`, `t4g.micro/small`…). A `--dry-run` pass does not prove a type is allowed.
  - Never create AWS Organizations or Control Tower: that upgrades the account to the Paid plan.
  - Confirm with the owner before anything that could cost real money rather than credits.
- **Cost:** `infra/env` costs ~$0.32/h (3 spot nodes since Milestone 5). Ask before `terraform apply`. Destroy it at the end of every session, then verify nothing billable remains (EKS, NAT gateways, EIPs, EC2, load balancers, EBS volumes).
- Ask before any destructive or outward-facing action (destroy, push, publish).
- **Never commit Terraform plan or state files**: they contain secrets (e.g. the DB password). Write `terraform plan -out=` files outside the repo, and read `git status` before every commit. The repo is public.

## Layout and commands

```
proto/, gen/go/                 Protobuf contracts (`buf`) & generated Go gRPC stubs
pkg/auth/                       Shared Go OIDC/JWT verifier (JWKS) & `authtest` helper
pkg/telemetry/                  Shared Go OpenTelemetry setup: traces/logs → OTLP, metrics on :9464, trace context through outbox/SNS/SQS
events/                         Shared JSON event contracts (`post-created.json`, `user-followed.json`)
local/                          Moto setup (`aws-setup.sh`), `moto-check/`, `mock-oauth2/` (fake local OIDC), & `auth-check.sh`
services/post-service/          Go 1.27, HTTP (8080) + gRPC (9090), pgx/v5, outbox → SNS; distroless image
services/user-service/          Go 1.27, HTTP (8081 host) + gRPC (9090), pgx/v5, direct SNS; distroless image
services/feed-service/          Go 1.27, HTTP (8082 host), Redis feeds, SQS consumer, gRPC clients; distroless image
services/notification-service/  Go 1.27, HTTP (8083 host), DynamoDB inbox, SQS consumer, gRPC client; distroless image
lambdas/thumbnail/              Pure-Go thumbnail processor (`CGO_ENABLED=0`): AWS Lambda (`provided.al2023`, `arm64`) + local Moto SQS worker (`cmd/local`)
frontend/                       React 19 + Vite + TS + Vitest; Node 24 (.nvmrc)
infra/bootstrap/                kept: S3 state bucket, 4 ECR repos, GitHub OIDC role
infra/env/                      disposable: VPC, EKS, RDS, ElastiCache Redis, SNS/SQS/DLQ, S3 media + thumbnail Lambda, DynamoDB, Pod Identity, Cognito, ALB, CloudFront, Argo CD, observability stack (`observability.tf`, `helm-values/`), admin EC2 box (`admin.tf`)
ansible/                        Admin-box playbook: roles base/hardening/tools/kubeconfig, AWS dynamic inventory, `tests/` container
observability/                  Shared by docker-compose & EKS: collector pipeline, Prometheus scrape config + alert rules (+ promtool tests), Tempo config, Grafana dashboards & local provisioning
scripts/                        `up.sh`, `seed.sh`, `verify-clean.sh`, `build-thumbnail-lambda.sh`, `fixtures/`, `deploy-frontend.sh`, `test-alerts.sh`, `admin.sh`, `test-ansible.sh`, `test-chart.sh`, `demos/` (`demo-hpa.sh`, `demo-kill-pod.sh`, `demo-poison-dlq.sh`)
docker-compose.yml              Postgres (5433) + Redis (6379) + Moto (5000) + `aws-setup` + `mock-oauth2` (8090) + all 4 services (8080–8083) + `thumbnail-worker` + `otel-collector`, `tempo`, `loki`, `prometheus` (9091), `grafana` (3000)
```

| Task | Command |
|---|---|
| Shared auth module (`pkg/auth`) | `cd pkg/auth && go vet ./... && go test -race ./...` |
| Shared telemetry module (`pkg/telemetry`) | `cd pkg/telemetry && go vet ./... && go test -race ./...` |
| Thumbnail Lambda tests | `cd lambdas/thumbnail && go vet ./... && go test -race ./...` |
| Go unit tests (all services) | `for s in post-service user-service feed-service notification-service; do (cd services/$s && go vet ./... && go test ./...); done` |
| Postgres tests (`post-service` / `user-service`) | `POSTS_TEST_DATABASE_URL='postgres://app:local@localhost:5433/snapshot_test?sslmode=disable' go test -C services/post-service -count=1 ./internal/posts/` (and `USERS_TEST_DATABASE_URL` for `user-service`) |
| Redis tests (`feed-service`) | `FEED_TEST_REDIS_ADDR='localhost:6379' go test -C services/feed-service -count=1 ./internal/feed/` |
| DynamoDB tests (`notification-service`, Moto) | `NOTIFICATIONS_TEST_DYNAMODB_ENDPOINT='http://localhost:5000' go test -C services/notification-service -count=1 ./internal/notifications/` |
| Alert rule tests (promtool, Docker) | `scripts/test-alerts.sh` |
| Ansible lint & tests (Docker) | `(cd ansible && ansible-lint) && bash scripts/admin_test.sh && scripts/test-ansible.sh` |
| Helm chart HPA/PDB checks | `bash scripts/test-chart.sh` |
| Poison DLQ demo script tests | `bash scripts/demos/demo-poison-dlq_test.sh` |
| Moto AWS SDK checks | `MOTO_ENDPOINT=http://localhost:5000 go test -C local/moto-check -count=1 -v ./...` |
| Frontend tests & build | `cd frontend && npm test -- --run && npm run build` |
| Local stack & seed | `docker compose up -d --build && ./scripts/seed.sh http://localhost:5173` |
| AWS session up / down / verify | `make up`, `make down`, `make verify-clean` |
| Terraform checks | `terraform fmt -check && terraform validate && tflint` (inside the layer dir) |
| Admin box (after `make up`) | `AWS_PROFILE=quang-son-free-acc make admin`, then the `ssh -o UserKnownHostsFile=~/.ssh/snapshot_known_hosts quang@<ip>` command it prints |
| Kube access | `aws eks update-kubeconfig --name snapshot --region ap-southeast-1` |
| Grafana | local: http://localhost:3000 (no login); EKS: `kubectl -n monitoring port-forward svc/kube-prometheus-stack-grafana 3000:80`, user `admin`, password `terraform -chdir=infra/env output -raw grafana_password` |

## Conventions

- TDD: write the failing test first, watch it fail, then implement.
- Go: small `internal/` packages, interfaces at the consumer, `/healthz` (liveness) vs `/readyz` (readiness), graceful shutdown on SIGTERM.
- APIs: REST/JSON for the browser (port 8080); gRPC between services (port 9090, internal headless ClusterIP only, contracts in `proto/` via buf; served by `post-service` and `user-service`).
- Images: `linux/amd64` for AWS. The Dockerfile cross-compiles with `--platform=$BUILDPLATFORM` and `GOARCH=$TARGETARCH`.
- Terraform: pin module versions (`terraform-aws-modules/vpc ~> 6.7`, `eks ~> 21.29`), S3 backend with `use_lockfile`, short comments explaining *why*.
- Keep teardown clean: no resources that survive `destroy` and collide on the next `apply` (e.g. no custom KMS key or control-plane log group).

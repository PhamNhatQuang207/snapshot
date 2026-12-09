# Snapshot

A mini photo-sharing app (four Go microservices + React) built to learn the DevOps stack used at big tech companies: Terraform, Kubernetes (EKS), GitOps, CI/CD, and AWS.

The app is deliberately small. The interesting part is everything around it: how it is built, shipped, run, and torn down.

## Status

| Milestone | Scope | Status |
|---|---|---|
| **Milestone 1** | Thin slice: `post-service`, React frontend, VPC, EKS, RDS, Secrets Manager, ALB, CloudFront, Helm, Argo CD, GitHub Actions, `make up` / `make down` | ✅ Complete |
| **Milestone 2A** | `user-service`, `feed-service`, internal gRPC (`proto/` + `buf`), headless Kubernetes Services, ElastiCache Redis | ✅ Complete |
| **Milestone 2B** | Event-driven fan-out & notifications: transactional outbox, SNS (`snapshot-events`), SQS + DLQs + `snapshot-audit`, EKS Pod Identity, DynamoDB (`snapshot-notifications`), `notification-service`, Moto local stack | ✅ Complete |
| **Milestone 3** | Cognito authentication: Managed Login v2 (OIDC + PKCE), shared `pkg/auth` JWKS JWT verifier, `/api/me` profile auto-provisioning, `mock-oauth2` local OIDC server, DB migration advisory locks | ✅ Complete |
| **Milestone 4** | Photo uploads & thumbnails: presigned S3 `PUT` URLs (`POST /api/posts/upload-url`), CloudFront `/media/*` OAC, Go thumbnail Lambda (`provided.al2023`, `arm64`) + DLQ (`snapshot-thumbnail-dlq`), local Moto `thumbnail-worker` | ✅ Complete |
| **Milestone 5** | Observability: OpenTelemetry traces/logs/metrics in every service (`pkg/telemetry`), trace context through the outbox and SNS/SQS, OTel Collector, Prometheus, Grafana, Loki, Tempo (locally and on EKS), CloudWatch dashboard via Pod Identity, `SnapshotHighErrorRate` alert | ✅ Complete |
| **Milestone 6** | HPA & Resilience demos: EKS `metrics-server`, `feed-service` HPA (`2–6` pods, omitting `Deployment.spec.replicas` so Argo CD never fights HPA), `PodDisruptionBudget` (`minAvailable: 1`) on all 4 services, repeatable `k6` load / kill-pod / SQS poison-message DLQ demos (`scripts/demos/`) | ✅ Complete |
| **Milestone 7** | Ansible admin box: `t3.micro` bastion in `infra/env` (SSH from the owner's IP only, IAM role with an EKS access entry, RDS reach), Ansible roles `base` / `hardening` / `tools` / `kubeconfig`, AWS dynamic inventory, `make admin`, converge + idempotency test on an Amazon Linux 2023 container in CI; project wrap-up (notes 21–22, final diagram) | ✅ Complete |

**The project is complete.** Every milestone in the [platform design doc](docs/superpowers/specs/2026-10-26-devops-learning-platform-design.md) is built and was proven on AWS. Start with the [demo walkthrough](#demo-walkthrough), [note 21](docs/learn/21-how-prod-would-differ.md) (what production would do differently) and [note 22](docs/learn/22-career-roadmap.md) (what to learn next). **Before 2027-02-17:** [delete the bootstrap layer](#before-the-free-credits-end-2027-02-17).

## How it runs on AWS

```
Browser ──OIDC/PKCE──> Amazon Cognito (User Pool + Managed Login v2) ──> JWT (JWKS public keys)
Browser ──presigned HTTPS PUT──> S3 media bucket (`media/uploads/*`)

Browser ──HTTPS──> CloudFront ─┬─ /*                   → S3 web bucket (React build, private via OAC)
                               ├─ /media/*             → S3 media bucket (uploads & thumbs, private via OAC)
                               └─ /api/*               → ALB (HTTP, CloudFront prefix list only; each Go service verifies JWTs via JWKS)
                                    ├─ /api/posts*         → post-service pods (EKS)  ──> RDS Postgres (`posts` + outbox)
                                    ├─ /api/users*, /api/me → user-service pods (EKS) ──> RDS Postgres (`users`)
                                    ├─ /api/feed*          → feed-service pods (EKS)  ──> ElastiCache Redis
                                    └─ /api/notifications* → notification-service pods ─> DynamoDB (`snapshot-notifications`)

Async & internal paths inside EKS / AWS (pod credentials via EKS Pod Identity, DB/Redis creds via External Secrets):
  S3 media (`media/uploads/*`) ──ObjectCreated──> Lambda `snapshot-thumbnail` ──> `media/thumbs/*.jpg` (on failure ──> SQS `snapshot-thumbnail-dlq`)
  post-service ──outbox relay──┐
                               ├─> SNS `snapshot-events` ─┬─ post.created               ──> SQS `snapshot-feed` (+ DLQ) ──> feed-service
  user-service ──direct────────┘                          ├─ user.followed, post.created ─> SQS `snapshot-notification` (+ DLQ) ──> notification-service
                                                          └─ unfiltered                 ──> SQS `snapshot-audit` (1h, inspect via AWS CLI)
  feed-service ──gRPC (:9090, headless Services)──> user-service (`GetFollowers`) & post-service (`GetPosts`)
  notification-service ──gRPC (:9090, headless)───> user-service (`GetFollowers` on `post.created`)

Admin: laptop ──make admin (Ansible over SSH, owner's IP only)──> admin EC2 (public subnet) ──kubectl/helm──> EKS API, ──psql──> RDS

CI/CD: git push → GitHub Actions (unit/lint/buf, Trivy scan, image → ECR, bump tag in Git) → Argo CD syncs EKS from Git
```

Diagrams (open in a browser, or use [.archify/index.html](.archify/index.html) to switch between them and between English and Vietnamese): the [AWS overview](.archify/architecture-snapshot-final-20261209-205800/snapshot.html) (final architecture, including the admin box and the kept bootstrap layer), [EKS internals](.archify/architecture-eks-internals-20261209-105924/eks-internals.html) (inside the cluster: services, Pod Identity, the monitoring namespace) and the [delivery flow](.archify/workflow-snapshot-delivery-20261026-101243/snapshot-delivery.html) (git push → GitHub Actions → ECR → Argo CD).

## Session routine

Prerequisites: AWS CLI logged in, Terraform ≥ 1.10, kubectl, Helm, Docker, Go 1.27, Node 24 (`nvm`), `jq`, `buf`.

```bash
make bootstrap   # once: state bucket, 4 ECR repos, GitHub CI role (kept)
make up          # start a session: ~15-25 min, prints https://dxxxx.cloudfront.net + seeds demo data
make down        # end a session: destroy infra/env, then verify nothing billable is left
make verify-clean
```

The env costs about $0.32/hour while up (from credits; measured 2026-12-08 with 3 spot nodes, spot prices vary). Always `make down` when you stop. See [note 08](docs/learn/08-session-routine.md) and [note 09](docs/learn/09-teardown.md).

## Demo walkthrough

A 10–15 minute tour for an interview or a portfolio video. Start `make up` ~25 minutes before.

| # | Do | Say |
|---|---|---|
| 1 | `AWS_PROFILE=quang-son-free-acc make up` (already done), show the printed CloudFront URL | "One command builds ~175 AWS resources from Terraform: VPC, EKS, RDS, Redis, SNS/SQS, Cognito, CloudFront, Argo CD and monitoring. It's destroyed after every session." |
| 2 | Open the app: log in as `alice`, post a photo; log in as `bob` in a private window, see it in the feed and the notification | "Login is Cognito OIDC with PKCE. The photo goes straight to S3 through a presigned URL, and a Go Lambda makes the thumbnail. The post event fans out through SNS to two SQS queues." |
| 3 | Argo CD UI (port-forward, see [Releasing](#releasing)): the app-of-apps, all `Synced / Healthy` | "Git is the source of truth: CI builds and scans the image, pushes it to ECR, and commits the new tag. Argo CD deploys it. Nobody runs `kubectl apply`." |
| 4 | Grafana (see [Observability](#observability)): *Snapshot services* dashboard, then the trace of the post from step 2 | "OpenTelemetry in every service: one trace follows the request through the outbox, SNS, SQS, gRPC and Redis, and links to its logs." |
| 5 | `scripts/demos/demo-hpa.sh`, watch pods scale `2 → 6 → 2` | "HPA scales the hot read path on CPU. The chart leaves out `replicas` so Argo CD doesn't fight the autoscaler." |
| 6 | `scripts/demos/demo-kill-pod.sh` | "I kill a pod under load and k6 shows 0 % failed requests: preStop delay, ALB readiness gates and a PodDisruptionBudget." |
| 7 | `scripts/demos/demo-poison-dlq.sh` | "A malformed message fails 5 times, then SQS moves it to the dead-letter queue, so healthy events keep flowing." |
| 8 | `make admin` (second run shows `changed=0`), the `ssh` command it prints, `kubectl -n snapshot get pods`, `psql … -c 'select 1'` | "Ansible hardens a bastion and installs the tools; the inventory finds it by AWS tag. Its IAM role is on the EKS access list, so no keys are copied." |
| 9 | `make down`, then `make verify-clean` prints `clean: nothing billable left` | "Teardown is part of the design: no leftovers, and the next `make up` starts clean." |

Close with [note 21](docs/learn/21-how-prod-would-differ.md): the shortcuts taken and what production would do instead.

## Repository layout

```
proto/                   Protobuf contracts (`snapshot.proto`) linted/generated via buf
gen/go/                  Generated Go gRPC stubs (`make proto`)
pkg/auth/                Shared Go OIDC/JWT verifier (JWKS) & `authtest` test helper
pkg/telemetry/           Shared Go OpenTelemetry setup: traces & logs → OTLP, metrics on :9464, trace context through outbox/SNS/SQS
events/                  Shared JSON event contracts (`post-created.json`, `user-followed.json`)
services/post-service/   Posts HTTP API + gRPC (`GetPosts`), Postgres + transactional outbox → SNS
services/user-service/   Users & follows HTTP API (`/api/me`, `/api/users*`) + gRPC (`GetFollowers`), Postgres → direct SNS
services/feed-service/   Home feed HTTP API + SQS consumer (`snapshot-feed`) + gRPC clients → Redis
services/notification-service/  Notifications HTTP API + SQS consumer (`snapshot-notification`) + gRPC client → DynamoDB
lambdas/thumbnail/       Pure-Go image resizer: AWS Lambda (`provided.al2023`, `arm64`) + local Moto SQS worker
frontend/                React 19 + Vite + TypeScript UI (Home Feed, All Posts, Notifications, OIDC login)
local/                   `aws-setup.sh` (Moto setup), `moto-check/`, `mock-oauth2/` (local OIDC server), `auth-check.sh`
infra/bootstrap/         Terraform, created once and kept: state bucket, 4 ECR repos, GitHub OIDC role
infra/env/               Terraform, created and destroyed each session: VPC, EKS, RDS, Redis, SNS/SQS/DynamoDB, S3 media + thumbnail Lambda, Pod Identity, Cognito, ALB, CloudFront, Argo CD, observability stack, admin EC2 box
ansible/                 Ansible playbook for the admin box: roles base, hardening, tools, kubeconfig; AWS dynamic inventory; local test container
observability/           Shared by docker-compose & EKS: OTel Collector pipeline, Prometheus config + alert rules, Tempo config, Grafana dashboards
deploy/charts/service/   Shared Helm chart for every Go service
deploy/values/           Per-service values (CI bumps image.tag here; Argo CD deploys it)
deploy/platform/         Cluster-wide objects (`ClusterSecretStore`), synced by Argo CD
scripts/                 `up.sh`, `seed.sh`, `verify-clean.sh`, `build-thumbnail-lambda.sh`, `fixtures/`, `push-image.sh`, `deploy-frontend.sh`, `test-alerts.sh`, `test-chart.sh`, `admin.sh`, `test-ansible.sh`, `demos/`
.github/workflows/       CI/CD: post-service, user-service, feed-service, notification-service, thumbnail-lambda, proto, frontend, terraform, ansible
infra/probes/eks/        Throwaway probe that proved EKS works on this account
docs/learn/              Learning notes 00–22, one per topic
docs/superpowers/        Design specs and implementation plans
.archify/                HTML diagrams (EN + VI): final AWS overview, EKS internals, CI/CD delivery flow
```

## Run locally

Requirements: Docker, Go 1.27, Node 24 (`nvm use` in `frontend/`).

```bash
# Postgres (port 5433) + Redis (6379) + Moto (5000) + aws-setup + mock-oauth2 (8090) + all 4 Go services (8080-8083) + thumbnail-worker
# + otel-collector, tempo, loki, prometheus (9091), grafana (3000)
docker compose up -d --build

# Seed demo users (Alice, Bob via /api/me), follow, 5 posts (2 with photos), and wait for feed + notification + thumbnail delivery
./scripts/seed.sh http://localhost:5173

# Frontend dev server (proxies /api/posts -> 8080, /api/users -> 8081, /api/feed -> 8082, /api/notifications -> 8083, /media -> Moto)
cd frontend && npm install && npm run dev
```

Open the URL Vite prints to view Home Feed, All Posts, and Notifications. Note: Moto keeps state in memory, so if you restart `moto`, stop publishers (`post-service`, `user-service`), run `docker compose run --rm aws-setup`, and start them again.

## Tests

```bash
# Shared Go auth module (JWKS / JWT verifier)
(cd pkg/auth && go vet ./... && go test -race ./...)

# Shared Go telemetry module (OpenTelemetry setup, trace context propagation)
(cd pkg/telemetry && go vet ./... && go test -race ./...)

# Alert rule unit tests (promtool in Docker)
scripts/test-alerts.sh

# Thumbnail Lambda unit & worker tests
(cd lambdas/thumbnail && go vet ./... && go test -race ./...)

# Go unit tests across all four services
for svc in post-service user-service feed-service notification-service; do
  (cd "services/$svc" && go vet ./... && go test ./...)
done

# Go integration tests against local Postgres, Redis, and Moto
docker compose up -d --wait postgres redis moto
docker compose exec -T postgres psql -U app -d snapshot -c 'CREATE DATABASE snapshot_test'  # once

POSTS_TEST_DATABASE_URL='postgres://app:local@localhost:5433/snapshot_test?sslmode=disable' \
  go test -C services/post-service -count=1 ./internal/posts/

USERS_TEST_DATABASE_URL='postgres://app:local@localhost:5433/snapshot_test?sslmode=disable' \
  go test -C services/user-service -count=1 ./internal/users/

FEED_TEST_REDIS_ADDR='localhost:6379' \
  go test -C services/feed-service -count=1 ./internal/feed/

NOTIFICATIONS_TEST_DYNAMODB_ENDPOINT='http://localhost:5000' \
  go test -C services/notification-service -count=1 ./internal/notifications/

# Moto AWS SDK behaviour check (SNS filter/raw delivery, long poll, DLQ after 5 tries, DynamoDB query)
MOTO_ENDPOINT=http://localhost:5000 go test -C local/moto-check -count=1 -v ./...

# Frontend unit & component tests + production build
cd frontend && npm test -- --run && npm run build

# Verify clean AWS check script logic
bash scripts/verify-clean_test.sh

# Ansible: lint, make admin script checks, and converge + idempotency on an Amazon Linux 2023 container
(cd ansible && ansible-lint) && bash scripts/admin_test.sh && scripts/test-ansible.sh

# Helm chart HPA/PDB checks + poison-DLQ demo script tests
bash scripts/test-chart.sh
bash scripts/demos/demo-poison-dlq_test.sh
```

## HPA & Resilience demos

All three resilience drills live in `scripts/demos/` (running Dockerized `grafana/k6:2.4.0` or AWS CLI against live EKS + CloudFront, or locally):

- **HPA scale-out & scale-in (`scripts/demos/demo-hpa.sh`):** ramps `k6` traffic against `GET /api/feed` (`MODE=hpa`), scaling `feed-service` from `2` up to `6` pods without Argo CD reverting `spec.replicas`, then shrinks back to `2` once idle (`60s` stabilization window).
- **Zero-downtime pod kill (`scripts/demos/demo-kill-pod.sh`):** deletes a live `feed-service` pod under steady traffic (`MODE=steady`) and asserts `0%` failed requests (`preStop: sleep 10`, ALB readiness gate, 2 replicas), while checking `PodDisruptionBudget` (`minAvailable: 1`) across all four services.
- **Poison message → DLQ (`scripts/demos/demo-poison-dlq.sh`):** sends one malformed JSON message to `snapshot-feed`, waits for 5 failed attempts to isolate it in `snapshot-feed-dlq`, and deletes it afterwards so the DLQ returns to `0`.

Details and live AWS results: [note 19](docs/learn/19-hpa-and-resilience.md).

## Admin box (Ansible)

`make up` also creates a small **admin EC2 box** (`t3.micro`, public subnet, SSH only from your current IP). **Ansible**, run from your laptop, turns it into a hardened jump host with `kubectl`, `helm`, the AWS CLI and `psql`, so you can reach EKS and the private RDS database from inside the VPC. Details: [note 20](docs/learn/20-ansible.md).

```bash
# Once per laptop: Ansible in its own Python environment (uv or pipx), plus boto3 for the AWS inventory
uv tool install ansible-core==2.22.1 --with boto3 --with botocore
uv tool install ansible-lint==26.11.1

# Each session, after make up
AWS_PROFILE=quang-son-free-acc make admin              # finds the box by its AWS tags; run it again: changed=0
ssh -o UserKnownHostsFile=~/.ssh/snapshot_known_hosts quang@$(terraform -chdir=infra/env output -raw admin_public_ip)   # make admin prints this
#   on the box: kubectl -n snapshot get pods · helm list -A
#   psql "$(aws secretsmanager get-secret-value --secret-id snapshot/post-service/db --query SecretString --output text | jq -r .DATABASE_URL)"

# Free local test (no AWS): runs the playbook twice on an Amazon Linux 2023 container
scripts/test-ansible.sh
```

## Observability

Every service sends **traces and logs** over OTLP to an OpenTelemetry Collector, which forwards them to **Tempo** (traces) and **Loki** (logs). **Prometheus** scrapes each service's metrics on port 9464. **Grafana** shows all three, linked by `trace_id`. On EKS it also shows **CloudWatch** (RDS, SQS, Lambda). The same config files are used locally and on EKS. Details: [note 18](docs/learn/18-observability.md).

**Open Grafana**

- Locally: `docker compose up -d --build`, then http://localhost:3000 (no login). Prometheus is at http://localhost:9091.
- On EKS (after `make up`): `kubectl -n monitoring port-forward svc/kube-prometheus-stack-grafana 3000:80`, then http://localhost:3000, user `admin`, password `terraform -chdir=infra/env output -raw grafana_password`. Nothing is public: the tunnel uses your own AWS login.

**A short tour**

1. **Dashboards → Snapshot → Snapshot services** ("is the app healthy?"): requests per second, **5xx share** (the alert fires above 5 % for 2 minutes), p95 latency, requests by route and status, gRPC calls between services, SNS/SQS events handled, memory per pod. Use the **Service** dropdown to focus on one service.
2. **Dashboards → Snapshot → Snapshot AWS** (EKS only, "are the AWS-managed parts OK?"): RDS CPU and connections, SQS messages waiting, dead-letter queues (should stay 0), thumbnail Lambda invocations/errors/duration. CloudWatch data lags by 1–5 minutes.
3. **Follow one request:** create a post in the app, then **Explore → Tempo → Search**, Service name `post-service`, and open the newest `POST /api/posts` trace. It runs post-service → SNS → feed-service and notification-service → user-service (gRPC) → Redis and DynamoDB. **Logs for this trace** jumps to its log lines in Loki.
4. **Logs:** **Explore → Loki**, e.g. `{service_name="feed-service"}`, or `{service_name="feed-service"} |= "error"`. Lines with a `trace_id` link back to their trace.
5. **Alerts:** **Alerting → Alert rules** (or Prometheus `/alerts`): `SnapshotHighErrorRate`. To see it fire on EKS, pause Argo CD auto-sync for `post-service`, scale it to 0, and keep loading the home feed for ~3 minutes (steps in [note 18](docs/learn/18-observability.md#the-aws-proof-session-2026-12-08)).

## AWS

Region `ap-southeast-1`. The account is on the AWS **Free plan** with promotional credits, so:

- Only free-tier-eligible EC2 types launch. EKS nodes are `c7i-flex.large` / `m7i-flex.large` spot.
- The `env` layer costs about $0.32/hour while running: `make up` at the start of a session, **`make down` at the end**. `terraform -chdir=infra/env output cloudfront_domain` prints the app's URL (it changes every `make up`).

`infra/bootstrap` stays up permanently and costs pennies (S3 state bucket, 4 ECR repositories with stored images, GitHub OIDC role). Never commit Terraform plan or state files: they contain secrets.

## Before the free credits end (2027-02-17)

`make down` removes everything billable from a session, but the **bootstrap layer stays**: the S3 state bucket, the 4 ECR repositories with their images, and the GitHub OIDC provider + `snapshot-github-actions` role. It costs pennies, but nothing should be left when the Free-plan credits run out. The bootstrap state is stored inside the bucket it creates, so delete these with the AWS CLI instead of `terraform destroy`:

```bash
export AWS_PROFILE=quang-son-free-acc AWS_REGION=ap-southeast-1
make verify-clean    # the env layer must already be gone (run make down first if not)
account="$(aws sts get-caller-identity --query Account --output text)"

# 1. ECR: the repositories and all their images
for r in post-service user-service feed-service notification-service; do
  aws ecr delete-repository --repository-name "$r" --force
done

# 2. GitHub CI access: the role, its inline policy, and the OIDC provider
aws iam delete-role-policy --role-name snapshot-github-actions --policy-name snapshot-ci
aws iam delete-role --role-name snapshot-github-actions
aws iam delete-open-id-connect-provider \
  --open-id-connect-provider-arn "arn:aws:iam::$account:oidc-provider/token.actions.githubusercontent.com"

# 3. State bucket: it's versioned, so delete every version and delete marker, then the bucket
#    (repeat a delete-objects line if it reports 1000 objects; skip one that has nothing to delete)
b="snapshot-tfstate-$account"
aws s3api delete-objects --bucket "$b" --delete "$(aws s3api list-object-versions --bucket "$b" --query '{Objects: Versions[].{Key: Key, VersionId: VersionId}}' --output json)"
aws s3api delete-objects --bucket "$b" --delete "$(aws s3api list-object-versions --bucket "$b" --query '{Objects: DeleteMarkers[].{Key: Key, VersionId: VersionId}}' --output json)"
aws s3api delete-bucket --bucket "$b"

# 4. GitHub: the deploy workflows (images and website) would now fail on every push to main, so turn them off (or archive the repo)
for w in post-service user-service feed-service notification-service frontend; do
  gh workflow disable "$w.yml" --repo PhamNhatQuang207/snapshot
done
```

Then check the **Billing and Cost Management** console shows no running charges, and run `make verify-clean` once more.

## Releasing

- **Automatic:** push to `main`. GitHub Actions runs path-filtered workflows for each changed Go service (`post-service`, `user-service`, `feed-service`, `notification-service`), `thumbnail-lambda`, `proto` (`buf lint`/`breaking` and generated-code freshness), `terraform` (`fmt`, `validate`, `tflint`), and `frontend`. Each service workflow runs tests, scans the image with Trivy, pushes it to ECR, and commits the new SHA tag to `deploy/values/<service>.yaml` so Argo CD rolls it out. When the env is down, the tags still update in Git and deploy on the next `make up`.
- **Manual image:** `make push SERVICE=<service>` (e.g. `post-service`, `user-service`, `feed-service`, `notification-service`) builds and pushes an image tagged with the current commit.
- AWS access from CI uses GitHub OIDC (no stored keys), limited to `main` of this repo.
- **Argo CD UI:** `kubectl -n argocd port-forward svc/argo-cd-argocd-server 8080:443`, user `admin`, password from `kubectl -n argocd get secret argocd-initial-admin-secret -o jsonpath='{.data.password}' | base64 -d`.

## Learning notes

- [00 · Project overview](docs/learn/00-overview.md)
- [01 · Go microservice and containers](docs/learn/01-go-microservice-and-containers.md)
- [02 · Terraform basics and state](docs/learn/02-terraform-basics-and-state.md)
- [03 · VPC and EKS](docs/learn/03-vpc-and-eks.md)
- [04 · RDS, secrets and cluster add-ons](docs/learn/04-rds-secrets-and-addons.md)
- [05 · CloudFront, ALB and the web bucket](docs/learn/05-edge-cloudfront-alb.md)
- [06 · Helm and Argo CD](docs/learn/06-helm-and-argocd.md)
- [07 · CI/CD with GitHub Actions](docs/learn/07-ci-cd-github-actions.md)
- [08 · Session routine](docs/learn/08-session-routine.md)
- [09 · Teardown](docs/learn/09-teardown.md)
- [10 · Protobuf, gRPC, and Buf](docs/learn/10-protobuf-grpc-and-buf.md)
- [11 · Redis and Feed Fan-Out](docs/learn/11-redis-and-feed-fanout.md)
- [12 · gRPC Load Balancing on Kubernetes and AWS ElastiCache Redis](docs/learn/12-grpc-on-kubernetes-and-elasticache.md)
- [13 · Events, the Outbox and Dead-Letter Queues](docs/learn/13-events-outbox-and-dlq.md)
- [14 · EKS Pod Identity: AWS Permissions Without Keys](docs/learn/14-pod-identity.md)
- [15 · DynamoDB and SNS Fan-Out](docs/learn/15-dynamodb-and-sns-fanout.md)
- [16 · Cognito, OIDC and JWT checks](docs/learn/16-cognito-and-jwt.md)
- [17 · S3 presigned uploads and thumbnail Lambda](docs/learn/17-s3-presigned-uploads-and-lambda.md)
- [18 · Observability: metrics, logs and traces](docs/learn/18-observability.md)
- [19 · HPA and resilience demos](docs/learn/19-hpa-and-resilience.md)
- [20 · Ansible and the admin box](docs/learn/20-ansible.md)
- [21 · How production would differ](docs/learn/21-how-prod-would-differ.md)
- [22 · Career roadmap](docs/learn/22-career-roadmap.md)

Specs: [Platform design](docs/superpowers/specs/2026-10-26-devops-learning-platform-design.md) ·
[Milestone 2B events & notifications](docs/superpowers/specs/2026-12-01-milestone-2b-events-notifications-design.md) ·
[Milestone 3 Cognito auth](docs/superpowers/specs/2026-12-02-milestone-3-cognito-auth-design.md) ·
[Milestone 4 photo uploads](docs/superpowers/specs/2026-12-04-milestone-4-photo-uploads-design.md) ·
[Milestone 5 observability](docs/superpowers/specs/2026-12-07-milestone-5-observability-design.md) ·
[Milestone 6 HPA & resilience](docs/superpowers/specs/2026-12-09-milestone-6-hpa-resilience-design.md) ·
Plans: [Milestone 1](docs/superpowers/plans/2026-10-26-milestone-1-thin-slice.md) ·
[Milestone 2A](docs/superpowers/plans/2026-11-29-milestone-2a-grpc-redis.md) ·
[Milestone 2B](docs/superpowers/plans/2026-12-01-milestone-2b-events-notifications.md) ·
[Milestone 3](docs/superpowers/plans/2026-12-02-milestone-3-cognito-auth.md) ·
[Milestone 4](docs/superpowers/plans/2026-12-04-milestone-4-photo-uploads.md) ·
[Milestone 5](docs/superpowers/plans/2026-12-07-milestone-5-observability.md) ·
[Milestone 6](docs/superpowers/plans/2026-12-09-milestone-6-hpa-resilience.md)

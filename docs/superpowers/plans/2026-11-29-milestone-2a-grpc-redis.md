# Milestone 2A: Multi-service, gRPC & Redis Implementation Plan

> **For agentic workers:** Follow the repository's one-step-at-a-time workflow (`CLAUDE.md`). Build and verify the full stack locally with Docker Compose before touching AWS. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Expand Snapshot from one service (`post-service`) to three cooperating Go microservices (`user-service`, `post-service`, `feed-service`) backed by Postgres (separate schemas `users` and `posts`) and Redis, communicating internally via gRPC (Protobuf managed by `buf`) while keeping REST/JSON for browser-facing `/api/*`. Build and verify the full stack locally with Docker Compose first before deploying to AWS (ElastiCache Redis + EKS headless Service for gRPC load balancing) to save AWS Free Plan credits.

**Architecture:**
- **Dual-port services:** Port `8080` serves REST/JSON (public behind ALB/CloudFront) and port `9090` serves gRPC (internal ClusterIP / Headless Service only, never exposed on ALB or CloudFront).
- **Shared Protobuf contracts (`proto/`):** `snapshot/user/v1/user.proto` (`GetFollowers`) and `snapshot/post/v1/post.proto` (`GetPosts`), linted and breaking-checked with `buf`, generating shared Go code consumed by all services.
- **`user-service`:** Owns the `users` Postgres schema (`users.users`, `users.follows`), exposes REST (`POST /api/users`, `GET /api/users/{id}`, `POST /api/users/{id}/follow`, `DELETE /api/users/{id}/follow`) plus gRPC `GetFollowers` and the standard gRPC Health service.
- **`post-service`:** Upgraded with `author_id` (backward-compatible) plus gRPC `GetPosts` (batch hydration) and the standard gRPC Health service.
- **`feed-service`:** Owns Redis per-user capped feed lists (`feed:<user_id>`), exposes REST `GET /api/feed?user_id=...` (reads post IDs from Redis, hydrates via gRPC `post-service.GetPosts` with context deadlines and `round_robin`), plus a temporary Milestone-2A fan-out trigger (calls `user-service.GetFollowers` over gRPC and writes to Redis) clearly marked to be replaced by SNS/SQS in Milestone 2B.

**Tech Stack:** Go 1.27, `google.golang.org/grpc`, Protobuf + `buf`, `github.com/redis/go-redis/v9`, `pgx/v5`, Docker Compose (Postgres 17 + Redis 7), React + Vite, Terraform (ElastiCache Redis + ECR repos + ALB path routing), Helm (gRPC port + Headless Service + native K8s `grpc` probe), Argo CD, GitHub Actions.

**Spec:** `docs/superpowers/specs/2026-10-26-devops-learning-platform-design.md`

---

## Global Constraints

- Region `ap-southeast-1`. All AWS resources tagged `project=snapshot` plus `layer=bootstrap` or `layer=env` (via provider `default_tags`).
- AWS account is on the **Free account plan**, ending 2027-02-17. Only free-tier-eligible instance types launch (including ElastiCache `cache.t3.micro` or `cache.t4g.micro`). Never create AWS Organizations or Control Tower.
- No long-lived AWS keys in the repo or in GitHub; CI uses GitHub OIDC.
- Repeatable teardown: every `env` resource must survive an `up -> down -> up` cycle with the same names (including ElastiCache replication/cache clusters and subnet groups).
- One step at a time (`CLAUDE.md`): explain what is about to happen, run only that step, show results, and pause for questions.
- Every task that introduces a new tool/concept writes a learning note in `docs/learn/NN-<topic>.md` with the exact headings: `## What it is`, `## Why big tech uses it`, `## How it's wired here`, `## Interview talking points`, `## How to tear down`.

## Review Focus

1. **gRPC resilience:** Every gRPC call must set a context deadline and map errors to proper gRPC status codes.
2. **Kubernetes gRPC load balancing:** A plain ClusterIP Service balances per TCP connection, sticking HTTP/2 gRPC traffic to a single pod; fix with a Headless Service (`clusterIP: None`) + client-side `dns:///...` with `round_robin`.
3. **Local-first verification:** Verify the full multi-service + gRPC + Redis + React flow locally via Docker Compose before running `terraform apply` or `make up`.
4. **Backward compatibility & clean teardown:** Existing `post-service` tests remain green; AWS `up -> down -> up` teardown leaves zero billable resources (including ElastiCache).

---

## Tasks

- [x] **Task 1: Local tooling check (`go`, `buf`) & existing `post-service` test verification**
  - Install `go` (1.27.4) and `buf` (1.75.0) locally via Homebrew.
  - Run `go test -v ./...` in `services/post-service` to verify the Go toolchain and existing baseline tests pass.
  - Write this Milestone 2A plan file.

- [x] **Task 2: Protobuf contracts (`proto/`), `buf` codegen, CI check, and learning note**
  - Define `proto/snapshot/user/v1/user.proto` (`GetFollowers`) and `proto/snapshot/post/v1/post.proto` (`GetPosts`).
  - Configure `buf.yaml` and `buf.gen.yaml` to generate Go code and verify with `buf lint` and `buf generate`.
  - Add `.github/workflows/proto.yml` (`buf lint`, `buf breaking`, and generated-code freshness check).
  - Write `docs/learn/10-protobuf-grpc-and-buf.md`.

- [x] **Task 3: `user-service` (REST + gRPC `GetFollowers` + Postgres `users` schema)**
  - Implement `services/user-service` with Postgres schema `users` (`users.users`, `users.follows`).
  - Expose REST on `:8080` (`GET /healthz`, `GET /readyz`, `POST /api/users`, `GET /api/users/{id}`, `POST /api/users/{id}/follow`, `DELETE /api/users/{id}/follow`).
  - Expose gRPC on `:9090` (`UserService.GetFollowers` + standard gRPC Health service).
  - Add unit tests, integration test, and multi-stage distroless `Dockerfile`.

- [x] **Task 4: Upgrade `post-service` (`author_id` + gRPC `GetPosts` + gRPC health)**
  - Extend `posts.posts` schema and HTTP API to support `author_id` while staying backward-compatible with existing tests.
  - Expose gRPC server on `:9090` implementing `PostService.GetPosts` (batch hydrate by post IDs) and standard gRPC Health service.
  - Update unit tests and `Dockerfile` (expose `8080` and `9090`).

- [ ] **Task 5: `feed-service` (Redis + gRPC clients + temporary fan-out trigger + learning note)**
  - Implement `services/feed-service` backed by Redis (`feed:<user_id>` capped list).
  - Expose REST on `:8080` (`GET /healthz`, `GET /readyz`, `GET /api/feed?user_id=...`) that reads post IDs from Redis and batch-hydrates via gRPC `post-service.GetPosts` with deadline & `round_robin`.
  - Include temporary Milestone-2A fan-out endpoint (`POST /internal/fanout` or `POST /api/feed/fanout`) calling `user-service.GetFollowers` over gRPC and writing to Redis (to be replaced by SNS/SQS in Milestone 2B).
  - Add unit tests, `Dockerfile`, and write `docs/learn/11-redis-and-feed-fanout.md`.

- [ ] **Task 6: Local full-stack Docker Compose + React UI update + end-to-end verification**
  - Update `docker-compose.yml` to run Postgres 17, Redis 7, `user-service`, `post-service`, and `feed-service`.
  - Update `frontend/` minimally to create/switch users, follow/unfollow, post with `author_id`, and view Home Feed; run `npm test`.
  - Verify full local end-to-end flow: create 2 users -> follow -> create post -> verify post appears in follower's feed via gRPC + Redis.

- [ ] **Task 7: AWS deployment (ElastiCache Redis + EKS Headless Service + CI/CD + learning note)**
  - Update `infra/bootstrap` (ECR repos for `user-service` and `feed-service`) and `infra/env` (ElastiCache Redis, ALB path routing for `/api/users*` and `/api/feed*`, Secrets Manager / Argo CD apps).
  - Update `deploy/charts/service` to support dual-port (`8080` HTTP + `9090` gRPC), Headless Service (`clusterIP: None`) for gRPC `round_robin`, and native Kubernetes `grpc` probes.
  - Add GitHub Actions workflows for `user-service` and `feed-service`.
  - Verify `make up`, test end-to-end on CloudFront, run `make down` and `make verify-clean`, and write `docs/learn/12-grpc-on-kubernetes-and-elasticache.md`.

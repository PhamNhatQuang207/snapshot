# 12 · gRPC Load Balancing on Kubernetes and AWS ElastiCache Redis

## What it is

- **Kubernetes Headless Service (`clusterIP: None`):** A Service with no virtual ClusterIP. Querying its DNS name (`<service>.<ns>.svc.cluster.local`) returns every healthy Pod IP directly from CoreDNS instead of a single virtual IP handled by `kube-proxy`.
- **Native Kubernetes gRPC probes (`grpc.health.v1.Health`):** Built-in kubelet liveness and readiness checks that speak the standard gRPC health protocol directly to port `9090`, without needing an HTTP endpoint on the gRPC port.
- **AWS ElastiCache for Redis:** Managed, in-memory Redis running inside the VPC's private subnets with encryption at rest and TLS encryption in transit.

## Why big tech uses it

- **gRPC + HTTP/2 connection pinning:** Unlike HTTP/1.1, gRPC multiplexes many RPCs over a single long-lived HTTP/2 TCP connection. A regular `ClusterIP` Service balances per TCP connection at the L4 `kube-proxy` layer, so once `feed-service` opens a connection to one Pod IP, every future RPC sticks to that same Pod even when horizontal autoscaling adds replicas.
- **Client-side `round_robin` vs L7 proxy:** Two main fixes exist: (1) deploy a Headless Service + client-side `dns:///...` resolver with `round_robin` so the gRPC client opens a subchannel to every Pod IP, or (2) insert an L7 Envoy/service-mesh proxy. Client-side balancing with a Headless Service solves the problem with zero sidecar memory/latency overhead.
- **TLS + private networking for cache:** ElastiCache sits in private subnets behind a Security Group allowing port `6379` only from EKS worker nodes, with TLS (`transit_encryption_enabled = true`) so feed timelines are encrypted in transit and never exposed to the public internet.

## How it's wired here

- **Shared Helm chart (`deploy/charts/service`):**
  - Dual-port Pods (`8080` HTTP REST for ALB + `9090` internal gRPC) when `grpc.enabled: true`.
  - Renders `<release>-grpc` as a Headless Service (`clusterIP: None`, port `9090`, `appProtocol: grpc`).
  - Uses native Kubernetes `grpc` probes when `grpc.probe: true`: liveness checks the default service (`""`), while readiness checks `service: readiness` (which pings Postgres before CoreDNS and kubelet expose the Pod IP).
  - ALB still checks HTTP `:8080/readyz` via `TargetGroupBinding`, so an unhealthy DB removes the Pod from both ALB traffic and gRPC DNS simultaneously.
- **`feed-service` gRPC clients (`deploy/values/feed-service.yaml`):** Connect to `dns:///user-service-grpc.snapshot.svc.cluster.local:9090` and `dns:///post-service-grpc.snapshot.svc.cluster.local:9090` using `grpc.WithDefaultServiceConfig('{"loadBalancingConfig":[{"round_robin":{}}]}')`.
- **ElastiCache & Secrets (`infra/env/data.tf`):** Single-node `cache.t3.micro` Redis `7.1` (Free Plan eligible, `snapshot_retention_limit = 0`), endpoint injected via AWS Secrets Manager (`snapshot/feed-service/redis`) -> External Secrets -> `REDIS_ADDR` + `REDIS_TLS=true`.
- **Real-world EKS Terraform lessons wired into `infra/env/addons.tf`:**
  - `external_secrets` sets `timeout = 600` and `cleanup_on_fail = true` so a slow `ghcr.io` image pull (>5 min) does not strand a `failed` Helm release outside Terraform state.
  - `lb_controller` declares `depends_on = [module.vpc]` so Terraform keeps the NAT Gateway and Internet Gateway alive until `argocd_apps` and controllers finish clearing AWS finalizers (`TargetGroupBinding`) on `terraform destroy`.
  - GitHub Actions release jobs retry git tag-bump pushes up to 3 times so concurrent releases never collide on `main`.

## Interview talking points

- "Why did you use a Headless Service for gRPC instead of a standard ClusterIP?" — Because gRPC uses multiplexed HTTP/2 connections; `kube-proxy` only balances TCP connection setup, pinning all traffic to one pod. `clusterIP: None` returns all pod IPs from CoreDNS so gRPC's client-side `round_robin` balances per RPC.
- "How does Kubernetes know whether a gRPC Pod is healthy?" — `post-service` and `user-service` implement `grpc.health.v1.Health` with separate liveness (`""`) and DB-backed `"readiness"` checks wired to native K8s `grpc` probes, while ALB independently checks HTTP `/readyz`.
- "Why does Terraform destroy order matter when running controllers like AWS LB Controller inside private EKS subnets?" — If Terraform tears down the VPC NAT Gateway in parallel with `argocd_apps`, the in-cluster controller loses AWS API reachability and cannot clear `TargetGroupBinding` finalizers, deadlocking `terraform destroy`.

## How to tear down

- Run `AWS_PROFILE=quang-son-free-acc make down` to destroy the entire `infra/env` stack (including the ElastiCache `replication_group` and subnet group) and automatically run `scripts/verify-clean.sh`.
- `verify-clean.sh` explicitly checks `aws elasticache describe-replication-groups` and `describe-cache-clusters` alongside EKS, NAT, EIPs, ALB, RDS, EC2, unattached EBS volumes, and CloudFront so it prints `clean: nothing billable left`.

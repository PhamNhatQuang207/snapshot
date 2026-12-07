# Milestone 5: Observability (metrics, logs, traces) — design

Date: 2026-12-07. Status: draft for owner approval.
Parent spec (binding): `2026-10-26-devops-learning-platform-design.md` §2 ("metrics, logs, and distributed tracing across all four services"), §6 ("kube-prometheus-stack (Prometheus + Grafana), Loki for logs, OpenTelemetry SDK in each Go service → OTel collector → Tempo for traces; Grafana as the single pane. CloudWatch for AWS-managed services (RDS, Lambda, SQS). At least one dashboard and one alert rule.") and §8 (cost honesty: measure the real hourly cost after bring-up).
Agreed order of remaining milestones: **observability (this)** → HPA and resilience demos → Ansible.

## 1. Intent

Snapshot has four Go services that talk over REST, gRPC and SNS → SQS. When something is slow or broken today, the only tool is `kubectl logs` on one pod at a time. This milestone adds the three "signals" big-tech teams use to understand a running system, all viewed in one Grafana:

- **Metrics** (Prometheus): numbers over time. How many requests, how many fail, how slow (the "RED" method: Rate, Errors, Duration).
- **Logs** (Loki): what each service said, searchable across all pods, each line tagged with the trace it belongs to.
- **Traces** (Tempo): the path of one request across services. The headline demo is one trace that follows a new post from the HTTP request in `post-service`, through the outbox and SNS, into both SQS consumers (`feed-service` and `notification-service`) and their downstream gRPC, Redis and DynamoDB calls.

Why: the owner is learning DevOps for interviews. "How would you debug a slow request across microservices?" and "how does trace context cross an async queue?" are standard questions, and being able to show a real cross-service trace, a dashboard and a firing alert is strong evidence.

## 2. Decisions made with the owner

| # | Decision | Choice |
|---|---|---|
| D1 | How far traces follow a request | **Through events too** (owner: "your pick", my recommendation). Trace context crosses gRPC automatically and is carried by hand across the outbox and SNS → SQS, so one trace shows the whole fan-out. |
| D2 | Where the stack runs | **Approach A (owner: "your pick")**: self-hosted in the EKS cluster as the parent spec says, **plus** the same stack in `docker-compose`, so the owner can explore Grafana for free and only spend AWS credits to prove it on EKS. |

## 3. Approaches considered

- **A. Self-hosted in-cluster stack + same stack in docker-compose (chosen).** Prometheus, Grafana, Loki, Tempo and an OpenTelemetry Collector, installed on EKS by Terraform `helm_release` like Argo CD and the LB controller; the same images run locally. Matches the binding spec; what most companies run; free to learn locally.
- **B. AWS managed (Managed Prometheus, Managed Grafana, X-Ray, CloudWatch Logs).** Less to operate, but Managed Grafana needs IAM Identity Center (too close to the forbidden Organizations upgrade), bills per user and per metric, and contradicts the binding spec. Dropped.
- **C. A without the local stack.** Slightly less work, but every minute of exploring Grafana costs AWS credits. Dropped.

## 4. Goals

1. **Shared telemetry module `pkg/telemetry`** (its own Go module, like `pkg/auth`), used by all four services. It owns:
   - OpenTelemetry SDK setup for traces, metrics and logs, configured by the **standard `OTEL_*` environment variables** (`OTEL_SERVICE_NAME`, `OTEL_EXPORTER_OTLP_ENDPOINT`, …). With no endpoint set, traces and logs are not exported (no-op), so unit tests and running without a collector keep working. Returns a shutdown function that flushes on SIGTERM inside the existing 20-second limit.
   - W3C `traceparent` propagation.
   - A `slog` logger that writes JSON to stdout **and** to the OTel logs bridge (Go's `slog.NewMultiHandler`), so `kubectl logs` keeps working and every log line written with a request context carries `trace_id` / `span_id`.
   - Small helpers to inject trace context into SNS `MessageAttributes` and extract it from SQS message attributes.
2. **Automatic instrumentation** in each service: incoming HTTP (`otelhttp`), gRPC server and client (`otelgrpc` stats handlers), Postgres (`pgx` tracer), Redis (`go-redis` OTel hooks), AWS SDK calls (SNS, SQS, S3, DynamoDB via the `otelaws` middleware).
3. **Trace context across events:**
   - `post-service`: when a post and its outbox event are saved in one transaction, the current trace context is saved in a new `posts.outbox` column (added with an `ADD COLUMN IF NOT EXISTS` migration, like earlier columns). The relay starts its "publish" span as a child of that saved context and sends `traceparent` as an SNS message attribute next to `event_type`.
   - `user-service`: its direct SNS publish (`user-followed`) adds `traceparent` from the request context.
   - Both SQS subscriptions already use raw message delivery, so SNS message attributes arrive as SQS message attributes. The consumers in `feed-service` and `notification-service` ask SQS for those attributes, extract the context, and run the handler inside a "process" span that is a child of it.
   - Old messages or events without the attribute still work: they simply start a new trace.
4. **Metrics endpoint**: each service serves Prometheus metrics (OTel SDK + Prometheus exporter) on a **separate port 9464** at `/metrics`, never on the ALB-facing port. Besides the automatic HTTP/gRPC metrics, the SQS consumers count handled events by result (`ok` / `error`).
5. **EKS stack** (Terraform `helm_release`s in a new `infra/env/observability.tf`, namespace `monitoring`, chart versions pinned):
   - `kube-prometheus-stack`: Prometheus, Grafana, prometheus-operator, kube-state-metrics, node-exporter. Alertmanager disabled (no receivers in this project; alerts are shown firing in Prometheus/Grafana). Prometheus selects monitors from all namespaces, not only its own Helm release.
   - Loki (single-binary mode, filesystem storage) receiving OTLP logs.
   - Tempo (single-binary/monolithic) receiving OTLP traces.
   - OpenTelemetry Collector (one Deployment) receiving OTLP from the services and forwarding traces → Tempo, logs → Loki.
   - **No persistent volumes**: all storage is `emptyDir`; data is throwaway like the rest of the environment, and no EBS volume can be left behind. Short retention (hours).
   - Grafana datasources: Prometheus, Loki, Tempo (with trace ↔ logs links both ways, and trace → metrics), and **CloudWatch** via a Grafana Pod Identity role allowed read-only CloudWatch metrics.
   - Grafana is reached with `kubectl port-forward` (no new load balancer, nothing public). The admin password is a Terraform `random_password`, exposed as a sensitive output; `up.sh` prints the port-forward command.
6. **Shared chart**: `deploy/charts/service` exposes the metrics port and renders a `PodMonitor` (enabled by default), and sets `OTEL_SERVICE_NAME` and `OTEL_EXPORTER_OTLP_ENDPOINT` (pointing at the in-cluster collector). The Argo CD apps start only after the monitoring CRDs exist (`depends_on`).
7. **Dashboards and alert as code**, in one top-level `observability/` folder used by both docker-compose and Terraform (Terraform reads the files with `file()`):
   - Dashboard **"Snapshot services"**: per service request rate, error rate (5xx share), p95 latency, gRPC call rate/errors, SQS events handled vs failed.
   - Dashboard **"Snapshot AWS"** (EKS only, CloudWatch): RDS CPU and connections; SQS queue depth and DLQ depth for the feed, notification and thumbnail queues; Lambda invocations, errors and duration.
   - Alert rule **`SnapshotHighErrorRate`**: a service's 5xx share above 5 % for 2 minutes. A `promtool test rules` unit test proves it fires and resolves.
   - kube-prometheus-stack's built-in Kubernetes dashboards come for free.
8. **Local stack** in `docker-compose.yml`: `otel-collector`, `prometheus` (static scrape of the four services on 9464, plus the alert rule), `loki`, `tempo`, `grafana` (anonymous login, datasources and the "Snapshot services" dashboard provisioned from `observability/`). Grafana on `localhost:3000`.
9. **Capacity**: the node group grows from 2 to 3 nodes (`desired_size`/`min_size` 3, `max_size` 4) so the stack fits within the 4 GiB nodes and the ~29-pods-per-node limit. The builder measures real memory use and the new hourly cost after the first bring-up and records both in the learning note (parent spec §8).
10. **Proof**:
    - Locally and on EKS: create a post with the seed script or the UI, then find one trace in Grafana spanning `post-service` → SNS → `feed-service` (gRPC to `user-service`, Redis) and `notification-service` (DynamoDB); jump from a span to its logs in Loki.
    - Alert demo *(my call, after the builder check)*: stop **`post-service`** and keep loading the home feed. `feed-service` then answers `GET /api/feed` with 502 ("upstream post-service unavailable"), so *its* 5xx share rises and `SnapshotHighErrorRate{service="feed-service"}` goes pending → firing; start `post-service` again and it resolves. Why not `user-service`: no HTTP endpoint calls it (only the SQS consumers do), so it would cause no 5xx at all, and its consumer failures would push real events into the DLQs. Stopping `post-service` loses nothing: new posts simply can't be created, and saved outbox events wait. Locally: `docker compose stop post-service`. On EKS, Argo CD's self-heal would undo a manual scale-down within seconds, so the demo first turns off auto-sync for the `post-service` app, scales it to 0, then scales back and turns auto-sync on again; the learning note shows the exact commands.
    - Screenshots of the trace, the dashboard and the firing alert saved under `docs/learn/img/` as interview evidence.
11. **Learning note** `docs/learn/18-observability.md` with the standard headings, covering the three signals, pull (Prometheus) vs push (OTLP), how trace context crosses gRPC and SNS/SQS (and the outbox), sampling, and cardinality.
12. CI per-service workflows' path filters include `pkg/telemetry/**` (as they include `pkg/auth/**`), and `pkg/telemetry` tests run once in CI like `pkg/auth`. Dockerfiles copy `pkg/telemetry` like `pkg/auth`.

## 5. Non-goals

- Tracing the browser/frontend, CloudFront or the ALB.
- Tracing the thumbnail Lambda (S3 invokes it directly, with no trace context). It is covered by CloudWatch metrics on the AWS dashboard.
- Alert delivery (Slack, email, PagerDuty) and Alertmanager.
- Long-term storage, persistent volumes, HA for Prometheus/Loki/Tempo.
- Consolidating the two copies of the SQS `consumer` package into one shared package (each copy only gains a few lines).
- CloudWatch in the local stack (Moto doesn't produce real metrics).
- SLOs, error budgets, log-based alerting (mentioned in the learning note only).

## 6. Anti-goals (failure even if it "works")

- `/metrics` reachable from the internet (through the ALB or CloudFront).
- Any resource that survives `make down`: EBS volumes from PVCs, a load balancer for Grafana, leftover IAM roles.
- High-cardinality labels: user IDs, post IDs or full URLs as metric labels (HTTP routes must be route patterns, not raw paths).
- Logging tokens or `Authorization` headers.
- A service that fails to start or serve traffic because the collector is down: telemetry export must never block or crash the request path.
- Copy-pasted Helm values or collector config with no explanation behind them.

## 7. Constraints

- AWS Free plan: free-tier-eligible instance types only (stays on `c7i-flex.large` / `m7i-flex.large` spot). Ask before `terraform apply`; destroy and `verify-clean` at the end of every session.
- Bring-up time grows; `make up` must still finish unattended.
- Distroless images: no shell, so nothing in the service image may depend on one.
- Go 1.27, the same OTel SDK version across all four services and `pkg/telemetry`.
- Teardown order: the Argo CD apps (which own `PodMonitor`s) are removed before kube-prometheus-stack and its CRDs.

## 8. Left to the builder

- Exact chart versions (verify current charts and values with current docs at plan time; Promtail is deprecated and not used).
- Exact OTel contrib package versions and the Postgres tracer library.
- Name and type of the new outbox column holding trace context.
- Exact resource requests/limits for each component, and retention values.
- Dashboard layout details.
- Whether the collector config lives in Helm values only or is shared with compose via `observability/`.

# Milestone 5: Observability Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking. `CLAUDE.md` rules take precedence: inside this approved plan, work without pausing after every step, but **ASK** before every push, `terraform apply`, `make up`/`make down`, and any other AWS change.

**Goal:** Metrics, logs and traces for all four Go services, viewed in one Grafana, locally (docker-compose) and on EKS, with one trace that follows a new post through the outbox and SNS → SQS into both consumers.

**Architecture:** A new shared Go module `pkg/telemetry` sets up the OpenTelemetry SDK (traces + logs pushed over OTLP to an OpenTelemetry Collector; metrics pulled by Prometheus from a separate `:9464/metrics` port), a trace-aware `slog` logger, and helpers that carry W3C `traceparent` through the outbox row, SNS message attributes and SQS message attributes. The Collector forwards traces to Tempo and logs to Loki; Grafana reads Prometheus, Loki, Tempo and (on AWS) CloudWatch. On EKS, Terraform installs the stack with `helm_release`s; locally, docker-compose runs the same images with config files from `observability/`.

**Tech Stack:** Go 1.27; OpenTelemetry Go `v1.48.0` (`otel`, `sdk`, `sdk/metric`, `sdk/log`, `otlptracegrpc`), `otlploggrpc v0.24.0`, `exporters/prometheus v0.70.0`, contrib `v0.73.0` (`otelhttp`, `otelgrpc`, `otelaws`), `bridges/otelslog v0.21.1`, `github.com/exaring/otelpgx v0.14.0`, `github.com/redis/go-redis/extra/redisotel/v9 v9.24.1`. Helm charts: `prometheus-community/kube-prometheus-stack 94.5.0` (Prometheus `v3.16.0`, Grafana `13.3.2`), `grafana-community/loki 21.6.6` (Loki `3.7.11`), `grafana-community/tempo 3.2.1` (Tempo `3.1.1`), `open-telemetry/opentelemetry-collector 0.184.3` (Collector `0.166.0`). Terraform AWS provider (as locked).

**Spec:** `docs/superpowers/specs/2026-12-07-milestone-5-observability-design.md` (read it alongside this plan; § numbers below refer to it).

## Global Constraints

**Working rules**
- Work on local branch `milestone-5` (created from `milestone-4` HEAD `978e71d`, which is `origin/main` + the design commit). Push only the branch (`git push -u origin milestone-5`) and open a pull request into `main`, and only after the owner says yes. The owner merges it (CLAUDE.md, changed 2026-12-07).
- Tick each step (`- [x]`) in this file once verified, and include the ticks in that task's commit.
- Before every commit: read `git status`; stage only the task's files plus this plan (never `.playwright-mcp/`, Terraform plan or state files, `lambdas/thumbnail/dist/`). Repo-local identity `PhamNhatQuang207 <156569397+PhamNhatQuang207@users.noreply.github.com>`.
- TDD: failing test first, watch it fail, minimal change, watch it pass.
- **Every task adds to learning note 18** (`docs/learn/18-observability.md`) under these exact headings: `## What it is`, `## Why big tech uses it`, `## How it's wired here`, `## Interview talking points`, `## How to tear down`. Commit the note with the task.
- Before using any library or chart API not shown in this plan, check current docs with `ctx7` (CLAUDE rule) or `helm show values <chart> --version <v>`.

**Fixed values**
- Same OTel versions (Tech Stack line) in `pkg/telemetry` and all four services.
- Service names (`OTEL_SERVICE_NAME`): `post-service`, `user-service`, `feed-service`, `notification-service`.
- Metrics: port `9464`, path `/metrics`, never on the ALB-facing port. Prometheus target label `service=<service name>` (static label locally, relabelled from the pod label `app.kubernetes.io/name` on EKS).
- OTLP: gRPC on `4317`. Local endpoint `http://otel-collector:4317`; EKS endpoint `http://otel-collector.monitoring.svc.cluster.local:4317` (chart default value; the collector Helm release is named so its Service is `otel-collector`).
- Propagation: W3C trace context only (`traceparent`, `tracestate`). Message attribute names are the header names verbatim.
- Probes are never traced or measured: HTTP `/healthz`, `/readyz`; gRPC `grpc.health.v1.Health/*`.
- Telemetry shutdown (flush) budget: `3s`. Chart `terminationGracePeriodSeconds` goes `30` → `35` (10 s preStop + 20 s app shutdown + 3 s flush + margin).
- Consumer counter: instrument `snapshot.events.handled`, attribute `result` = `ok` | `error` → Prometheus `snapshot_events_handled_total{result=...}`.
- Alert `SnapshotHighErrorRate`: per `service`, 5xx share of HTTP server requests `> 0.05` over a `1m` rate window, `for: 2m`, label `severity: warning`.
- Grafana datasource UIDs (same locally and on EKS, so one dashboard JSON works in both): `prometheus`, `loki`, `tempo`, `cloudwatch` (EKS only).
- EKS: namespace `monitoring`; no PVCs (all `emptyDir`); Prometheus retention `6h`; Alertmanager disabled; Grafana via `kubectl -n monitoring port-forward svc/kube-prometheus-stack-grafana 3000:80`; Grafana Pod Identity role `snapshot-grafana` (read-only CloudWatch metrics: `cloudwatch:GetMetricData`, `cloudwatch:ListMetrics`, `cloudwatch:DescribeAlarmsForMetric`, `cloudwatch:GetMetricStatistics`, `ec2:DescribeRegions`, `tag:GetResources`, on `*` because these actions don't support resource scoping; comment says so).
- Node group: `min_size = 3`, `desired_size = 3`, `max_size = 4`; instance types unchanged.
- Local Grafana: `http://localhost:3000`, anonymous Admin, images pinned to the Tech Stack versions (`grafana/grafana:13.3.2`, `prom/prometheus:v3.16.0`, `grafana/loki:3.7.11`, `grafana/tempo:3.1.1`, `otel/opentelemetry-collector-k8s:0.166.0`).

## Review Focus

1. **Collector down or unreachable:** services must start, serve and shut down within budget when `OTEL_EXPORTER_OTLP_ENDPOINT` points at nothing. Pinned by `TestSetupWithUnreachableCollector` (Task 1).
2. **Messages without trace attributes** (events already queued before the deploy, or from anything that doesn't inject): consumers must handle them normally, starting a new trace. Pinned by `TestConsumerWithoutTraceAttributes` (Task 4) and `TestContextFromSQSWithoutAttributes` (Task 1).
3. **Outbox rows saved before the migration** (`trace_context` defaults to `{}`): the relay must still publish them. Pinned by `TestSendNextLegacyRowWithoutTraceContext` (Task 2).
4. **Metric cardinality:** the `http_route` label must be the route pattern (`/api/users/{id}`), never a raw path with an ID, and unmatched paths must not create a label per path. Pinned by `TestHTTPHandlerRouteLabelIsPattern` (Task 1).
5. **Probe noise:** Kubernetes probes every 5–10 s must not create spans or skew request-rate/error-rate. Pinned by `TestHTTPHandlerSkipsProbes` and `TestGRPCServerSkipsHealthChecks` (Task 1).

## File Map

| Path | Responsibility |
|---|---|
| `pkg/telemetry/` | New Go module: SDK setup, trace-aware logger, metrics server, HTTP/gRPC/AWS instrumentation helpers, trace-context carriers (outbox map, SNS, SQS) |
| `services/post-service/` | Wiring; `posts.outbox.trace_context` column; relay publish span; `traceparent` SNS attribute; `pgx` tracer |
| `services/user-service/` | Wiring; `traceparent` SNS attribute on `user-followed`; `pgx` tracer |
| `services/feed-service/`, `services/notification-service/` | Wiring; consumer reads SQS attributes, runs handler in a consumer span, counts results; Redis / gRPC client instrumentation |
| `services/*/Dockerfile`, `.github/workflows/*-service.yml` | Copy `pkg/telemetry` into image builds; path filters; `pkg/telemetry` tests once in CI |
| `local/moto-check/` | Proof that SNS raw delivery forwards `traceparent` to SQS in Moto |
| `observability/` | Shared config: `collector/config.yaml`, `prometheus/prometheus.yml`, `prometheus/rules.yaml`, `prometheus/rules_test.yaml`, `loki/config.yaml`, `tempo/config.yaml`, `grafana/provisioning/`, `grafana/dashboards/snapshot-services.json`, `grafana/dashboards-aws/snapshot-aws.json` |
| `scripts/test-alerts.sh` | Runs `promtool test rules` in the pinned Prometheus image |
| `docker-compose.yml` | `otel-collector`, `prometheus`, `loki`, `tempo`, `grafana` + `OTEL_*` env on the 4 services |
| `deploy/charts/service/` | Metrics port, `PodMonitor`, `OTEL_*` env, grace period 35 s |
| `infra/env/observability.tf` (+ `eks.tf`, `addons.tf`, `outputs.tf`), `scripts/up.sh` | Helm releases, Grafana Pod Identity + password, node group 3, Argo CD apps after monitoring CRDs, port-forward hint |
| `docs/learn/18-observability.md`, `docs/learn/img/`, `CLAUDE.md`, `README.md` | Learning note, screenshots, wrap-up |

---

### Task 1: `pkg/telemetry` shared module (+ CI wiring, note 18 scaffold)

**Files:**
- Create: `pkg/telemetry/go.mod`, `pkg/telemetry/telemetry.go` (Setup/Shutdown/ServeMetrics), `pkg/telemetry/logger.go`, `pkg/telemetry/instrument.go` (HTTP/gRPC/AWS helpers), `pkg/telemetry/propagation.go`, and matching `_test.go` files
- Create: `docs/learn/18-observability.md` (all five headings; fill "What it is" with the three signals)
- Modify: `.github/workflows/{post,user,feed,notification}-service.yml` (add `pkg/telemetry/**` to both `paths` lists); `.github/workflows/user-service.yml` (run `go vet ./... && go test -race ./...` in `pkg/telemetry`, next to the `pkg/auth` step)
- Modify: `CLAUDE.md` commands table (add `cd pkg/telemetry && go vet ./... && go test -race ./...`)

**Interfaces:**
- Produces (module `github.com/PhamNhatQuang207/snapshot/pkg/telemetry`):
  - `type Telemetry struct { Logger *slog.Logger; shutdown ... }`
  - `func Setup(ctx context.Context, serviceName string) (*Telemetry, error)` — `OTEL_SERVICE_NAME` overrides `serviceName`. Always installs a global SDK `TracerProvider` (spans exist and propagate even with no exporter), a `MeterProvider` with the Prometheus exporter, and the W3C `propagation.TraceContext{}` propagator. Only when `OTEL_EXPORTER_OTLP_ENDPOINT` is set: adds OTLP gRPC batch exporters for traces and logs, and the `otelslog` handler to the logger. Must not block on a dead endpoint (no `WithBlock`, batch processors).
  - `func (t *Telemetry) Shutdown(ctx context.Context) error` — flushes and stops providers; callers pass a 3 s context.
  - `func (t *Telemetry) ServeMetrics(ctx context.Context, addr string) error` — serves `/metrics` (Prometheus exporter registry) on `addr` until ctx ends, then shuts down; returns nil on clean stop.
  - `func NewLogger(w io.Writer, extra ...slog.Handler) *slog.Logger` — JSON to `w` (adds `trace_id`, `span_id` when the record's ctx has a valid span) combined with `extra` via `slog.NewMultiHandler`. `Setup` builds `Telemetry.Logger` as `NewLogger(os.Stdout[, otelslog handler])`.
  - `func HTTPHandler(h http.Handler) http.Handler` — `otelhttp.NewHandler` with a filter that skips `/healthz` and `/readyz`; span names use `r.Pattern` when set.
  - `func GRPCServerOption() grpc.ServerOption` / `func GRPCDialOption() grpc.DialOption` — `otelgrpc` stats handlers, server one skips health checks.
  - `func InstrumentAWS(cfg *aws.Config)` — `otelaws.AppendMiddlewares(&cfg.APIOptions)`.
  - `func Carrier(ctx context.Context) map[string]string` / `func FromCarrier(ctx context.Context, c map[string]string) context.Context`
  - `func SNSAttributes(ctx context.Context, attrs map[string]snstypes.MessageAttributeValue)` — adds `traceparent` (and `tracestate` if present) as `String` attributes; leaves other keys untouched; no-op without a valid span.
  - `func ContextFromSQS(ctx context.Context, attrs map[string]sqstypes.MessageAttributeValue) context.Context`
  - `func Tracer() trace.Tracer` / `func Meter() metric.Meter` — scoped to `github.com/PhamNhatQuang207/snapshot`.

- [x] **Step 1: Write the failing tests** (use `sdk/trace/tracetest.NewSpanRecorder` and an SDK `TracerProvider` set as global in tests; reset it in `t.Cleanup`)
  - `TestCarrierRoundTrip`: start a span; `FromCarrier(context.Background(), Carrier(ctx))` → `trace.SpanContextFromContext` has the same `TraceID` and `SpanID`, and `IsRemote() == true`.
  - `TestCarrierWithoutSpanIsEmpty`: `len(Carrier(context.Background())) == 0`.
  - `TestSNSAttributesAddsTraceparent`: attrs starts with `event_type`; after the call it still has `event_type` and has `traceparent` with `DataType "String"` and a value matching `^00-[0-9a-f]{32}-[0-9a-f]{16}-0[01]$` whose trace ID equals the span's.
  - `TestContextFromSQSRoundTrip`: SQS attrs built from the SNS attrs above (same name, `DataType`, `StringValue`) → extracted trace ID equals the original.
  - `TestContextFromSQSWithoutAttributes`: `nil` and `{event_type}` maps → `SpanContextFromContext(...).IsValid() == false`.
  - `TestLoggerAddsTraceIDs`: `NewLogger(&buf).InfoContext(spanCtx, "x")` → JSON has `trace_id` (32 hex) and `span_id` (16 hex) equal to the span's; `InfoContext(context.Background(), "y")` → neither key present.
  - `TestHTTPHandlerSkipsProbes`: mux with `GET /healthz`, `GET /readyz`, `GET /api/users/{id}` wrapped in `HTTPHandler`; hit all three with `httptest` → recorder has exactly 1 ended span.
  - `TestHTTPHandlerRouteLabelIsPattern`: global `MeterProvider` with an SDK `ManualReader`; requests to `/api/users/abc` and `/api/users/def` and unmatched `/nope/1`, `/nope/2` → the `http.server.request.duration` data points carry `http.route = "/api/users/{id}"` (one series for both IDs) and no data point has a route containing `abc`, `def` or `/nope/`.
  - `TestGRPCServerSkipsHealthChecks`: `bufconn` gRPC server with `GRPCServerOption()` and the standard health service; one `Health/Check` call → recorder has 0 server spans.
  - `TestSetupWithUnreachableCollector`: `t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://127.0.0.1:1")`; `Setup` returns within 1 s; log a line, start/end a span; `Shutdown` with a 3 s context returns within 3.5 s (error allowed).
  - `TestServeMetricsExposesCounter`: `Setup` without endpoint; add 1 to `Meter().Int64Counter("snapshot.test")`; `ServeMetrics` on a free port (listen on `127.0.0.1:0`, read the port, close, pass that address); `GET /metrics` body contains `snapshot_test_total 1`; cancel ctx → `ServeMetrics` returns nil.

- [x] **Step 2: Run tests to verify they fail**
  Run: `cd pkg/telemetry && go test ./...` — Expected: FAIL (undefined: `Setup`, `Carrier`, …).

- [x] **Step 3: Implement the interfaces above** in the listed files (`go get` the Tech Stack versions; module `go 1.27`).

- [x] **Step 4: Run tests to verify they pass**
  Run: `cd pkg/telemetry && go vet ./... && go test -race ./...` — Expected: PASS. If the Prometheus exporter names the counter differently than `snapshot_test_total`, record the real naming rule in note 18 (Task 5's alert rule depends on it).

- [x] **Step 5: Note 18** — "What it is" (metrics/logs/traces, OTLP push vs Prometheus pull), "How it's wired here" (pkg/telemetry, why a separate metrics port, why probes are filtered).

- [x] **Step 6: Commit** `feat(telemetry): add shared OpenTelemetry module`

---

### Task 2: post-service — instrumentation + trace context through the outbox

**Files:**
- Modify: `services/post-service/go.mod` (`replace .../pkg/telemetry => ../../pkg/telemetry`), `cmd/server/main.go`, `internal/posts/{schema.sql,postgres.go,outbox.go,relay.go,sns.go,handler.go,grpc.go}` and tests `internal/posts/{outbox_test.go,relay_test.go,sns_test.go}`
- Modify: `services/post-service/Dockerfile` (copy `pkg/telemetry/go.mod`, `go.sum` and the directory, like `pkg/auth`)

**Interfaces:**
- Consumes: Task 1 `Setup`, `HTTPHandler`, `GRPCServerOption`, `InstrumentAWS`, `Carrier`, `FromCarrier`, `SNSAttributes`, `Tracer`.
- Produces: `OutboxMessage{ID, Type, Payload string; TraceContext map[string]string}`; SNS messages carry `traceparent`.

- [x] **Step 1: Write the failing tests**
  - `TestCreateSavesTraceContext` (Postgres, `outbox_test.go`): `store.Create(spanCtx, alice, "hi", "")` then `mustSend` → `m.TraceContext["traceparent"]` has the span's trace ID.
  - `TestSendNextLegacyRowWithoutTraceContext` (Postgres): insert an outbox row without the new column (`INSERT INTO posts.outbox (id, event_type, payload) VALUES (...)`) → `SendNext` publishes it with `len(m.TraceContext) == 0`, row marked sent.
  - `TestRelayPublishesInsideSavedTrace` (`relay_test.go`, span recorder): a fake `OutboxSender` returns a message whose `TraceContext` came from span S → `publish` receives a ctx whose span has `TraceID == S.TraceID`, a parent span ID of `S.SpanID`, kind `Producer`, name `post.created publish`.
  - `TestSNSPublisherSendsTraceparent` (`sns_test.go`): publish with a span ctx → captured `PublishInput.MessageAttributes` has `event_type` **and** `traceparent`.

- [x] **Step 2: Run tests to verify they fail**
  Run: `POSTS_TEST_DATABASE_URL='postgres://app:local@localhost:5433/snapshot_test?sslmode=disable' go test -C services/post-service -count=1 ./internal/posts/` (needs `docker compose up -d postgres`) — Expected: FAIL (no `TraceContext` field).

- [x] **Step 3: Implement**
  - `schema.sql`: `ALTER TABLE posts.outbox ADD COLUMN IF NOT EXISTS trace_context jsonb NOT NULL DEFAULT '{}'::jsonb;`
  - `Create` saves `telemetry.Carrier(ctx)` into `trace_context`; `SendNext` selects it into `OutboxMessage.TraceContext`.
  - `Relay.publishAndLog`: `ctx = telemetry.FromCarrier(ctx, m.TraceContext)`, start span `post.created publish` (kind Producer; on error `span.RecordError` + status Error), use `logger.*Context(ctx, …)`.
  - `NewSNSPublisher`: `telemetry.SNSAttributes(ctx, attrs)` after setting `event_type`.
  - `NewPostgresStore`: `pgxpool.ParseConfig` + `cfg.ConnConfig.Tracer = otelpgx.NewTracer()` + `pgxpool.NewWithConfig`.
  - `main.go`: `tel, err := telemetry.Setup(ctx, "post-service")` first (use `tel.Logger` everywhere; keep a plain JSON logger only for a `Setup` error); `telemetry.InstrumentAWS(&awsCfg)`; HTTP handler wrapped in `telemetry.HTTPHandler`; `grpc.NewServer(telemetry.GRPCServerOption())`; errgroup gains `tel.ServeMetrics(gctx, ":9464")`; after `g.Wait()`, `tel.Shutdown` with a 3 s context.
  - Switch log calls that have a request/message ctx in `handler.go`, `grpc.go`, `relay.go` to the `…Context` variants.

- [x] **Step 4: Run tests to verify they pass**
  Run: `cd services/post-service && go vet ./... && go test ./...` and the Postgres command from Step 2 — Expected: PASS. Then `docker build -f services/post-service/Dockerfile .` — Expected: builds.

- [x] **Step 5: Note 18** — the outbox paragraph: why the trace context is saved in the row (the publish happens later, in another goroutine, maybe another pod).

- [x] **Step 6: Commit** `feat(post-service): trace requests and carry trace context through the outbox`

---

### Task 3: user-service — instrumentation + `traceparent` on `user-followed`

**Files:**
- Modify: `services/user-service/go.mod`, `cmd/server/main.go`, `internal/users/{events.go,postgres.go,handler.go,grpc*.go}`, `internal/users/events_test.go` (or the existing SNS publisher test file), `Dockerfile`

**Interfaces:**
- Consumes: Task 1 `Setup`, `HTTPHandler`, `GRPCServerOption`, `InstrumentAWS`, `SNSAttributes`.

- [x] **Step 1: Write the failing test** `TestSNSPublisherSendsTraceparent`: `NewSNSPublisher(fake, arn).Publish(spanCtx, event)` → captured attributes have `event_type` and `traceparent` with the span's trace ID. Also `TestFollowPublishesInRequestTrace` in the handler tests: `POST /api/users/{id}/follow` through `telemetry.HTTPHandler` (span recorder) → the fake publisher's ctx has the same trace ID as the recorded server span.
- [x] **Step 2: Run to verify fail** — `cd services/user-service && go test ./internal/users/` — Expected: FAIL.
- [x] **Step 3: Implement** as in Task 2 (wiring in `main.go`, `otelpgx` in `NewPostgresStore`, `SNSAttributes` in `Publish`, `…Context` log calls, Dockerfile).
- [x] **Step 4: Run to verify pass** — `go vet ./... && go test ./...`, `USERS_TEST_DATABASE_URL=... go test -C services/user-service -count=1 ./internal/users/`, `docker build -f services/user-service/Dockerfile .` — Expected: PASS / builds.
- [x] **Step 5: Note 18** — how gRPC carries trace context automatically (metadata headers), contrasted with SNS where we do it by hand.
- [x] **Step 6: Commit** `feat(user-service): trace requests and follow events`

---

### Task 4: feed-service + notification-service — consumer spans, counters, instrumentation (+ Moto proof)

**Files:**
- Modify (in **both** services; the two `internal/consumer` copies stay identical — `diff` them before committing): `go.mod`, `cmd/server/main.go`, `internal/consumer/{consumer.go,consumer_test.go}`, `Dockerfile`
- Modify: `services/feed-service/internal/feed/{redis.go,grpc_clients.go,handler.go,events.go}`, `services/notification-service/internal/notifications/{grpc_client.go,handler.go,events.go}` (instrumentation + `…Context` logs)
- Modify: `local/moto-check/moto_test.go` (+ `go.mod` if needed)

**Interfaces:**
- Consumes: Task 1 `Setup`, `HTTPHandler`, `GRPCDialOption`, `InstrumentAWS`, `ContextFromSQS`, `Tracer`, `Meter`.
- Produces: span `<event type> process` (kind Consumer); counter `snapshot.events.handled{result}`.

- [x] **Step 1: Write the failing tests** (`consumer_test.go`, span recorder + `ManualReader`)
  - `TestConsumerRequestsMessageAttributes`: fake SQS captures `ReceiveMessageInput.MessageAttributeNames == []string{"All"}`.
  - `TestConsumerContinuesTrace`: message with a `traceparent` attribute from span S → handler ctx span has `TraceID == S.TraceID`, parent `S.SpanID`, kind Consumer, name `post.created process` (type from the body).
  - `TestConsumerWithoutTraceAttributes`: message with no attributes → handler is called, span is a root span (no parent), message deleted.
  - `TestConsumerCountsResults`: one handler success + one failure → `snapshot.events.handled` has `result=ok` = 1 and `result=error` = 1; failing span has status Error.
  - `local/moto-check`: `TestSNSRawDeliveryForwardsTraceparent`: publish to a raw-delivery subscription with `traceparent` + `event_type` attributes → `ReceiveMessage(MessageAttributeNames: All)` returns both attributes unchanged.
- [x] **Step 2: Run to verify fail** — `cd services/feed-service && go test ./internal/consumer/`; `MOTO_ENDPOINT=http://localhost:5000 go test -C local/moto-check -count=1 -run TraceparentForward -v ./...` — Expected: FAIL (consumer); the Moto test may already PASS — if so, it is the proof, keep it; if it FAILS, stop and report (the local trace demo would need another carrier).
- [x] **Step 3: Implement** the consumer change once in feed-service, copy the file to notification-service; wiring in both `main.go` (as Task 2, plus `grpc.NewClient(..., telemetry.GRPCDialOption())`); feed-service Redis `redisotel.InstrumentTracing(client)`; Dockerfiles.
- [x] **Step 4: Run to verify pass** — `for s in feed-service notification-service; do (cd services/$s && go vet ./... && go test ./...); done`; `FEED_TEST_REDIS_ADDR=localhost:6379 go test -C services/feed-service -count=1 ./internal/feed/`; `NOTIFICATIONS_TEST_DYNAMODB_ENDPOINT=http://localhost:5000 go test -C services/notification-service -count=1 ./internal/notifications/`; `diff services/feed-service/internal/consumer/consumer.go services/notification-service/internal/consumer/consumer.go` (no output); both `docker build`s — Expected: PASS / no diff / builds.
- [x] **Step 5: Note 18** — trace context across SNS → SQS (raw delivery keeps attributes; SQS 10-attribute limit; why a consumer span is a child here and when OTel recommends links instead, e.g. batches).
- [x] **Step 6: Commit** `feat(feed,notification): continue traces from SQS and count handled events`

---

### Task 5: Local observability stack + "Snapshot services" dashboard + alert rule

**Files:**
- Create: `observability/collector/config.yaml` (OTLP gRPC receiver `:4317`; `memory_limiter` + `batch`; traces → `otlp` exporter to Tempo `:4317`; logs → `otlphttp` exporter to Loki `/otlp`)
- Create: `observability/prometheus/prometheus.yml` (scrape every `15s`; one job `snapshot` with four static targets `<service>:9464`, each with label `service`; `rule_files: [rules.yaml]`)
- Create: `observability/prometheus/rules.yaml`, `observability/prometheus/rules_test.yaml`, `scripts/test-alerts.sh`
- Create: `observability/loki/config.yaml` (single binary, filesystem, `auth_enabled: false`, structured metadata on for OTLP), `observability/tempo/config.yaml` (monolithic, local storage, OTLP gRPC receiver)
- Create: `observability/grafana/provisioning/datasources/local.yaml` (UIDs `prometheus`, `loki`, `tempo`; Tempo → Loki "logs for this span" by `trace_id`; Loki → Tempo link on `trace_id`), `observability/grafana/provisioning/dashboards/local.yaml`, `observability/grafana/dashboards/snapshot-services.json`
- Modify: `docker-compose.yml` (5 new services with pinned images and mounted `observability/` files; Grafana `3000:3000` with anonymous Admin; Prometheus `9091:9090`; the 4 app services gain `OTEL_EXPORTER_OTLP_ENDPOINT: http://otel-collector:4317` and `OTEL_SERVICE_NAME`)

**Interfaces:**
- Produces: `observability/prometheus/rules.yaml` (plain Prometheus rule file: top-level `groups:`) and dashboard JSON, both read by Task 7 via Terraform `file()`.

- [x] **Step 1: Confirm metric names** — `docker compose up -d --build`, make a few requests, then `docker compose exec prometheus wget -qO- http://feed-service:9464/metrics | grep -E 'http_server_request_duration|snapshot_events_handled'`. Expected: `http_server_request_duration_seconds_count{...http_response_status_code=...,http_route=...}` (adjust the rule and dashboard to the real names if they differ).
- [x] **Step 2: Write the failing alert test** `rules_test.yaml` (interval `15s`):
  - feed-service: 100 req/min with 10 % 5xx for 4 m → at `3m` alert `SnapshotHighErrorRate{service="feed-service", severity="warning"}` firing.
  - same series at 1 % 5xx → no alert at `3m`.
  - 10 % 5xx for only `1m` → not firing at `1m30s` (the `for: 2m`).
  `scripts/test-alerts.sh` runs `docker run --rm -v "$PWD/observability/prometheus:/w" --entrypoint promtool prom/prometheus:v3.16.0 test rules /w/rules_test.yaml`.
- [x] **Step 3: Run to verify fail** — `scripts/test-alerts.sh` — Expected: FAIL (no `rules.yaml`).
- [x] **Step 4: Write `rules.yaml`**:
  ```yaml
  groups:
    - name: snapshot
      rules:
        - alert: SnapshotHighErrorRate
          expr: |
            sum by (service) (rate(http_server_request_duration_seconds_count{http_response_status_code=~"5.."}[1m]))
              / sum by (service) (rate(http_server_request_duration_seconds_count[1m])) > 0.05
          for: 2m
          labels: { severity: warning }
          annotations:
            summary: "{{ $labels.service }}: more than 5% of requests fail with 5xx"
  ```
- [x] **Step 5: Run to verify pass** — `scripts/test-alerts.sh` — Expected: `SUCCESS`.
- [x] **Step 6: Dashboard** `snapshot-services.json` (datasource UID `prometheus`, variable `service`): request rate, 5xx share, p95 latency (`histogram_quantile(0.95, sum by (le, service) (rate(http_server_request_duration_seconds_bucket[5m])))`), gRPC client/server call rate and error rate, `snapshot_events_handled_total` by `result`. No raw-path or user labels.
- [x] **Step 7: End-to-end trace proof (local)** — `docker compose up -d --build && ./scripts/seed.sh http://localhost:5173`; create one post as alice (UI or seed). In Grafana Explore → Tempo, search `service.name=post-service` `name=post.created publish`: the trace contains spans from all four services (`post-service` HTTP + Postgres + SNS; `feed-service` `post.created process` + gRPC `GetFollowers` → `user-service` + Redis; `notification-service` `post.created process` + DynamoDB). From a span, "Logs for this span" shows Loki lines with the same `trace_id`. Record the trace ID in note 18. Also confirm `docker compose stop otel-collector` leaves the API answering (`curl -s -o /dev/null -w '%{http_code}' localhost:8080/api/posts` → `200`), then start it again.
- [x] **Step 8: Alert demo (local)** — `docker compose stop post-service`; load the feed in a loop (`for i in $(seq 200); do curl -s -o /dev/null -H "Authorization: Bearer $TOKEN" localhost:8082/api/feed; sleep 1; done`, token as `scripts/seed.sh` gets one) → Prometheus `localhost:9091/alerts` shows `SnapshotHighErrorRate{service="feed-service"}` pending then firing; `docker compose start post-service` → resolves. Save screenshots to `docs/learn/img/` (`local-trace.png`, `local-dashboard.png`, `local-alert.png`).
- [x] **Step 9: Note 18** — local stack walk-through, RED method, `for:` in alert rules, how to read the trace.
- [x] **Step 10: Commit** `feat(observability): local Prometheus, Loki, Tempo, Grafana and alert rule`

---

### Task 6: Helm chart — metrics port, PodMonitor, OTEL env

**Files:**
- Modify: `deploy/charts/service/values.yaml` (`metrics: { enabled: true, port: 9464 }`; `otel: { endpoint: "http://otel-collector.monitoring.svc.cluster.local:4317" }`)
- Modify: `deploy/charts/service/templates/deployment.yaml` (container port `metrics`; env `OTEL_SERVICE_NAME = .Release.Name`, `OTEL_EXPORTER_OTLP_ENDPOINT = .Values.otel.endpoint`, `OTEL_RESOURCE_ATTRIBUTES = k8s.pod.name=$(POD_NAME),k8s.namespace.name=$(POD_NAMESPACE)` via downward API `POD_NAME`/`POD_NAMESPACE`; `terminationGracePeriodSeconds: 35` with the updated comment)
- Create: `deploy/charts/service/templates/podmonitor.yaml` (`monitoring.coreos.com/v1` `PodMonitor`, rendered when `metrics.enabled`; selects `app.kubernetes.io/name: {{ .Release.Name }}`; endpoint port `metrics`, path `/metrics`, interval `15s`; relabel `__meta_kubernetes_pod_label_app_kubernetes_io_name` → `service`)

- [x] **Step 1: Write the failing check** — `helm template t deploy/charts/service -f deploy/values/feed-service.yaml | grep -E 'kind: PodMonitor|containerPort: 9464|OTEL_EXPORTER_OTLP_ENDPOINT|terminationGracePeriodSeconds: 35'` — Expected now: no matches.
- [x] **Step 2: Implement** the files above.
- [x] **Step 3: Verify** — the same command shows all four; `helm template t deploy/charts/service -f deploy/values/feed-service.yaml --set metrics.enabled=false | grep -c PodMonitor` → `0`; `helm lint deploy/charts/service -f deploy/values/post-service.yaml` passes. Confirm the `Service` objects (used by the ALB `TargetGroupBinding`) gained **no** metrics port.
- [x] **Step 4: Note 18** — PodMonitor vs ServiceMonitor, why metrics are not behind the ALB.
- [x] **Step 5: Commit** `feat(chart): expose metrics to Prometheus and send telemetry to the collector`

---

### Task 7: Terraform — monitoring stack on EKS

**Files:**
- Create: `infra/env/observability.tf`, `observability/grafana/dashboards-aws/snapshot-aws.json`
- Modify: `infra/env/eks.tf` (node group 3/3/4 + comment why), `infra/env/addons.tf` (`helm_release.argocd_apps.depends_on` += `helm_release.kube_prometheus_stack`), `infra/env/identity.tf` (Grafana Pod Identity role) or keep it inside `observability.tf`, `infra/env/outputs.tf` (`grafana_password`, sensitive), `scripts/up.sh` (final hint lines)

**Interfaces:**
- Consumes: Task 5 `observability/prometheus/rules.yaml`, `observability/grafana/dashboards/snapshot-services.json`; Task 6 collector address `otel-collector.monitoring.svc.cluster.local:4317`.

Releases (namespace `monitoring`, `create_namespace = true` on the first; each `depends_on = [module.eks, helm_release.lb_controller]`; values via `yamlencode`, each block with a one-line *why* comment):
- `kube_prometheus_stack` (`kube-prometheus-stack`, `94.5.0`): `alertmanager.enabled=false`; `prometheus.prometheusSpec`: `retention=6h`, `podMonitorSelectorNilUsesHelmValues=false`, `serviceMonitorSelectorNilUsesHelmValues=false`, `ruleSelectorNilUsesHelmValues=false`, no `storageSpec` (emptyDir), small requests; `additionalPrometheusRulesMap = { snapshot = yamldecode(file("${path.module}/../../observability/prometheus/rules.yaml")) }`; `grafana`: `adminPassword = random_password.grafana.result`, `serviceAccount.name = "grafana"`, `persistence.enabled=false`, Prometheus datasource UID `prometheus`, `additionalDataSources` for `loki` (`http://loki.monitoring:3100`), `tempo` (`http://tempo.monitoring:3200`, traces→logs and traces→metrics links as local), `cloudwatch` (`authType: default`, `defaultRegion: var.region`), dashboards from both JSON files via `dashboardProviders` + `dashboards`.
- `loki` (`grafana-community/loki` at `https://grafana-community.github.io/helm-charts`, `21.6.6`): `deploymentMode=Monolithic`, `loki.auth_enabled=false`, `loki.commonConfig.replication_factor=1`, `loki.storage.type=filesystem`, `singleBinary.replicas=1` with persistence off, and `gateway`, `lokiCanary`, `test`, `chunksCache`, `resultsCache` all disabled, `read/write/backend.replicas=0`.
- `tempo` (`grafana-community/tempo`, `3.2.1`): OTLP gRPC receiver on, `persistence.enabled=false`, retention `6h`.
- `otel_collector` (`open-telemetry/opentelemetry-collector`, `0.184.3`, release name `otel-collector`): `mode=deployment`, `image.repository=otel/opentelemetry-collector-k8s`, same pipeline as `observability/collector/config.yaml` with exporters pointed at `tempo.monitoring:4317` and `http://loki.monitoring:3100/otlp`. (Builder's call per spec §8: inline in values or `yamldecode(file(...))` of the shared file with endpoints overridden.)
- `random_password.grafana` (24 chars, no special), `module "grafana_pod_identity"` (`terraform-aws-modules/eks-pod-identity/aws ~> 2.10`, name `${var.name}-grafana`, namespace `monitoring`, service account `grafana`, the CloudWatch read-only actions from Global Constraints).
- `snapshot-aws.json` (datasource UID `cloudwatch`, region from variable): RDS `CPUUtilization`, `DatabaseConnections`; SQS `ApproximateNumberOfMessagesVisible` for `snapshot-feed`, `snapshot-notification` and their DLQs and `snapshot-thumbnail-dlq` (use the real queue names from `messaging.tf`/`media.tf`); Lambda `snapshot-thumbnail` `Invocations`, `Errors`, `Duration`.

- [x] **Step 1: Render checks before Terraform** — for each chart, write the planned values as YAML in the scratchpad and run `helm template` with the pinned chart version, asserting: `grep -c PersistentVolumeClaim` → `0` and `grep -c volumeClaimTemplates` → `0` across all four; the Loki render has exactly one Loki `StatefulSet`/`Deployment` and no gateway/canary/memcached.
- [x] **Step 2: Implement** the files above.
- [x] **Step 3: Static checks** — inside `infra/env`: `terraform fmt -check && terraform validate`, tflint via the same Docker image as before (see note 16) — Expected: clean.
- [x] **Step 4: Plan** — `AWS_PROFILE=quang-son-free-acc terraform -chdir=infra/env plan -out=/tmp/claude-1000/s/083786127245/scratchpad/m5.tfplan` — Expected: only additions for the new releases, password, Pod Identity role/association, and the node group size change; no destroys of existing resources. Do **not** apply.
- [x] **Step 5: `up.sh`** final lines: `Grafana: kubectl -n monitoring port-forward svc/kube-prometheus-stack-grafana 3000:80  → http://localhost:3000 (admin; password: terraform -chdir=infra/env output -raw grafana_password)`.
- [x] **Step 6: Note 18** — "How to tear down" (why no PVCs, the destroy order Argo CD apps → monitoring CRDs, `verify-clean` already flags EBS volumes and the `snapshot-grafana` IAM role).
- [x] **Step 7: Commit** `feat(infra): install Prometheus, Grafana, Loki, Tempo and the collector on EKS`

---

### Task 8: AWS proof session (owner approval required)

Needs: Tasks 1–7 pushed to `main` (ASK first — CI builds the four new images and Argo CD needs the chart change on `main`), then `make up` (ASK first).

- [x] **Step 1:** Ask the owner to approve the push; `git push -u origin milestone-5` and `gh pr create --base main`; wait for the pull-request checks to pass; the owner merges. Images are built and their tags committed only on `main` (and Argo CD deploys `main`), so wait for the four service workflows on `main` to commit their image tags, then update the local branch from `origin/main`.
- [x] **Step 2:** Ask the owner to approve `make up` (`AWS_PROFILE=quang-son-free-acc`). Expected: finishes unattended and prints the Grafana hint.
- [x] **Step 3: Verify** — `kubectl -n monitoring get pods` all `Running`; Prometheus targets page shows 8 `snapshot` targets `UP` (4 services × 2 replicas); post as alice in the CloudFront site → the cross-service trace appears in Grafana (same span list as Task 5 Step 7); "Snapshot AWS" dashboard shows CloudWatch data. If CloudWatch says "no credentials", Grafana's SDK isn't using Pod Identity: switch the Grafana role to IRSA (EKS module's OIDC provider) and record why in note 18.
- [x] **Step 4: Alert demo on EKS** — `kubectl -n argocd patch application post-service --type merge -p '{"spec":{"syncPolicy":{"automated":null}}}'`; `kubectl -n snapshot scale deploy/post-service --replicas=0`; keep loading the home feed through CloudFront for ~4 minutes (refresh the logged-in page every ~10 s, or loop `curl` with the access token copied from the browser) → alert firing for `feed-service`; scale back to 2 and restore auto-sync (`... -p '{"spec":{"syncPolicy":{"automated":{"prune":true,"selfHeal":true}}}}'`) → resolves; `kubectl -n argocd get application post-service` → `Synced`/`Healthy`.
- [x] **Step 5: Measure** — memory per monitoring pod (Grafana → kube-prometheus-stack "Kubernetes / Compute Resources / Namespace (Pods)" for `monitoring`) and per node; the new hourly cost (3 spot nodes + existing). Record both in note 18; if any node is above ~85 % memory requests, record it as a follow-up for the HPA milestone.
- [x] **Step 6:** Screenshots → `docs/learn/img/` (`eks-trace.png`, `eks-dashboard.png`, `eks-aws-dashboard.png`, `eks-alert.png`).
- [ ] **Step 7:** Ask the owner to approve `make down`; then `make verify-clean` — Expected: nothing billable left (no EBS volumes, no `snapshot-grafana` role).
- [ ] **Step 8: Commit** `docs: record Milestone 5 AWS proof` (screenshots + note 18 numbers).

---

### Task 9: Wrap-up

**Files:** `CLAUDE.md` (Milestone 5 completed; layout line for `pkg/telemetry/` and `observability/`; compose line lists the 5 new containers; remaining milestones: HPA + resilience demos, Ansible; latest plan → this file), `README.md` (observability section: local Grafana URL, EKS port-forward, demo steps), `docs/learn/18-observability.md` ("Interview talking points": three signals, pull vs push, propagation across async boundaries + the outbox, sampling, cardinality, RED/USE, alert `for:`; "Why big tech uses it").

- [ ] **Step 1:** Run the full test matrix from `CLAUDE.md` (pkg/auth, pkg/telemetry, four services, Postgres/Redis/DynamoDB/Moto tests, frontend, `scripts/test-alerts.sh`) — Expected: all PASS.
- [ ] **Step 2:** Update the docs above.
- [ ] **Step 3: Commit** `docs: complete Milestone 5`; ask the owner before pushing.

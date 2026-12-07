# 18. Observability: metrics, logs and traces

## What it is

Observability is being able to answer "what is the system doing, and why?" from the outside, without adding new code each time. It rests on three kinds of data, called **signals**:

- **Metrics** are numbers over time: requests per second, the share that fail, how slow the slowest 5 % are. They are cheap to store and good for dashboards and alerts. Tool here: **Prometheus**.
- **Logs** are the lines a service writes ("event handled", "publish failed"). Searchable across every pod at once. Tool here: **Loki**.
- **Traces** follow one request across services. A trace is a tree of **spans**; each span is one step (an HTTP request, a SQL query, an SNS publish) with a start, an end and a parent. Tool here: **Tempo**.

**Grafana** shows all three in one place and links them: from a slow span you jump to its log lines, because every line carries the same `trace_id`.

**OpenTelemetry (OTel)** is the vendor-neutral standard for producing this data: one SDK in the code, one wire format (**OTLP**), and a **Collector** that receives it and forwards it wherever you like. Switching from Tempo to Jaeger or Datadog changes the Collector config, not the services.

Two ways to move data:

- **Push** (traces, logs): the service sends batches over OTLP to the Collector.
- **Pull** (metrics): Prometheus visits each pod every 15 s and reads `/metrics`. If a pod doesn't answer, Prometheus itself records that it is down (`up == 0`), which a push system can't tell from "nothing happened".

## Why big tech uses it

_(Filled in during the milestone.)_

## How it's wired here

### `pkg/telemetry` (shared Go module)

Every service calls `telemetry.Setup(ctx, "<service>")` first. It:

- creates spans for every request and call; exports them over OTLP only when `OTEL_EXPORTER_OTLP_ENDPOINT` is set. Without it (unit tests, a laptop without the stack) spans still exist, so trace IDs still flow and still appear in log lines; they just aren't sent anywhere.
- never waits for the Collector. A dead Collector loses telemetry, never a request. Shutdown gets 3 seconds to flush, so the pod still stops inside its grace period.
- builds the logger: JSON lines to stdout (so `kubectl logs` keeps working) **and** to OTel, which ships them to Loki. Lines logged with a request's context (`logger.InfoContext(ctx, ...)`) get `trace_id` and `span_id`.
- serves Prometheus metrics on a **separate port, `:9464/metrics`**. The API port sits behind the public load balancer; the metrics port is only reachable inside the cluster, so nobody on the internet can read internal numbers.
- `HTTPHandler` and `GRPCServerOption` trace and measure every request **except Kubernetes probes** (`/healthz`, `/readyz`, gRPC health checks). Probes arrive every few seconds per pod; traced, they would bury real requests and make the request rate look busy when nobody is using the app.
- names HTTP spans and the `http_route` metric label after the **route pattern** (`GET /api/users/{id}`), never the raw path. Each distinct label value is a separate time series in Prometheus; one per user ID would grow forever ("high cardinality") and eventually take Prometheus down.
- `Carrier` / `FromCarrier` / `SNSAttributes` / `ContextFromSQS` carry the trace through events (below).

Tests: `cd pkg/telemetry && go vet ./... && go test -race ./...`, also run once in CI by the user-service workflow.

## Interview talking points

_(Filled in during the milestone.)_

## How to tear down

_(Filled in during the milestone.)_

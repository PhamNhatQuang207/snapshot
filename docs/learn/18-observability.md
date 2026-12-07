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

### Following a post through the outbox (post-service)

Between services that call each other directly (HTTP, gRPC), the trace ID travels in a request header (`traceparent`) and the libraries handle it. Events are harder: `POST /api/posts` only *saves* the event in the `posts.outbox` table, in the same transaction as the post (note 13). A background loop, the **relay**, publishes it to SNS up to a second later, in another goroutine, and maybe in another pod. By then the request and its trace are gone.

So the trace is written down with the event, like a tracking number on a parcel:

1. `Create` saves `telemetry.Carrier(ctx)`, for example `{"traceparent": "00-<trace id>-<span id>-01"}`, in the new `trace_context` column (`jsonb`, default `{}`).
2. The relay reads it back and starts a `post.created publish` span (kind *Producer*) as a **child of the saved request span**, so it lands in the same trace even though it runs later.
3. The SNS publish sends `traceparent` as a **message attribute**, next to `event_type`, so the consumers can continue the trace (next section).

Rows saved before this column existed have `{}`. They are still published; they just start a new trace.

Also in post-service: every SQL query is a span (`otelpgx`), and so is every SNS/S3 call (`otelaws`).

### Calls between services (gRPC) vs events (user-service)

gRPC needs no hand work: `telemetry.GRPCDialOption()` on the client writes `traceparent` into the call's **metadata** (gRPC's request headers), and `telemetry.GRPCServerOption()` on the server reads it. So feed-service asking user-service for followers shows up as one parent span (client) with one child span (server), in two different services.

user-service publishes `user.followed` **directly** to SNS (no outbox), right after the follow is saved. The publish uses a context detached from the browser's connection (`context.WithoutCancel`) so a closed tab can't cancel it. That detached context still carries the request's span, so `SNSAttributes` adds the same `traceparent` the request had.

### Picking the trace up from SQS (feed-service, notification-service)

Both SNS → SQS subscriptions use **raw message delivery** (note 15): the SQS message body is exactly the event JSON, and SNS copies the message attributes (`event_type`, `traceparent`) to SQS message attributes. Two details make this work:

- SQS only returns attributes you ask for, so the consumer's `ReceiveMessage` sets `MessageAttributeNames: ["All"]`. Without it, `traceparent` silently disappears and every event starts a new trace.
- An SQS message holds at most **10 attributes**. We use 2 (3 if `tracestate` is ever set).

The consumer reads the attributes (`telemetry.ContextFromSQS`) and runs the handler inside a `post.created process` span (kind *Consumer*) whose parent is the publish span. A message without `traceparent` (sent before this change, or by anything that doesn't add it) is handled exactly as before, in a brand-new trace.

**Parent or link?** Here each message is handled on its own, so making the consumer span a *child* of the publish span gives one readable trace from the click to the last Redis write. OpenTelemetry's messaging guidance prefers **span links** when one span handles a *batch* of messages from many different traces: a span can't have many parents, but it can link to many. We receive one message at a time, so a parent is the simple, correct choice.

Each consumer also counts what it did: `snapshot_events_handled_total{result="ok"|"error"}`. A rising `error` count means events are heading for the DLQ.

`local/moto-check` has `TestSNSRawDeliveryForwardsTraceparent`, which proves the local fake AWS (Moto) forwards the attribute the same way, so the local demo shows the full trace.

## Interview talking points

_(Filled in during the milestone.)_

## How to tear down

_(Filled in during the milestone.)_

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

- **One click in a product touches dozens of services.** When checkout is slow, nobody can SSH into 400 pods and read logs by hand. A trace shows which of the 30 steps took the time; that is why Google built Dapper (the paper behind Zipkin, Jaeger and Tempo) for its own systems.
- **Failures in event-driven systems are silent.** An HTTP call fails loudly at the caller. A message that sits in a queue, or fails in a consumer three hops later, fails where nobody is looking. Carrying the trace through the outbox, SNS and SQS (as here) is what makes those failures findable at all.
- **You can't fix what you can't measure, and you can't page on a feeling.** SLOs ("99.9 % of feed requests succeed in under 300 ms") are written in metrics. Alerts on the error *share* (not on single errors) wake someone only when users are actually hurt; `for: 2m` stops a blip from waking anyone.
- **Faster incidents cost less.** The standard loop is: an **alert** (metrics) says something is wrong → a **dashboard** shows where → a **trace** shows which step → its **logs** show why. Each link saved minutes; at scale, minutes of downtime are money and trust. That loop is exactly what Grafana's linked data sources do here.
- **OpenTelemetry avoids lock-in.** Companies change vendors (Datadog, New Relic, Honeycomb, Grafana Cloud) for cost reasons. With OTel, the code stays the same and only the Collector's exporters change. That is why OTel is the second most active CNCF project after Kubernetes.
- **Cost is a real design constraint.** Big companies spend a noticeable share of their infrastructure budget on telemetry, so they control volume: route labels instead of raw paths (cardinality), no spans for probes and background polls, sampling of traces, short retention for detail and longer retention for aggregates. The same decisions, at small scale, are in this milestone.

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
- `InstrumentAWS` (and feed-service's Redis client) trace a call **only when it is part of a trace already** (`ChildSpansOnly`). Without that, two kinds of background call each became a one-span trace of their own: every empty SQS long poll (one every 20 s per consumer) and the Redis `ping` behind `/readyz` (every few seconds from kubelet and the ALB, 6 spans each while Redis was down). Tempo's trace list was mostly those. An `SQS.DeleteMessage` or `redis.pipeline` made while handling an event still shows up inside that event's trace. Found by the final review; pinned by `TestInstrumentAWSTracesOnlyInsideATrace` and `TestRedisPingOutsideATraceRecordsNoSpans`.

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

### The local stack (docker-compose)

`docker compose up -d --build` now also starts five containers, the same versions the EKS charts use. Data lives only in the containers and disappears with them.

| Container | Role | Open it |
|---|---|---|
| `otel-collector` | receives OTLP from the 4 services; sends traces to Tempo, logs to Loki (`observability/collector/config.yaml`) | (internal) |
| `tempo` | stores traces (`observability/tempo/config.yaml`) | through Grafana |
| `loki` | stores logs (the image's built-in single-process config) | through Grafana |
| `prometheus` | scrapes `:9464/metrics` every 15 s, evaluates the alert (`observability/prometheus/`) | http://localhost:9091 (`/alerts`, `/targets`) |
| `grafana` | one place for all three; no login locally | http://localhost:3000 |

Grafana (anonymous **admin**) and Prometheus are published on `127.0.0.1` only, so they're reachable from this laptop but not from anyone else on the same Wi-Fi.

Grafana's data sources are wired to each other (`observability/grafana/provisioning/`): a span has **Logs for this span** (Loki lines with the same `trace_id` from the same service) and **Related metrics** (that service's request rate and p95 latency around the span's time, `tracesToMetrics`), and a log line's `trace_id` opens its trace.

> Grafana expands `$VAR` and `${VAR}` in provisioning files as environment variables, so Grafana's own placeholders (`${__value.raw}`, `$__tags`) are written `$$…` there. Terraform adds one more layer: HCL turns `$${` into `${`, so `observability.tf` needs `$$${__value.raw}`. Getting it wrong doesn't error; the link is silently empty.

**Reading the headline trace.** Create a post (or run `scripts/seed.sh`), then in Grafana → Explore → Tempo run the TraceQL query `{name="post.created publish"}` and open a result. One trace (23 spans, 4 services, ~350 ms) shows, top to bottom:

```
post-service          POST /api/posts             the browser's request
post-service            S3.HeadObject             is the photo really uploaded?
post-service            BEGIN, INSERT x2, COMMIT  post + outbox row, one transaction
post-service            post.created publish      the relay, up to ~1 s later
post-service              SNS.Publish             with traceparent attached
feed-service              post.created process    picked up from SQS
feed-service                GetFollowers (gRPC) → user-service GetFollowers → SELECT
feed-service                redis.pipeline zadd   fan-out into followers' feeds
notification-service      post.created process    the same event, second queue
notification-service        GetFollowers (gRPC) → user-service → SELECT
notification-service        DynamoDB.PutItem      inbox entries
```

The gaps between the bars are the interesting part: the outbox poll and the SQS long poll show up as waiting time between spans, which is exactly the "where did the time go?" question tracing answers.

> Tempo's search results sometimes print the trace ID without its leading zero (31 characters). Use the 32-character ID from the trace view when searching Loki for `trace_id`.

**The dashboard** "Snapshot services" (folder *Snapshot*) follows the **RED method** for each service: **R**ate (requests per second), **E**rrors (share of 5xx), **D**uration (p95 latency). Below that: gRPC calls between services, events handled by result, and memory per service. 4xx responses (bad input, no token) are the client's fault and are not counted as errors.

**The alert** `SnapshotHighErrorRate` (`observability/prometheus/rules.yaml`) fires when more than 5 % of a service's requests fail with 5xx for 2 minutes. `for: 2m` means the condition must hold at every evaluation for 2 minutes. A single slow scrape or a deploy blip only makes it *pending*, never *firing*. `scripts/test-alerts.sh` unit-tests the rule with `promtool` (firing after 2 m, not before; 1 % doesn't fire; 4xx doesn't count; errors that stop resolve).

**Alert demo (local)**, measured on 2026-12-07:

1. `docker compose stop post-service`, then keep loading bob's home feed. feed-service can't fetch the posts and answers 502.
2. The alert went **pending** immediately and **firing** after **122 s**.
3. `docker compose start post-service`: it **resolved ~70 s** later (the 1-minute rate window has to roll past the errors).

Stopping the **collector** instead changes nothing for users: `GET /api/posts` kept answering 200 in ~1.5 ms; only telemetry is lost while it's down.

After editing `rules.yaml`, run `docker compose restart prometheus`: Prometheus reads rule files only at start (or on a reload).

Screenshots: `img/local-trace.png`, `img/local-dashboard.png`, `img/local-alert.png`.

### On Kubernetes: the shared Helm chart

Every service's pods (`deploy/charts/service`) now get:

- a `metrics` container port (9464) and a **PodMonitor**. prometheus-operator (part of kube-prometheus-stack) watches PodMonitor objects and turns each one into Prometheus scrape config. Adding a service needs no Prometheus edit: the chart ships its own "please scrape me" note.
  - *PodMonitor vs ServiceMonitor:* a ServiceMonitor finds pods through a Kubernetes Service and its port. Our Services are what the ALB's TargetGroupBinding points at, so giving them a metrics port is one mistake away from exposing it. A PodMonitor selects pods by label and needs no Service at all.
  - It relabels the pod label `app.kubernetes.io/name` into `service`, the same label the local Prometheus adds, so one dashboard and one alert rule work in both places.
- `OTEL_SERVICE_NAME`, `OTEL_EXPORTER_OTLP_ENDPOINT` (the in-cluster collector), and `OTEL_RESOURCE_ATTRIBUTES` with the pod name and namespace (from the Kubernetes downward API), so a trace says which pod handled each step.
- `terminationGracePeriodSeconds: 35` (was 30): 10 s preStop (ALB deregistration) + up to 20 s graceful shutdown + 3 s to flush the last spans and logs.

### On EKS: what Terraform installs (`infra/env/observability.tf`)

Four Helm releases in a `monitoring` namespace, the same way Argo CD and the load balancer controller are installed. Each chart's fixed settings are in `infra/env/helm-values/<chart>.yaml`, so they can be checked with `helm template` before any AWS spend:

| Release | Chart (version) | What runs |
|---|---|---|
| `kube-prometheus-stack` | prometheus-community (94.5.0) | Prometheus (6 h retention), Grafana, prometheus-operator, kube-state-metrics (Kubernetes objects as metrics), node-exporter (one per node: CPU, memory, disk). Alertmanager off. |
| `loki` | grafana-community (21.6.6) | Loki as **one** process (the chart's default is a 3-part scalable setup with caches, a gateway and a canary: all switched off) |
| `tempo` | grafana-community (3.2.1) | Tempo as one process |
| `otel-collector` | open-telemetry (0.184.3) | one Collector Deployment running `observability/collector/config.yaml`, the same file docker-compose uses |

Shared with the laptop setup: the alert rule file (`additionalPrometheusRulesMap`), both dashboards, the collector pipeline, and the data-source UIDs. "It works locally" therefore means the same config, not just similar config.

- **Grafana → CloudWatch:** a Pod Identity role `snapshot-grafana` with read-only CloudWatch actions powers the "Snapshot AWS" dashboard (RDS CPU/connections, SQS depth and DLQs, Lambda invocations/errors/duration). This is how the spec's "CloudWatch for AWS-managed services" lands in the same single pane.
- **Reaching Grafana:** `kubectl -n monitoring port-forward svc/kube-prometheus-stack-grafana 3000:80`, user `admin`, password from `terraform -chdir=infra/env output -raw grafana_password`. There's no load balancer and nothing public: port-forward tunnels through the Kubernetes API using your own AWS login.
- **Three nodes instead of two.** The stack adds ~2 GiB of memory requests and ~10 pods; a `c7i-flex.large` fits 29 pods. The real numbers are measured in the AWS session below.
- **Order:** `argocd_apps` depends on `kube_prometheus_stack`. The service chart now contains PodMonitors, so their CRD (the "PodMonitor" type itself) must exist before Argo CD syncs the apps. On destroy the apps go first, while the CRD still exists.

### The AWS proof session (2026-12-08)

`make up` finished unattended in 17 min (164 resources). What was checked, on real AWS:

- **Scraping:** Prometheus has 8 `snapshot` targets, all `UP` (4 services × 2 pods), found through the PodMonitors.
- **One trace across the whole system:** a post by alice through CloudFront is one trace of 22 spans in 4 services: post-service (HTTP, Postgres, outbox, `SNS.Publish`) → feed-service and notification-service (`post.created process` from SQS) → user-service (gRPC `GetFollowers`) → Redis and DynamoDB.

  ![Cross-service trace on EKS](img/eks-trace.png)
- **CloudWatch through Pod Identity works.** Grafana runs as the `snapshot-grafana` role, so the plan's IRSA fallback wasn't needed. RDS CPU, SQS depth, DLQs and Lambda all show data.

  ![Snapshot AWS dashboard](img/eks-aws-dashboard.png)
- **Alert demo:** with post-service scaled to 0 (Argo CD auto-sync paused first, or self-heal would undo it), bob's feed answered 502. The alert went `pending` after ~60 s and `firing` for `feed-service` at ~180 s (the 2-minute `for:` plus scrape and evaluation intervals). With post-service back at 2 and auto-sync restored, it resolved ~2 min later and Argo CD showed `Synced`/`Healthy`.

  ![Alert firing on EKS](img/eks-alert.png)

  ![Snapshot services dashboard during the demo](img/eks-dashboard.png)

**Measured** (Prometheus, working-set memory):

| Monitoring pod | Peak memory |
|---|---|
| Grafana (grafana container / whole pod incl. 2 sidecars at ~78 MiB each) | 265 MiB / 422 MiB |
| Prometheus | 398 MiB |
| Tempo | 163 MiB |
| Loki | 124 MiB |
| otel-collector | 30 MiB |
| operator, kube-state-metrics, node-exporter ×3 | 22–23 MiB, 10 MiB each |

The whole `monitoring` namespace uses ~1.2 GiB against ~111 MiB for the four app services: watching the app costs ten times the app. Memory *requests* per node: 6 %, 10 % and 24 % (the `c7i-flex.large` has 3.1 GiB allocatable, the two `m7i-flex.large` 6.9 GiB each). Nothing near the 85 % line, so no follow-up for the HPA milestone. **Cost:** the third spot node adds ~$0.06/h (spot ~$0.056–0.059/h for these types in ap-southeast-1), so a session is now ~$0.32/h.

**What only real AWS showed (and the fixes):**

1. **Grafana was OOMKilled** (exit 137) in a crash loop. Grafana 13 installs its bundled app plugins at every start, and that start-up spike peaked at 263 MiB against a 256 MiB limit. Fix: request 256 MiB, limit 512 MiB (`helm-values/kube-prometheus-stack.yaml`). Locally there was no limit, so it never showed.
2. **The memory panel showed the Kubernetes API server (1.2 GiB).** On EKS, kube-prometheus-stack's ServiceMonitors add a `service` label (the Kubernetes Service name) to *every* target, not just ours. The dashboard's "All" value was `.*`, so `process_resident_memory_bytes{service=~"$service"}` matched Prometheus, Grafana, kubelets and the API server too. Fix: remove the custom `allValue`. Grafana's default "All" expands to exactly the services in the dropdown. Lesson: a `.*` "All" means "anything with this label", and on a shared cluster that's far more than your app.
3. **The CloudWatch health check says "ERROR"** because it also tries CloudWatch *Logs* (`logs:DescribeLogGroups`), and our role only reads metrics. Left as is on purpose (least privilege): no dashboard panel uses CloudWatch Logs, and the metrics half of the check passes.
4. **Dashboards are mounted with `subPath`**, so editing their ConfigMap in a running cluster does nothing until Grafana restarts. Not a problem with Terraform (each `make up` starts fresh), but worth knowing when debugging.

## Interview talking points

- **"Three signals, one ID."** Metrics tell you *that* something is wrong, traces *where*, logs *why*. I linked them with the W3C `trace_id`: Grafana jumps from an alert's dashboard to a trace to its log lines.
- **Tracing across an outbox and a queue.** HTTP and gRPC propagate trace context automatically in headers. Asynchronous hops don't, so I saved the `traceparent` in the outbox row next to the event (same transaction), sent it as an SNS message attribute, enabled raw delivery so SQS keeps it, and started a *Consumer* span from it. Result: one trace from `POST /api/posts` to the follower's feed and inbox.
- **Old data during a rollout.** The new outbox column has a default of `{}`; events queued before the deploy, or sent without the attribute, just start a new trace. Tests cover both.
- **Telemetry must never take the app down.** Export is asynchronous and batched, the SDK never waits for the Collector, and shutdown has a 3 s budget inside a 35 s grace period. I proved it by stopping the Collector: the API kept answering 200 in ~1.5 ms.
- **Cardinality.** Labels use the route pattern (`/api/users/{id}`), never the path, because every distinct label value is a new time series. Unmatched paths get no route label.
- **Noise is a bug.** Probes, the SQS long poll and the Redis readiness ping were each creating traces, burying real ones. Fix: trace client calls only when they're part of an existing trace. The final review found it, and a test pins it.
- **Pull vs push.** Prometheus pulls metrics, so a dead pod shows as `up == 0`; traces and logs are pushed over OTLP. Metrics sit on their own port (9464) that the public load balancer never routes to.
- **Alerting on symptoms.** The alert is on the 5xx *share* per service for 2 minutes, not on any single error. The `for:` clause trades a little detection time for no false pages. The rule is unit-tested with `promtool`, and I demoed it firing (122 s) and resolving.
- **Same config in both places.** The collector pipeline, alert rule, dashboards and data-source UIDs are one set of files used by docker-compose and by Terraform/Helm on EKS, so "works locally" means the same config.
- **Cheap and disposable by design.** Everything runs in-cluster with no persistent volumes (nothing to orphan on `terraform destroy`), Grafana is reached by `kubectl port-forward` (no public endpoint), and AWS-managed services (RDS, SQS, Lambda) come from CloudWatch through a read-only Pod Identity role.
- **What I'd do at real scale:** tail-based sampling in the Collector, object storage (S3) for Loki and Tempo, Alertmanager routing to on-call, SLO-based burn-rate alerts, and recording rules for expensive dashboard queries.

## How to tear down

Nothing extra: `make down` as always.

- **No persistent volumes anywhere.** Prometheus, Loki, Tempo and Grafana keep data in `emptyDir` (the pod's own scratch space), so no EBS volume is created and none can be orphaned. The cost: all metrics, logs and traces disappear with the cluster, which matches the "throwaway data" rule (screenshots are the evidence that persists).
- **No load balancer** for Grafana (port-forward), so nothing for the LB controller to clean up.
- **Destroy order** is handled by `depends_on`: Argo CD apps (and their PodMonitors) are removed before kube-prometheus-stack. Helm never deletes the CRDs a chart installs (the PodMonitor, ServiceMonitor… types), on purpose: deleting a CRD deletes every object of that type in the cluster. Here they go away with the cluster itself.
- `make verify-clean` already flags unattached EBS volumes and leftover non-CI IAM roles, which covers `snapshot-grafana`.
- Locally: `docker compose down` removes the five observability containers with everything else; they have no volumes.

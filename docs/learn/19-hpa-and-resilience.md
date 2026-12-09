# 19. Horizontal Pod Autoscaler and Resilience Demos

## What it is

When real users hit a website, traffic is never flat: a post goes viral at lunch, then drops off at midnight, and servers or containers crash or get replaced during deploys. Three Kubernetes primitives work together to keep the app responsive and available without human intervention:

- **`metrics-server`:** a lightweight in-cluster thermometer that reads current CPU and memory from each node's kubelet and exposes it on the `metrics.k8s.io` API for `kubectl top` and HPA. It stores **no history** and draws no graphs (unlike Prometheus).
- **Horizontal Pod Autoscaler (HPA):** like a café manager watching how busy the baristas are and automatically calling in extra staff (`2` up to `6` pods) when CPU usage crosses a threshold (`70%`), then sending extra staff home once traffic stays quiet for a cooldown window (`60s` here).
- **PodDisruptionBudget (PDB):** a safety rule telling Kubernetes *"never leave the counter empty"* (`minAvailable: 1`). When Kubernetes voluntarily drains a node (for maintenance, upgrades, or cluster operations), it cannot evict the last healthy pod of a service until a replacement pod is `Ready` on another node.

## Why big tech uses it

- **Pay for peak only at peak:** running maximum capacity 24/7 wastes money; running fixed minimum capacity crashes during spikes. HPA scales capacity in proportion to demand within seconds.
- **Avoid GitOps tug-of-war:** when Argo CD enforces `selfHeal: true`, pinning `replicas: 2` in a `Deployment` causes Argo CD to revert HPA's scale-out decisions right back to `2`. Real platform teams either omit `spec.replicas` from the chart whenever HPA owns it (done here) or configure explicit Argo CD `ignoreDifferences`.
- **Safe maintenance on ephemeral/spot nodes:** clusters routinely drain nodes to patch OS kernels or rebalance workloads. Without a PDB, draining nodes hosting both pods of a small service can take the entire service offline at once.
- **Proof beats configuration:** configuring probes, graceful shutdown, HPA, and DLQs in YAML does not guarantee they work under stress. Teams run load tests (`k6`), intentional pod kills, and poison-message drills before trusting resilience in production.

## How it's wired here

### Shared Helm chart (`deploy/charts/service/`) & EKS `metrics-server`

- `infra/env/eks.tf`: enables the EKS managed addon `metrics-server = {}` alongside `vpc-cni`, `coredns`, and `kube-proxy`. AWS keeps its version aligned with EKS 1.37 automatically. Meanwhile, Prometheus (`kube-prometheus-stack`) stays responsible for historical metrics, Grafana dashboards, and alerting.

- `templates/hpa.yaml` (`autoscaling/v2`): rendered when `hpa.enabled: true`. Targets the service's `Deployment`, scales on CPU `AverageUtilization` (comparing live pod CPU usage from `metrics-server` against `resources.requests.cpu: 50m`, so `70%` triggers around `35m`/pod), and sets `behavior.scaleDown.stabilizationWindowSeconds: 60` (shorter than Kubernetes's 300-second default so demos scale down within ~1–2 minutes).
- `deploy/values/feed-service.yaml`: enables HPA on the hot read path (`minReplicas: 2`, `maxReplicas: 6`, `70%` CPU target, `60s` scale-down window).
- `templates/deployment.yaml`: wraps `replicas: {{ .Values.replicas }}` in `{{- if not .Values.hpa.enabled }}` so Argo CD `selfHeal` never fights HPA on `feed-service`, while `post-service`, `user-service`, and `notification-service` stay pinned at `2` replicas.
- `templates/pdb.yaml` (`policy/v1`): enabled by default (`pdb.enabled: true`, `minAvailable: 1`) for all four services, matching selector `app.kubernetes.io/name: {{ .Release.Name }}`.
- Verified locally with `bash scripts/test-chart.sh` (`helm lint` + `helm template` checks across all four services and feature toggles).

### Repeatable resilience demos (`scripts/demos/`)

- **Load generator (`scripts/demos/load-feed.js` + `demo-hpa.sh`):** runs Grafana `k6` (`grafana/k6:2.4.0`) in Docker from your laptop against `GET /api/feed` (through CloudFront → ALB on AWS, or `http://localhost:5173` locally) with Bob's access token passed cleanly via environment inheritance (never in process arguments or logs). In `MODE=hpa`, traffic ramps up to push `feed-service` over 70% CPU (`35m`) so HPA scales pods up from `2` toward `6`, then scales back down after `60s` of calm.
- **Zero-downtime pod kill (`scripts/demos/demo-kill-pod.sh`):** drives steady traffic (`MODE=steady`, threshold `http_req_failed == 0`) while deleting one live `feed-service` pod mid-flight and checking `PodDisruptionBudget` across all four services. Requests never drop because: (1) Kubernetes marks the pod `Terminating` and immediately stops sending new traffic, (2) `preStop: sleep 10` keeps serving in-flight connections while the AWS Load Balancer Controller finishes deregistering the IP from the ALB target group, (3) `terminationGracePeriodSeconds: 35` lets HTTP + telemetry finish flushing, and (4) `elbv2.k8s.aws/pod-readiness-gate-inject: enabled` ensures replacement pods only count as `Ready` after passing ALB target health checks.
- **Poison message isolation (`scripts/demos/demo-poison-dlq.sh`):** injects one deliberately invalid JSON message into `snapshot-feed` (works on AWS and locally via `MOTO_ENDPOINT`). Because `feed-service` fails to parse it (`json.Unmarshal`), it logs the error and refuses to call `DeleteMessage`. After `maxReceiveCount = 5` failed deliveries (`infra/env/messaging.tf`), SQS automatically moves the message to `snapshot-feed-dlq` so healthy messages keep flowing; the script verifies its arrival and deletes it afterwards so the DLQ stays clean at `0`. Tested offline via `bash scripts/demos/demo-poison-dlq_test.sh`.

## Interview talking points

- **What does `metrics-server` do if Prometheus is already installed?** `metrics-server` feeds real-time CPU/memory snapshots directly to the Kubernetes control plane (`metrics.k8s.io`) for `kubectl top` and default CPU/RAM HPA. **Prometheus** lives a layer above: it scrapes historical time series for Grafana dashboards and alerts, and Kubernetes HPA does not query Prometheus by default. Big-tech clusters run **both** side by side; when teams want to autoscale on custom metrics (HTTP requests/sec, SQS queue depth), they add a bridge such as **KEDA** or **`prometheus-adapter`**.
- **Why omit `Deployment.spec.replicas` when enabling HPA with Argo CD?** With `selfHeal: true`, Argo CD treats Git as the single source of truth. If `spec.replicas: 2` stays in the rendered Deployment, every HPA scale-out triggers an OutOfSync state and Argo CD reverts the Deployment back to 2 pods. Omitting `spec.replicas` whenever `hpa.enabled: true` hands ownership cleanly to the Kubernetes HPA controller.
- **How does HPA compute target CPU?** HPA compares **actual CPU usage** against **`resources.requests.cpu`** (NOT `limits`). With `requests.cpu: 50m` and target `70%`, average usage above `35m` across existing pods triggers HPA to calculate `ceil(currentReplicas * currentMetric / desiredMetric)` and add pods up to `maxReplicas`.
- **What does a PodDisruptionBudget protect—and what doesn't it protect?** PDB (`minAvailable: 1`) blocks **voluntary** disruptions (kubectl drain, cluster upgrade, node pool rebalance) from taking the last healthy pod down simultaneously. It does **not** stop **involuntary** failures like AWS reclaiming a Spot EC2 instance after its 2-minute notice or hardware crashes—for those, multiple replicas spread across nodes (`maxUnavailable: 0` + readiness probes) provide protection.
- **How does Kubernetes replace a pod with 0% dropped requests behind an ALB?** Killing a pod triggers four coordinated events in parallel: Kubernetes removes the pod from Endpoints while `preStop: sleep 10` buys time for the AWS Load Balancer Controller to deregister the target IP from the ALB; existing requests finish inside the pod's graceful shutdown budget (`35s`); meanwhile a second replica keeps serving, and the replacement pod is held back by the ALB **pod readiness gate** until the ALB health check itself turns green.
- **How do you prevent one malformed message from stalling a whole queue?** Set `maxReceiveCount` (here `5`) + a Dead-Letter Queue (`snapshot-feed-dlq`), keep `visibility_timeout_seconds` (`30s`) longer than the handler timeout (`10s` + `5s` delete = `15s`), and never delete failed messages. Bad messages fail fast 5 times, get quarantined in the DLQ with an alert/metric (`ApproximateNumberOfMessagesVisible`), and normal events continue unhindered.

## AWS proof (2026-12-09)

Run against `https://d24d7ir7wlfd4w.cloudfront.net` (3 Spot nodes: `c7i-flex.large` / `m7i-flex.large`, `165` Terraform resources created in `17m19s`):

| Check | Measured result | Evidence |
|---|---|---|
| **Baseline (`metrics-server`, HPA, PDB, Argo CD)** | `kubectl top nodes`: 3%–4% CPU, 13%–16% RAM across 3 nodes; `kubectl top pods -n snapshot` responsive; `feed-service` HPA `cpu: 2%/70%`, `min 2 / max 6`, `REPLICAS 2`; all 4 services have PDB (`MIN AVAILABLE 1`, `ALLOWED DISRUPTIONS 1`); all 5 Argo CD apps `Synced` / `Healthy` | CLI verified |
| **Demo 1 (`demo-hpa.sh`: `k6` `MODE=hpa`, `MAX_VUS=50`)** | `51,115` requests (`300.65 req/s` avg, ~`325 req/s` peak on Grafana), `102,230/102,230` checks passed, **`0.00%` failed**, end-to-end p95 = `285.07 ms` (in-pod server p95 ~`4.82 ms`). HPA scaled `feed-service` **`2 -> 5 -> 6` pods** (CPU peaked at **`260%/70%`** at 5 pods), Argo CD stayed **`Synced / Healthy`** (zero replica fight), and HPA scaled smoothly back **`6 -> 5 -> 2`** ~1m50s after load stopped | [eks-hpa-scale.png](img/eks-hpa-scale.png) |
| **Demo 2 (`demo-kill-pod.sh`: `k6` `MODE=steady`, `8 VUs`, `75s`)** | Deleted live `pod/feed-service-64477d9fb5-f5ls8` mid-traffic; replacement rolled out in ~11s (`deployment "feed-service" successfully rolled out`). `2,051/2,051` requests (`27.26 req/s`) succeeded: **`0.00%` `http_req_failed`**, `4,102/4,102` checks (`100%`), p95 = `104.01 ms`; all 4 PDBs healthy (`ALLOWED DISRUPTIONS 1`) | CLI verified |
| **Demo 3 (`demo-poison-dlq.sh`)** | Sent malformed JSON (`poison-demo-1796806646-148615`) to `snapshot-feed`. Loki showed 5 `*json.SyntaxError` logs (`decode event: unexpected end of JSON input`) spaced 30s apart; arrived in `snapshot-feed-dlq` and deleted cleanly in `2m37s` (`ApproximateNumberOfMessages=0`) | [eks-poison-dlq.png](img/eks-poison-dlq.png) |
| **Teardown (`make down && make verify-clean`)** | `Destroy complete! Resources: 165 destroyed.` in `14m07s`; `verify-clean.sh` confirmed **`clean: nothing billable left`** | CLI verified |

![Grafana Snapshot services during k6 HPA load spike](img/eks-hpa-scale.png)

![Grafana Explore Loki showing 5 SQS poison-message failures before DLQ isolation](img/eks-poison-dlq.png)

## How to tear down

- `metrics-server` is installed inside `module.eks` as an EKS managed addon (no separate Helm release, no PVCs), so it is destroyed automatically when `make down` destroys the EKS cluster.
- Chart objects (`HorizontalPodAutoscaler`, `PodDisruptionBudget`) live inside the `snapshot` namespace and are managed by the Argo CD `argocd_apps` Helm release. During `make down`, Terraform destroys `argocd_apps` first, whose finalizers delete every Kubernetes Deployment, HPA, and PDB cleanly before the EKS cluster is torn down.

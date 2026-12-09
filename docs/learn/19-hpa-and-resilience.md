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

## Interview talking points

- **What does `metrics-server` do if Prometheus is already installed?** `metrics-server` feeds real-time CPU/memory snapshots directly to the Kubernetes control plane (`metrics.k8s.io`) for `kubectl top` and default CPU/RAM HPA. **Prometheus** lives a layer above: it scrapes historical time series for Grafana dashboards and alerts, and Kubernetes HPA does not query Prometheus by default. Big-tech clusters run **both** side by side; when teams want to autoscale on custom metrics (HTTP requests/sec, SQS queue depth), they add a bridge such as **KEDA** or **`prometheus-adapter`**.
- **Why omit `Deployment.spec.replicas` when enabling HPA with Argo CD?** With `selfHeal: true`, Argo CD treats Git as the single source of truth. If `spec.replicas: 2` stays in the rendered Deployment, every HPA scale-out triggers an OutOfSync state and Argo CD reverts the Deployment back to 2 pods. Omitting `spec.replicas` whenever `hpa.enabled: true` hands ownership cleanly to the Kubernetes HPA controller.
- **How does HPA compute target CPU?** HPA compares **actual CPU usage** against **`resources.requests.cpu`** (NOT `limits`). With `requests.cpu: 50m` and target `70%`, average usage above `35m` across existing pods triggers HPA to calculate `ceil(currentReplicas * currentMetric / desiredMetric)` and add pods up to `maxReplicas`.
- **What does a PodDisruptionBudget protect—and what doesn't it protect?** PDB (`minAvailable: 1`) blocks **voluntary** disruptions (kubectl drain, cluster upgrade, node pool rebalance) from taking the last healthy pod down simultaneously. It does **not** stop **involuntary** failures like AWS reclaiming a Spot EC2 instance after its 2-minute notice or hardware crashes—for those, multiple replicas spread across nodes (`maxUnavailable: 0` + readiness probes) provide protection.

## How to tear down

- `metrics-server` is installed inside `module.eks` as an EKS managed addon (no separate Helm release, no PVCs), so it is destroyed automatically when `make down` destroys the EKS cluster.
- Chart objects (`HorizontalPodAutoscaler`, `PodDisruptionBudget`) live inside the `snapshot` namespace and are managed by the Argo CD `argocd_apps` Helm release. During `make down`, Terraform destroys `argocd_apps` first, whose finalizers delete every Kubernetes Deployment, HPA, and PDB cleanly before the EKS cluster is torn down.

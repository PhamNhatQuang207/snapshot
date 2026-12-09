# Milestone 6: HPA and Resilience Demos — design

Date: 2026-12-09. Status: draft for owner approval.
Parent spec (binding): `2026-10-26-devops-learning-platform-design.md` §6 ("Horizontal Pod Autoscaler on at least the hot read path (feed-service)") and §7 Phase 10 ("Scaling & resilience demos: load test, HPA scaling, killing pods, a poison message landing in the DLQ").
Agreed order of remaining milestones: **HPA and resilience demos (this)** → Ansible.

## 1. Intent

Snapshot runs four Go microservices on EKS behind CloudFront and an ALB, backed by Argo CD GitOps and SNS → SQS fan-out. Every piece is wired for production-style resilience (`preStop: sleep 10`, ALB pod readiness gates, two replicas per service, DLQs after five failures), yet none of it has been proven under real load or failure on AWS.

This milestone adds Kubernetes autoscaling (`metrics-server`, `HorizontalPodAutoscaler`) and disruption protection (`PodDisruptionBudget`), then runs three repeatable demos against live AWS to verify that:
- `feed-service` (the hot read path) scales out automatically under real HTTP load and scales back down once traffic subsides — without Argo CD fighting HPA over `spec.replicas`;
- killing a live pod during steady traffic produces zero failed requests (`0%` error rate);
- a malformed poison message on SQS is isolated into `snapshot-feed-dlq` after 5 failed attempts without blocking healthy events.

Why: in DevOps interviews, explaining *how* HPA avoids fighting GitOps, why `metrics-server` runs alongside Prometheus, how a pod drains cleanly behind an ALB, and how DLQs isolate poison pills is much stronger when backed by tested manifests and live AWS evidence.

## 2. Decisions made with the owner

| # | Decision | Choice |
|---|---|---|
| D1 | HPA and PDB scope | **HPA on `feed-service` (`minReplicas: 2`, `maxReplicas: 6`, `70%` CPU) + `PodDisruptionBudget` (`minAvailable: 1`) on all four services**, with the shared chart supporting HPA on any service via values. |
| D2 | Load generator | **Grafana `k6` run via Docker from the owner's laptop**, hitting `GET /api/feed` through CloudFront (so the full CloudFront → ALB → EKS path is tested; also works against `http://localhost:5173`). |

## 3. Approaches considered

- **A. EKS managed addon `metrics-server` + omit `spec.replicas` when `hpa.enabled: true` (chosen).** Matches existing EKS managed addons (`vpc-cni`, `coredns`, `kube-proxy`), stays version-aligned with EKS 1.37 automatically, and removes `Deployment.spec.replicas` whenever HPA owns scaling so Argo CD `selfHeal: true` never overwrites HPA's replica count. Simplest to operate and matches Kubernetes + Argo CD official guidance.
- **B. Helm-installed `metrics-server` in `addons.tf` + Argo CD `ignoreDifferences` on `/spec/replicas` with `RespectIgnoreDifferences=true`.** Adds another Helm chart version to maintain and depends on brittle Argo CD diff-exclusion flags. Dropped.
- **C. Custom-metrics HPA via `prometheus-adapter` or KEDA (scaling on HTTP RPS or SQS queue depth).** Valuable in production for I/O-bound workloads or queue workers, but heavy for three small spot nodes and beyond first-principles Kubernetes HPA scope. Documented in learning note 19 under how production differs. Dropped.

## 4. Goals

1. **`metrics-server` EKS managed addon** in `infra/env/eks.tf`:
   - Add `metrics-server = {}` to `module.eks.addons` so Kubernetes exposes `metrics.k8s.io` for `kubectl top` and HPA.
   - Kept distinct from Prometheus: `metrics-server` stores only live CPU/RAM snapshots in memory for scheduling and HPA decisions, whereas Prometheus stores historical metrics for Grafana dashboards and alerting.
   - Fallback: only if EKS 1.37 in `ap-southeast-1` does not offer the managed addon at apply time, switch cleanly to the upstream `metrics-server` Helm chart in `infra/env/addons.tf`.

2. **Shared Helm chart (`deploy/charts/service/`) updates:**
   - `templates/hpa.yaml`: render an `autoscaling/v2` `HorizontalPodAutoscaler` when `.Values.hpa.enabled` is `true`, targeting `apps/v1` `Deployment` `{{ .Release.Name }}`, scaling on `cpu` `AverageUtilization` (default `70` on the existing `50m` CPU request → `35m`/pod threshold), with configurable `behavior.scaleDown.stabilizationWindowSeconds` (default `60` so scale-down completes within ~1–2 minutes during demos instead of Kubernetes's 300-second default).
   - `templates/deployment.yaml`: guard `replicas: {{ .Values.replicas }}` behind `{{- if not .Values.hpa.enabled }}` so Argo CD `selfHeal: true` and HPA never tug-of-war over replica count.
   - `templates/pdb.yaml`: render a `policy/v1` `PodDisruptionBudget` when `.Values.pdb.enabled` is `true` (default `true`, `minAvailable: 1`) selecting `app.kubernetes.io/name: {{ .Release.Name }}`. Protects all four two-replica services during voluntary disruptions (node drains/upgrades) on spot nodes.
   - `values.yaml`: add defaults for `hpa` (`enabled: false`, `minReplicas: 2`, `maxReplicas: 6`, `targetCPUUtilizationPercentage: 70`, `scaleDownStabilizationSeconds: 60`) and `pdb` (`enabled: true`, `minAvailable: 1`).
   - `deploy/values/feed-service.yaml`: enable `hpa` (`enabled: true`, `minReplicas: 2`, `maxReplicas: 6`, `targetCPUUtilizationPercentage: 70`, `scaleDownStabilizationSeconds: 60`).
   - Automated Helm template verification test script (mirroring `scripts/verify-clean_test.sh`) asserting that `feed-service` renders an HPA, renders a PDB, and omits `Deployment.spec.replicas`, while the other three services render `Deployment.spec.replicas: 2`, render a PDB, and omit HPA.

3. **Repeatable demo scripts in `scripts/demos/`:**
   - `scripts/demos/load-feed.js`: Grafana `k6` script calling `GET ${BASE_URL}/api/feed` with `Authorization: Bearer ${TOKEN}`, checking HTTP `200` and a valid JSON `posts` array, supporting `MODE=hpa` (ramp-up, hold, ramp-down stages) and `MODE=steady` (constant VUs with threshold `http_req_failed: ['rate==0']` for zero-downtime proof).
   - `scripts/demos/demo-hpa.sh`: resolves target base URL (from `terraform -chdir=infra/env output -raw cloudfront_domain`, or `http://localhost:5173`) and obtains Bob's access token automatically (via Secrets Manager + Cognito `admin-initiate-auth` with `jq -n`, or local `mock-oauth2`, never printing passwords or JWTs to stdout), launches `grafana/k6` in Docker (`MODE=hpa`), and watches `kubectl -n snapshot get hpa,pods` as `feed-service` scales up from `2` to `4–6` pods and back to `2`.
   - `scripts/demos/demo-kill-pod.sh`: runs `k6` in `MODE=steady` against `/api/feed`, deletes one live `feed-service` pod mid-run (`kubectl -n snapshot delete pod`), waits for replacement rollout readiness, verifies `k6` reports `0%` failed requests (proving `preStop: sleep 10`, ALB deregistration, ALB pod readiness gates, and multi-replica HA), and prints `kubectl -n snapshot get pdb` across all four services.
   - `scripts/demos/demo-poison-dlq.sh`: injects one intentionally malformed JSON payload directly into the `snapshot-feed` SQS queue (supporting both live AWS and local Moto via `MOTO_ENDPOINT`), observes consumer error logs and SQS retry attempts until `maxReceiveCount = 5` (~2.5 minutes with the 30-second visibility timeout), verifies the exact payload arrived in `snapshot-feed-dlq`, and removes the test message afterwards so the DLQ returns cleanly to `0`.

4. **AWS live proof session:**
   - Bring up the stack with `make up` (after owner approval), verify `kubectl top nodes`, `kubectl top pods -n snapshot`, `kubectl -n snapshot get hpa,pdb`, and confirm Argo CD shows `Synced` and `Healthy` while `feed-service` HPA runs.
   - Run all three demos (`demo-hpa.sh`, `demo-kill-pod.sh`, `demo-poison-dlq.sh`) on live AWS, capture terminal/Grafana screenshots in `docs/learn/img/` as interview evidence, and ensure all 3 spot nodes comfortably hold `metrics-server` plus scaled `feed-service` pods.
   - Tear down cleanly with `make down` and `make verify-clean`.

5. **Learning note `docs/learn/19-hpa-and-resilience.md`:**
   - Written with standard headings (`What it is`, `Why big tech uses it`, `How it's wired here`, `Interview talking points`, `How to tear down`) plus the recorded AWS proof session.
   - Explains `metrics-server` vs Prometheus (and KEDA / custom metrics), how HPA computes replicas from `resources.requests.cpu`, why removing `spec.replicas` prevents Argo CD `selfHeal` tug-of-war, `PodDisruptionBudget` limits on Spot instances (voluntary vs involuntary eviction), the zero-downtime pod termination sequence behind ALB, and SQS DLQ poison-message isolation.

6. **Documentation wrap-up:**
   - Update `CLAUDE.md` and `README.md` status/layout tables once Milestone 6 is verified and torn down.

## 5. Non-goals

- Cluster Autoscaler or Karpenter node-level autoscaling (node group stays fixed at `min_size = 3, max_size = 4` spots).
- Vertical Pod Autoscaler (VPA).
- KEDA or `prometheus-adapter` custom/external metrics scaling (covered conceptually in note 19 only).
- Chaos engineering frameworks (Chaos Mesh, Gremlin, AWS Fault Injection Service).
- Modifying Go service application code (probes, graceful shutdown, `preStop`, OTel metrics/logs, and SQS retry/error handling are already implemented).
- Redesigning existing Grafana dashboards or adding new Prometheus alert rules.

## 6. Anti-goals (failure even if it "works")

- Adding fake CPU-spin or debug endpoints to Go services just to force HPA to trigger: scaling must be driven by real `GET /api/feed` traffic.
- Argo CD `selfHeal` reverting `feed-service` replicas back to 2 while HPA is scaling out.
- Printing `demo_password`, Cognito tokens, or secrets to stdout, logs, or committed files inside any demo script.
- Leaving poison messages sitting in `snapshot-feed-dlq` or orphaned containers/pods running after demos finish.
- Any billable AWS resource surviving `make down` and `make verify-clean`.

## 7. Constraints

- **AWS Free plan:** keep existing free-tier-eligible spot instance types (`c7i-flex.large`, `m7i-flex.large`); always ask the owner before `terraform apply`, `make up`, `make down`, or `git push`.
- **Unattended lifecycle:** `make up`, `make down`, and `make verify-clean` must stay fully automated and exit clean.
- **Git workflow:** work exclusively on branch `milestone-6` branched from `origin/main`, and merge changes via pull request into `main`.
- **Chart/CI compatibility:** Helm template changes must keep all four service releases valid in Argo CD and existing CI workflows green.

## 8. Left to the builder

- Exact `k6` VU counts and stage durations needed for real `GET /api/feed` requests to push `feed-service` reliably above 70% CPU (`35m`) without saturating `post-service` or the owner's internet connection.
- Exact shared helper structure (if any) used by `scripts/demos/demo-*.sh` to resolve Cognito/local tokens and SQS URLs.
- Exact evidence screenshots captured under `docs/learn/img/`.

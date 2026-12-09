# Milestone 6: HPA and Resilience Demos Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking. `CLAUDE.md` rules take precedence: inside this approved plan, work without pausing after every step, but **ASK** before every push, `terraform apply`, `make up`/`make down`, and any other AWS change.

**Goal:** Add EKS `metrics-server`, Kubernetes `HorizontalPodAutoscaler` (`feed-service`) and `PodDisruptionBudget` (all four services) to the shared Helm chart without Argo CD replica fights, plus three repeatable resilience demos (`k6` HPA load test, zero-downtime kill-pod test, SQS poison-message DLQ test) proven on live AWS and documented in `docs/learn/19-hpa-and-resilience.md`.

**Architecture:** EKS managed addon `metrics-server` exposes `metrics.k8s.io` alongside Prometheus. The shared Helm chart renders `autoscaling/v2` HPA (omitting `Deployment.spec.replicas` when `hpa.enabled: true` so Argo CD `selfHeal: true` never fights HPA) and `policy/v1` PDB (`minAvailable: 1`). Repeatable scripts in `scripts/demos/` drive real `GET /api/feed` traffic via Dockerized Grafana `k6` (`grafana/k6:2.4.0`) through CloudFront and inject a malformed SQS message into `snapshot-feed` to prove DLQ isolation.

**Tech Stack:** Terraform AWS EKS module `~> 21.29` (EKS 1.37, managed addon `metrics-server` `v0.9.1-eksbuild.2`), Helm (`autoscaling/v2`, `policy/v1`), Argo CD (`selfHeal: true`), Grafana `k6` (`grafana/k6:2.4.0` in Docker), AWS CLI + `jq` + `kubectl`.

**Spec:** `docs/superpowers/specs/2026-12-09-milestone-6-hpa-resilience-design.md`

## Global Constraints

- Work on branch `milestone-6` (created from `origin/main` `5701fe4`); push only via PR into `main` after owner approval.
- Tick `- [x]` in this plan as steps complete and include ticks in commits.
- Before every commit: read `git status --short`; stage only the task's files plus this plan (never `.playwright-mcp/`, Terraform plan/state files, or `lambdas/thumbnail/dist/`). Commit identity: `PhamNhatQuang207 <156569397+PhamNhatQuang207@users.noreply.github.com>`.
- TDD: write the failing test first, verify it fails, write minimal implementation, verify it passes.
- Every task updates `docs/learn/19-hpa-and-resilience.md` under the five exact headings (`## What it is`, `## Why big tech uses it`, `## How it's wired here`, `## Interview talking points`, `## How to tear down`).
- Fixed values:
  - `feed-service` HPA: `minReplicas: 2`, `maxReplicas: 6`, `targetCPUUtilizationPercentage: 70` (on existing `50m` CPU request -> `35m`/pod), `scaleDownStabilizationSeconds: 60`.
  - PDB (all 4 services): `enabled: true`, `minAvailable: 1`, selector `app.kubernetes.io/name: {{ .Release.Name }}`.
  - `Deployment.spec.replicas`: rendered ONLY when `not .Values.hpa.enabled`.
  - `k6` Docker image: `grafana/k6:2.4.0`.
  - Never print `demo_password` or Cognito JWTs to stdout or logs; pass `TOKEN` to `docker run` via environment variable inheritance (`TOKEN="$bob_token" docker run ... -e TOKEN ...`) so `ps aux` never reveals the JWT.
  - Never add fake CPU-burn endpoints or modify Go service code.

## Review Focus

1. **Argo CD `selfHeal` vs HPA:** `feed-service` rendered `Deployment` MUST NOT contain `replicas:`, while `post-service`, `user-service`, `notification-service` MUST contain `replicas: 2`. Pinned by `scripts/test-chart.sh`.
2. **Zero leaked secrets in demo scripts:** `TOKEN` and `demo_password` are never echoed and never passed as literal CLI flag values to `docker run`.
3. **Clean DLQ after Demo 3:** `demo-poison-dlq.sh` deletes the exact test poison message by `ReceiptHandle` after proving arrival, leaving `snapshot-feed-dlq` at `0`. Pinned by `scripts/demos/demo-poison-dlq_test.sh`.
4. **Teardown hygiene:** `metrics-server` is an EKS managed addon inside `module.eks` (destroyed automatically with the cluster); no PVCs, no extra load balancers, `make verify-clean` stays green.

## File Map

| Path | Responsibility |
|---|---|
| `deploy/charts/service/values.yaml` | Add default `hpa` (off by default) and `pdb` (`minAvailable: 1`, on by default) settings |
| `deploy/charts/service/templates/deployment.yaml` | Guard `spec.replicas` behind `{{- if not .Values.hpa.enabled }}` so Argo CD never fights HPA |
| `deploy/charts/service/templates/hpa.yaml` | `autoscaling/v2` `HorizontalPodAutoscaler` template gated on `.Values.hpa.enabled` |
| `deploy/charts/service/templates/pdb.yaml` | `policy/v1` `PodDisruptionBudget` template gated on `.Values.pdb.enabled` |
| `deploy/values/feed-service.yaml` | Enable HPA (`minReplicas: 2`, `maxReplicas: 6`, `70%` CPU, `60s` scale-down window) |
| `scripts/test-chart.sh` | Automated `helm lint` + `helm template` assertions for all 4 services and toggles |
| `infra/env/eks.tf` | Enable EKS managed addon `metrics-server = {}` |
| `scripts/demos/lib.sh` | Shared helpers to resolve base URL, Cognito/local Bob token, and SQS queue URLs safely |
| `scripts/demos/load-feed.js` | Grafana `k6` load script (`MODE=hpa` ramp and `MODE=steady` constant traffic) |
| `scripts/demos/demo-hpa.sh` | Orchestrates `k6` load against `/api/feed` and observes HPA scale-out and scale-in |
| `scripts/demos/demo-kill-pod.sh` | Deletes one `feed-service` pod under steady `k6` load and verifies `0%` errors + PDB health |
| `scripts/demos/demo-poison-dlq.sh` | Injects one malformed JSON message to `snapshot-feed`, waits for DLQ delivery, cleans up |
| `scripts/demos/demo-poison-dlq_test.sh` | Unit test for `demo-poison-dlq.sh` using fake `aws` and `sleep` binaries |
| `docs/learn/19-hpa-and-resilience.md` | Learning note + AWS proof session table + interview talking points |
| `docs/learn/img/` | Terminal/Grafana screenshots (`eks-hpa-scale.png`, `eks-poison-dlq.png`) |
| `CLAUDE.md`, `README.md` | Wrap-up milestone status, layout, commands, and links |

---

### Task 1: Shared Helm chart (`hpa.yaml`, `pdb.yaml`, `deployment.yaml` guard) + `feed-service` values + `scripts/test-chart.sh` + Note 19 scaffold

**Files:**
- Create: `scripts/test-chart.sh`
- Create: `deploy/charts/service/templates/hpa.yaml`
- Create: `deploy/charts/service/templates/pdb.yaml`
- Create: `docs/learn/19-hpa-and-resilience.md`
- Modify: `deploy/charts/service/values.yaml:1-41`
- Modify: `deploy/charts/service/templates/deployment.yaml:1-16`
- Modify: `deploy/values/feed-service.yaml:1-10`

**Interfaces:**
- Produces:
  - Helm values contract `hpa: { enabled, minReplicas, maxReplicas, targetCPUUtilizationPercentage, scaleDownStabilizationSeconds }` and `pdb: { enabled, minAvailable }` consumed by Argo CD (`infra/env/addons.tf`) and tested by `scripts/test-chart.sh`.

- [x] **Step 1: Write the failing test `scripts/test-chart.sh`**

Create `scripts/test-chart.sh` (executable):

```bash
#!/usr/bin/env bash
# Verify the shared service Helm chart renders valid manifests across all four services:
# - feed-service enables HPA (autoscaling/v2), PDB (policy/v1), and omits Deployment.spec.replicas
#   so Argo CD selfHeal never fights HPA.
# - post/user/notification services render Deployment.spec.replicas: 2, PDB, and no HPA.
# - Disabling hpa or pdb toggles restores Deployment.spec.replicas and omits the disabled objects.
set -euo pipefail
cd "$(dirname "$0")/.."

chart="deploy/charts/service"

extract_deployment_spec() {
  awk '
    /^---/ { in_dep = 0; in_spec = 0 }
    /^kind: Deployment$/ { in_dep = 1 }
    in_dep && /^spec:$/ { in_spec = 1; next }
    in_spec && /^[a-zA-Z]/ { in_spec = 0 }
    in_spec { print }
  '
}

assert_contains() {
  local name="$1" pattern="$2" text="$3"
  if ! grep -Eq "$pattern" <<<"$text"; then
    echo "FAIL [$name]: expected pattern '$pattern'" >&2
    exit 1
  fi
}

assert_not_contains() {
  local name="$1" pattern="$2" text="$3"
  if grep -Eq "$pattern" <<<"$text"; then
    echo "FAIL [$name]: unexpected pattern '$pattern'" >&2
    exit 1
  fi
}

for svc in feed-service post-service user-service notification-service; do
  helm lint "$chart" -f "deploy/values/${svc}.yaml" >/dev/null
  rendered="$(helm template "$svc" "$chart" -f "deploy/values/${svc}.yaml")"
  dep_spec="$(extract_deployment_spec <<<"$rendered")"

  assert_contains "$svc has PDB" '^kind: PodDisruptionBudget$' "$rendered"
  assert_contains "$svc PDB minAvailable" '^\s*minAvailable: 1$' "$rendered"

  if [ "$svc" = "feed-service" ]; then
    assert_contains "feed has HPA" '^kind: HorizontalPodAutoscaler$' "$rendered"
    assert_contains "feed HPA apiVersion" '^apiVersion: autoscaling/v2$' "$rendered"
    assert_contains "feed HPA minReplicas" '^\s*minReplicas: 2$' "$rendered"
    assert_contains "feed HPA maxReplicas" '^\s*maxReplicas: 6$' "$rendered"
    assert_contains "feed HPA cpu target" '^\s*averageUtilization: 70$' "$rendered"
    assert_contains "feed HPA scaleDown stabilization" '^\s*stabilizationWindowSeconds: 60$' "$rendered"
    assert_not_contains "feed Deployment omits replicas" '^\s*replicas:' "$dep_spec"
  else
    assert_not_contains "$svc has no HPA" '^kind: HorizontalPodAutoscaler$' "$rendered"
    assert_contains "$svc Deployment has replicas: 2" '^\s*replicas: 2$' "$dep_spec"
  fi
  echo "ok   $svc default render"
done

feed_no_hpa="$(helm template feed-service "$chart" -f deploy/values/feed-service.yaml --set hpa.enabled=false)"
assert_not_contains "feed --set hpa.enabled=false omits HPA" '^kind: HorizontalPodAutoscaler$' "$feed_no_hpa"
assert_contains "feed --set hpa.enabled=false restores replicas" '^\s*replicas: 2$' "$(extract_deployment_spec <<<"$feed_no_hpa")"
echo "ok   feed-service with hpa.enabled=false"

feed_no_pdb="$(helm template feed-service "$chart" -f deploy/values/feed-service.yaml --set pdb.enabled=false)"
assert_not_contains "feed --set pdb.enabled=false omits PDB" '^kind: PodDisruptionBudget$' "$feed_no_pdb"
echo "ok   feed-service with pdb.enabled=false"
```

- [x] **Step 2: Run the test to verify it fails**

Run:
```bash
chmod +x scripts/test-chart.sh && bash scripts/test-chart.sh
```
Expected: FAIL (`FAIL [feed-service has PDB]: expected pattern '^kind: PodDisruptionBudget$'`).

- [x] **Step 3: Implement chart updates and `feed-service` values**

1. Modify `deploy/charts/service/values.yaml` (append after line 41):

```yaml
# HorizontalPodAutoscaler: off by default; when enabled, Deployment omits spec.replicas so Argo CD
# selfHeal does not overwrite HPA's scaling decisions.
hpa:
  enabled: false
  minReplicas: 2
  maxReplicas: 6
  targetCPUUtilizationPercentage: 70
  scaleDownStabilizationSeconds: 60

# PodDisruptionBudget: prevents voluntary disruptions (node drains/maintenance) from taking all pods down at once.
pdb:
  enabled: true
  minAvailable: 1
```

2. Modify `deploy/charts/service/templates/deployment.yaml` line 8:

Replace:
```yaml
spec:
  replicas: {{ .Values.replicas }}
  selector:
```
With:
```yaml
spec:
  {{- if not .Values.hpa.enabled }}
  # Omitted when HPA is enabled so Argo CD selfHeal never fights HPA over replica count.
  replicas: {{ .Values.replicas }}
  {{- end }}
  selector:
```

3. Create `deploy/charts/service/templates/hpa.yaml`:

```yaml
{{- if .Values.hpa.enabled }}
apiVersion: autoscaling/v2
kind: HorizontalPodAutoscaler
metadata:
  name: {{ .Release.Name }}
  labels:
    app.kubernetes.io/name: {{ .Release.Name }}
spec:
  scaleTargetRef:
    apiVersion: apps/v1
    kind: Deployment
    name: {{ .Release.Name }}
  minReplicas: {{ .Values.hpa.minReplicas }}
  maxReplicas: {{ .Values.hpa.maxReplicas }}
  metrics:
    - type: Resource
      resource:
        name: cpu
        target:
          type: Utilization
          averageUtilization: {{ .Values.hpa.targetCPUUtilizationPercentage }}
  behavior:
    scaleDown:
      # Shorter than Kubernetes's 300s default so scale-in completes promptly after traffic drops.
      stabilizationWindowSeconds: {{ .Values.hpa.scaleDownStabilizationSeconds }}
{{- end }}
```

4. Create `deploy/charts/service/templates/pdb.yaml`:

```yaml
{{- if .Values.pdb.enabled }}
apiVersion: policy/v1
kind: PodDisruptionBudget
metadata:
  name: {{ .Release.Name }}
  labels:
    app.kubernetes.io/name: {{ .Release.Name }}
spec:
  minAvailable: {{ .Values.pdb.minAvailable }}
  selector:
    matchLabels:
      app.kubernetes.io/name: {{ .Release.Name }}
{{- end }}
```

5. Modify `deploy/values/feed-service.yaml` (append after line 10):

```yaml
# Scale the hot read path under load (70% of 50m CPU request = 35m/pod).
hpa:
  enabled: true
  minReplicas: 2
  maxReplicas: 6
  targetCPUUtilizationPercentage: 70
  scaleDownStabilizationSeconds: 60
```

- [x] **Step 4: Run `scripts/test-chart.sh` to verify it passes**

Run:
```bash
bash scripts/test-chart.sh
```
Expected:
```
ok   feed-service default render
ok   post-service default render
ok   user-service default render
ok   notification-service default render
ok   feed-service with hpa.enabled=false
ok   feed-service with pdb.enabled=false
```

- [x] **Step 5: Scaffold `docs/learn/19-hpa-and-resilience.md`**

Create `docs/learn/19-hpa-and-resilience.md` with all five required headings (`## What it is`, `## Why big tech uses it`, `## How it's wired here`, `## Interview talking points`, `## How to tear down`) and fill in the HPA, PDB, and Argo CD `selfHeal` vs HPA sections cleanly in plain language.

- [x] **Step 6: Tick Task 1 checkboxes in plan and commit**

Verify `git status --short` shows only Task 1 files + this plan (`.playwright-mcp/` untouched), then commit:

```bash
git add deploy/charts/service/values.yaml \
  deploy/charts/service/templates/deployment.yaml \
  deploy/charts/service/templates/hpa.yaml \
  deploy/charts/service/templates/pdb.yaml \
  deploy/values/feed-service.yaml \
  scripts/test-chart.sh \
  docs/learn/19-hpa-and-resilience.md \
  docs/superpowers/plans/2026-12-09-milestone-6-hpa-resilience.md
git commit -m "feat(chart): add HPA and PodDisruptionBudget templates"
```

---

### Task 2: EKS `metrics-server` managed addon + Terraform static validation + Note 19 update

**Files:**
- Modify: `infra/env/eks.tf:26-32`
- Modify: `docs/learn/19-hpa-and-resilience.md`

**Interfaces:**
- Produces: EKS `metrics.k8s.io` API (`metrics-server` managed addon) consumed by `kubectl top` and `autoscaling/v2` HPA on EKS.

- [x] **Step 1: Verify baseline check fails before adding addon**

Run:
```bash
grep -c 'metrics-server' infra/env/eks.tf || true
```
Expected: `0`.

- [x] **Step 2: Enable `metrics-server` in `infra/env/eks.tf`**

Modify `infra/env/eks.tf` inside `addons = { ... }`:

```hcl
  addons = {
    vpc-cni                = { before_compute = true } # pod networking: every pod gets a VPC IP; must exist before nodes join
    eks-pod-identity-agent = { before_compute = true } # lets pods assume IAM roles without access keys
    kube-proxy             = {}                        # routes Service IPs to pods on each node
    coredns                = {}                        # in-cluster DNS (post-service.snapshot.svc.cluster.local)
    metrics-server         = {}                        # live CPU/RAM for `kubectl top` and HPA (separate from Prometheus)
  }
```

- [x] **Step 3: Run Terraform formatting and validation**

Run:
```bash
bash scripts/build-thumbnail-lambda.sh
terraform -chdir=infra/env fmt -check
terraform -chdir=infra/env validate
```
Expected: `Success! The configuration is valid.` (and exit 0). Also run `tflint` if initialized/available locally: `terraform -chdir=infra/env init -backend=false -input=false && terraform -chdir=infra/env validate`.

- [x] **Step 4: Update `docs/learn/19-hpa-and-resilience.md`**

Add the `metrics-server` vs Prometheus explanation (real-time autoscaling API vs long-term time-series/dashboards/alerting, plus when companies bridge them with KEDA or `prometheus-adapter`) to `## What it is`, `## How it's wired here`, and `## Interview talking points`, plus note under `## How to tear down` that `metrics-server` is an EKS managed addon destroyed automatically with `module.eks`.

- [x] **Step 5: Tick Task 2 checkboxes in plan and commit**

```bash
git status --short
git add infra/env/eks.tf docs/learn/19-hpa-and-resilience.md docs/superpowers/plans/2026-12-09-milestone-6-hpa-resilience.md
git commit -m "feat(infra): enable EKS metrics-server managed addon"
```

---

### Task 3: Repeatable demo scripts (`scripts/demos/`) + automated tests + Note 19 update

**Files:**
- Create: `scripts/demos/demo-poison-dlq_test.sh`
- Create: `scripts/demos/lib.sh`
- Create: `scripts/demos/load-feed.js`
- Create: `scripts/demos/demo-hpa.sh`
- Create: `scripts/demos/demo-kill-pod.sh`
- Create: `scripts/demos/demo-poison-dlq.sh`
- Modify: `docs/learn/19-hpa-and-resilience.md`

**Interfaces:**
- Consumes: Task 1 HPA/PDB deployment on `feed-service`, Cognito / `mock-oauth2`, and SQS `snapshot-feed` / `snapshot-feed-dlq` (`infra/env/outputs.tf` keys `cloudfront_domain`, `cognito_user_pool_id`, `cognito_client_id`, `demo_password`, `feed_queue_url`, `feed_dlq_url`).
- Produces: Three runnable, secret-safe demo scripts under `scripts/demos/` + automated test suite `scripts/demos/demo-poison-dlq_test.sh`.

- [x] **Step 1: Write the failing test `scripts/demos/demo-poison-dlq_test.sh`**

Create `scripts/demos/demo-poison-dlq_test.sh` (executable):

```bash
#!/usr/bin/env bash
# Tests demo-poison-dlq.sh with fake `aws` and `sleep` binaries so it never hits AWS or waits.
# Usage: bash scripts/demos/demo-poison-dlq_test.sh
set -euo pipefail
cd "$(dirname "$0")/../.."

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
mkdir "$tmp/bin"

cat > "$tmp/bin/aws" <<'FAKE'
#!/usr/bin/env bash
set -euo pipefail
printf '%s\n' "$*" >> "$STATE.calls"

endpoint=""
if [ "${1:-}" = "--endpoint-url" ]; then
  endpoint="$2"
  shift 2
fi

case "$1 $2" in
  "sqs send-message")
    body=""
    while [ $# -gt 0 ]; do
      if [ "$1" = "--message-body" ]; then
        body="$2"
        break
      fi
      shift
    done
    printf '%s' "$body" > "$STATE.sent"
    echo '{"MessageId":"fake-msg-1"}'
    ;;
  "sqs receive-message")
    polls=$(($(cat "$STATE.polls" 2>/dev/null || echo 0) + 1))
    echo "$polls" > "$STATE.polls"
    if [ "${DLQ_NEVER_ARRIVES:-0}" = "1" ] || [ "$polls" -lt "${ARRIVE_ON_POLL:-3}" ]; then
      echo '{}'
    else
      sent="$(cat "$STATE.sent")"
      jq -n --arg body "$sent" '{Messages: [{MessageId: "dlq-1", ReceiptHandle: "rh-poison-123", Body: $body}]}'
    fi
    ;;
  "sqs delete-message")
    printf '%s\n' "$*" > "$STATE.deleted"
    ;;
  "sqs get-queue-attributes")
    if [ -f "$STATE.deleted" ]; then
      echo '0'
    else
      echo '1'
    fi
    ;;
  *)
    echo "unexpected aws call: $*" >&2
    exit 1
    ;;
esac
FAKE

cat > "$tmp/bin/sleep" <<'FAKE'
#!/usr/bin/env bash
echo "$1" >> "$STATE.sleeps"
FAKE
chmod +x "$tmp/bin/aws" "$tmp/bin/sleep"

reset_state() {
  rm -f "$tmp/state.calls" "$tmp/state.polls" "$tmp/state.sent" "$tmp/state.deleted" "$tmp/state.sleeps"
}

# 1) Happy path: poison message sent, arrives in DLQ on poll 3, deleted cleanly.
reset_state
out="$(env PATH="$tmp/bin:$PATH" STATE="$tmp/state" \
  FEED_QUEUE_URL="https://sqs.test/1/snapshot-feed" \
  FEED_DLQ_URL="https://sqs.test/1/snapshot-feed-dlq" \
  ARRIVE_ON_POLL=3 POLL_INTERVAL=1 MAX_WAIT_SECONDS=30 \
  scripts/demos/demo-poison-dlq.sh 2>&1)"

if [[ "$out" != *"arrived in DLQ"* ]] || [[ "$out" != *"deleted"* ]]; then
  echo "FAIL happy path output unexpected: $out" >&2
  exit 1
fi
if ! grep -q "rh-poison-123" "$tmp/state.deleted"; then
  echo "FAIL happy path did not delete exact ReceiptHandle" >&2
  exit 1
fi
# Payload must be invalid JSON (so feed-service cannot unmarshal it).
if jq -e . "$tmp/state.sent" >/dev/null 2>&1; then
  echo "FAIL sent payload must be invalid JSON, got: $(cat "$tmp/state.sent")" >&2
  exit 1
fi
echo "ok   poison message lands in DLQ and is cleaned up"

# 2) Timeout path: exits non-zero if message never arrives in DLQ.
reset_state
code=0
out_fail="$(env PATH="$tmp/bin:$PATH" STATE="$tmp/state" \
  FEED_QUEUE_URL="https://sqs.test/1/snapshot-feed" \
  FEED_DLQ_URL="https://sqs.test/1/snapshot-feed-dlq" \
  DLQ_NEVER_ARRIVES=1 POLL_INTERVAL=1 MAX_WAIT_SECONDS=2 \
  scripts/demos/demo-poison-dlq.sh 2>&1)" || code=$?
if [ "$code" -eq 0 ]; then
  echo "FAIL timeout path should exit non-zero" >&2
  exit 1
fi
echo "ok   timeout fails cleanly when DLQ message does not arrive"

# 3) Moto endpoint forwarding.
reset_state
env PATH="$tmp/bin:$PATH" STATE="$tmp/state" \
  MOTO_ENDPOINT="http://localhost:5000" \
  FEED_QUEUE_URL="http://localhost:5000/000000000000/snapshot-feed" \
  FEED_DLQ_URL="http://localhost:5000/000000000000/snapshot-feed-dlq" \
  ARRIVE_ON_POLL=1 POLL_INTERVAL=1 MAX_WAIT_SECONDS=10 \
  scripts/demos/demo-poison-dlq.sh >/dev/null
if ! grep -q -- "--endpoint-url http://localhost:5000" "$tmp/state.calls"; then
  echo "FAIL MOTO_ENDPOINT was not forwarded to aws --endpoint-url" >&2
  exit 1
fi
echo "ok   MOTO_ENDPOINT sets --endpoint-url"
```

- [x] **Step 2: Run the test to verify it fails**

Run:
```bash
chmod +x scripts/demos/demo-poison-dlq_test.sh && bash scripts/demos/demo-poison-dlq_test.sh
```
Expected: FAIL (`scripts/demos/demo-poison-dlq.sh: No such file or directory`).

- [x] **Step 3: Create `scripts/demos/lib.sh`**

Create `scripts/demos/lib.sh`:

```bash
#!/usr/bin/env bash
# Shared helpers for Snapshot resilience demos. Never prints passwords or JWTs.

DEMO_ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
DEMO_REGION="${AWS_REGION:-ap-southeast-1}"
DEMO_K6_IMAGE="${K6_IMAGE:-grafana/k6:2.4.0}"

demo_tf_output() {
  terraform -chdir="$DEMO_ROOT_DIR/infra/env" output -raw "$1"
}

demo_resolve_base_url() {
  local arg="${1:-${BASE_URL:-}}"
  if [ -n "$arg" ]; then
    printf '%s\n' "${arg%/}"
    return
  fi
  local domain
  domain="$(demo_tf_output cloudfront_domain)"
  printf 'https://%s\n' "$domain"
}

demo_is_local_url() {
  [[ "$1" =~ ^https?://(localhost|127\.0\.0\.1)(:|/|$) ]]
}

# Prints only the access token to stdout; callers capture it into a variable and never echo it.
demo_get_bob_token() {
  local base="$1"
  if demo_is_local_url "$base"; then
    local token_url="${AUTH_TOKEN_URL:-http://localhost:8090/default/token}"
    curl -fsS -X POST "$token_url" \
      --data-urlencode grant_type=password \
      --data-urlencode username=bob \
      --data-urlencode password=local \
      --data-urlencode client_id=snapshot-local \
      --data-urlencode scope=openid | jq -er '.access_token'
    return
  fi

  local pool_id client_id password
  pool_id="$(demo_tf_output cognito_user_pool_id)"
  client_id="$(demo_tf_output cognito_client_id)"
  password="$(demo_tf_output demo_password)"

  aws cognito-idp admin-initiate-auth --region "$DEMO_REGION" \
    --user-pool-id "$pool_id" --client-id "$client_id" \
    --auth-flow ADMIN_USER_PASSWORD_AUTH \
    --auth-parameters "$(jq -n --arg u "bob" --arg p "$password" '{USERNAME: $u, PASSWORD: $p}')" \
    --query AuthenticationResult.AccessToken --output text
}

demo_sqs_aws() {
  if [ -n "${MOTO_ENDPOINT:-}" ]; then
    aws --endpoint-url "$MOTO_ENDPOINT" --region "$DEMO_REGION" "$@"
  else
    aws --region "$DEMO_REGION" "$@"
  fi
}

demo_resolve_sqs_urls() {
  if [ -z "${FEED_QUEUE_URL:-}" ]; then
    if [ -n "${MOTO_ENDPOINT:-}" ]; then
      FEED_QUEUE_URL="$(demo_sqs_aws sqs get-queue-url --queue-name snapshot-feed --query QueueUrl --output text)"
    else
      FEED_QUEUE_URL="$(demo_tf_output feed_queue_url)"
    fi
  fi
  if [ -z "${FEED_DLQ_URL:-}" ]; then
    if [ -n "${MOTO_ENDPOINT:-}" ]; then
      FEED_DLQ_URL="$(demo_sqs_aws sqs get-queue-url --queue-name snapshot-feed-dlq --query QueueUrl --output text)"
    else
      FEED_DLQ_URL="$(demo_tf_output feed_dlq_url)"
    fi
  fi
  export FEED_QUEUE_URL FEED_DLQ_URL
}
```

- [x] **Step 4: Create `scripts/demos/load-feed.js`**

Create `scripts/demos/load-feed.js`:

```javascript
import http from 'k6/http';
import { check, sleep } from 'k6';

const baseUrl = (__ENV.BASE_URL || '').replace(/\/+$/, '');
const token = __ENV.TOKEN || '';
const mode = __ENV.MODE || 'hpa';

if (!baseUrl || !token) {
  throw new Error('BASE_URL and TOKEN environment variables are required');
}

const maxVUs = Number(__ENV.MAX_VUS || 50);
const holdDuration = __ENV.HOLD_DURATION || '2m';
const steadyVUs = Number(__ENV.VUS || 8);
const steadyDuration = __ENV.DURATION || '75s';

export const options =
  mode === 'steady'
    ? {
        vus: steadyVUs,
        duration: steadyDuration,
        thresholds: {
          http_req_failed: ['rate==0'],
          checks: ['rate==1'],
        },
      }
    : {
        stages: [
          { duration: '20s', target: Math.max(1, Math.ceil(maxVUs / 2)) },
          { duration: '20s', target: maxVUs },
          { duration: holdDuration, target: maxVUs },
          { duration: '10s', target: 0 },
        ],
        thresholds: {
          http_req_failed: ['rate<0.01'],
        },
      };

export default function () {
  const res = http.get(`${baseUrl}/api/feed`, {
    headers: { Authorization: `Bearer ${token}` },
  });

  check(res, {
    'status is 200': (r) => r.status === 200,
    'body has posts array': (r) => {
      try {
        const body = r.json();
        return Array.isArray(body && body.posts);
      } catch (_) {
        return false;
      }
    },
  });

  sleep(mode === 'steady' ? 0.2 : 0.05);
}
```

- [x] **Step 5: Create `scripts/demos/demo-hpa.sh`, `demo-kill-pod.sh`, and `demo-poison-dlq.sh`**

1. Create `scripts/demos/demo-hpa.sh` (executable):

```bash
#!/usr/bin/env bash
# Demo 1: Drive real GET /api/feed load through CloudFront (or localhost) with Dockerized k6
# so feed-service HPA scales out above 2 replicas and back down to 2 afterwards.
# Usage: scripts/demos/demo-hpa.sh [base_url]
set -euo pipefail
source "$(dirname "$0")/lib.sh"

base_url="$(demo_resolve_base_url "${1:-}")"
max_vus="${MAX_VUS:-50}"
hold_duration="${HOLD_DURATION:-2m}"

echo "Target: $base_url (MODE=hpa, MAX_VUS=$max_vus, HOLD_DURATION=$hold_duration)"
bob_token="$(demo_get_bob_token "$base_url")"

watch_pid=""
cleanup() {
  if [ -n "$watch_pid" ]; then
    kill "$watch_pid" 2>/dev/null || true
    wait "$watch_pid" 2>/dev/null || true
  fi
}
trap cleanup EXIT

if ! demo_is_local_url "$base_url"; then
  echo "--- Baseline HPA & pods ---"
  kubectl -n snapshot get hpa feed-service
  kubectl -n snapshot get pods -l app.kubernetes.io/name=feed-service
  (
    while true; do
      sleep 15
      printf '[%s] ' "$(date +%H:%M:%S)"
      kubectl -n snapshot get hpa feed-service --no-headers || true
    done
  ) &
  watch_pid=$!
fi

docker_net=()
if demo_is_local_url "$base_url"; then
  docker_net=(--network host)
fi

# Pass TOKEN via env inheritance so ps aux never displays the JWT.
BASE_URL="$base_url" TOKEN="$bob_token" MODE=hpa MAX_VUS="$max_vus" HOLD_DURATION="$hold_duration" \
  docker run --rm "${docker_net[@]}" \
    -v "$DEMO_ROOT_DIR/scripts/demos:/demos:ro" \
    -e BASE_URL -e TOKEN -e MODE -e MAX_VUS -e HOLD_DURATION \
    "$DEMO_K6_IMAGE" run /demos/load-feed.js

if ! demo_is_local_url "$base_url"; then
  echo "--- Load ended; waiting up to 180s for HPA scale-in back to 2 pods ---"
  kubectl -n argocd get application feed-service || true
  for _ in $(seq 1 12); do
    sleep 15
    printf '[%s] ' "$(date +%H:%M:%S)"
    kubectl -n snapshot get hpa feed-service --no-headers
    replicas="$(kubectl -n snapshot get hpa feed-service -o jsonpath='{.status.currentReplicas}')"
    if [ "$replicas" = "2" ]; then
      echo "HPA scaled back in cleanly to 2 replicas."
      break
    fi
  done
  kubectl -n snapshot get pods -l app.kubernetes.io/name=feed-service
fi
```

2. Create `scripts/demos/demo-kill-pod.sh` (executable):

```bash
#!/usr/bin/env bash
# Demo 2: Kill one live feed-service pod during steady CloudFront GET /api/feed traffic and prove
# 0% failed requests (rate==0) thanks to preStop sleep 10, ALB pod readiness gate, and 2 replicas.
# Also inspects PodDisruptionBudgets across all 4 services.
# Usage: scripts/demos/demo-kill-pod.sh [base_url]
set -euo pipefail
source "$(dirname "$0")/lib.sh"

base_url="$(demo_resolve_base_url "${1:-}")"
vus="${VUS:-8}"
duration="${DURATION:-75s}"

echo "Target: $base_url (MODE=steady, VUS=$vus, DURATION=$duration)"
bob_token="$(demo_get_bob_token "$base_url")"

if ! demo_is_local_url "$base_url"; then
  echo "--- PodDisruptionBudgets across all 4 services ---"
  kubectl -n snapshot get pdb
  ready_count="$(kubectl -n snapshot get pods -l app.kubernetes.io/name=feed-service --field-selector=status.phase=Running --no-headers | wc -l | tr -d ' ')"
  if [ "$ready_count" -lt 2 ]; then
    echo "Expected at least 2 running feed-service pods before kill-pod demo, got $ready_count" >&2
    exit 1
  fi
fi

docker_net=()
if demo_is_local_url "$base_url"; then
  docker_net=(--network host)
fi

BASE_URL="$base_url" TOKEN="$bob_token" MODE=steady VUS="$vus" DURATION="$duration" \
  docker run --rm "${docker_net[@]}" \
    -v "$DEMO_ROOT_DIR/scripts/demos:/demos:ro" \
    -e BASE_URL -e TOKEN -e MODE -e VUS -e DURATION \
    "$DEMO_K6_IMAGE" run /demos/load-feed.js &
k6_pid=$!

sleep 15
if ! demo_is_local_url "$base_url"; then
  victim="$(kubectl -n snapshot get pods -l app.kubernetes.io/name=feed-service -o jsonpath='{.items[0].metadata.name}')"
  echo "--- Deleting live pod $victim mid-traffic ---"
  kubectl -n snapshot delete pod "$victim" --wait=false
  kubectl -n snapshot rollout status deploy/feed-service --timeout=120s
  kubectl -n snapshot get pdb
else
  echo "--- Local mode: restarting one feed-service container ---"
  docker compose -f "$DEMO_ROOT_DIR/docker-compose.yml" restart feed-service
fi

wait "$k6_pid"
echo "Zero-downtime check PASSED: k6 exited 0 (http_req_failed == 0%)."
```

3. Create `scripts/demos/demo-poison-dlq.sh` (executable):

```bash
#!/usr/bin/env bash
# Demo 3: Inject one intentionally malformed JSON payload directly into snapshot-feed, wait for
# feed-service to fail maxReceiveCount=5 attempts, confirm the message arrived in snapshot-feed-dlq,
# and delete it so the DLQ returns cleanly to 0.
# Usage: scripts/demos/demo-poison-dlq.sh
set -euo pipefail
source "$(dirname "$0")/lib.sh"

demo_resolve_sqs_urls

max_wait="${MAX_WAIT_SECONDS:-240}"
poll_interval="${POLL_INTERVAL:-10}"
marker="poison-demo-$(date +%s)-$$"
# Deliberately truncated JSON (invalid syntax + missing required fields) so consumer fails deterministically.
payload="{\"poison\":true,\"marker\":\"$marker\""

echo "Sending poison message ($marker) to $FEED_QUEUE_URL..."
demo_sqs_aws sqs send-message --queue-url "$FEED_QUEUE_URL" --message-body "$payload" >/dev/null

echo "Waiting up to ${max_wait}s for 5 delivery attempts -> DLQ ($FEED_DLQ_URL)..."
deadline=$((SECONDS + max_wait))
found_receipt=""

while [ "$SECONDS" -lt "$deadline" ]; do
  resp="$(demo_sqs_aws sqs receive-message \
    --queue-url "$FEED_DLQ_URL" \
    --max-number-of-messages 10 \
    --wait-time-seconds 5)"
  found_receipt="$(jq -r --arg m "$marker" '.Messages[]? | select(.Body | contains($m)) | .ReceiptHandle' <<<"$resp" | head -n1)"
  if [ -n "$found_receipt" ]; then
    echo "Poison message ($marker) arrived in DLQ."
    break
  fi
  sleep "$poll_interval"
done

if [ -z "$found_receipt" ]; then
  echo "Timed out after ${max_wait}s waiting for $marker in $FEED_DLQ_URL" >&2
  exit 1
fi

demo_sqs_aws sqs delete-message --queue-url "$FEED_DLQ_URL" --receipt-handle "$found_receipt"
remaining="$(demo_sqs_aws sqs get-queue-attributes \
  --queue-url "$FEED_DLQ_URL" \
  --attribute-names ApproximateNumberOfMessages \
  --query 'Attributes.ApproximateNumberOfMessages' --output text)"
echo "Poison message deleted from DLQ cleanly (ApproximateNumberOfMessages=$remaining)."
```

Make all demo scripts executable:
```bash
chmod +x scripts/demos/lib.sh scripts/demos/demo-hpa.sh scripts/demos/demo-kill-pod.sh scripts/demos/demo-poison-dlq.sh
```

- [x] **Step 6: Verify demo script syntax, unit tests, and k6 script**

Run:
```bash
bash -n scripts/demos/*.sh
bash scripts/demos/demo-poison-dlq_test.sh
docker run --rm -v "$PWD/scripts/demos:/demos:ro" -e BASE_URL=http://localhost -e TOKEN=test grafana/k6:2.4.0 inspect /demos/load-feed.js >/dev/null
```
Expected: all commands exit `0`; `demo-poison-dlq_test.sh` prints 3 `ok` lines; `k6 inspect` parses cleanly.

- [x] **Step 7: Update `docs/learn/19-hpa-and-resilience.md`**

Document how the three demos work (`k6` stages, zero-downtime termination path `SIGTERM` -> `preStop: sleep 10` -> ALB deregistration -> `pod-readiness-gate`, and SQS `maxReceiveCount = 5` poison-message DLQ isolation).

- [x] **Step 8: Tick Task 3 checkboxes in plan and commit**

```bash
git status --short
git add scripts/demos/ docs/learn/19-hpa-and-resilience.md docs/superpowers/plans/2026-12-09-milestone-6-hpa-resilience.md
git commit -m "feat(demos): add k6 HPA, kill-pod, and SQS poison DLQ demo scripts"
```

---

### Task 4: Push PR for Argo CD + AWS live proof session (owner approval required)

Needs: Tasks 1–3 merged to `main` FIRST (ASK owner before pushing!) because Argo CD watches `targetRevision = "main"`, then `make up` (ASK owner before running!).

- [x] **Step 1: Push `milestone-6` and merge PR into `main` so Argo CD sees the new Helm chart**

ASK the owner before running `git push -u origin milestone-6`, then open the PR:
```bash
git push -u origin milestone-6
gh pr create --base main --head milestone-6 \
  --title "feat(resilience): add EKS metrics-server, HPA/PDB chart, and demo scripts" \
  --body "Adds EKS metrics-server, feed-service HPA (min 2 max 6), PDB (minAvailable 1) for all services, and scripts/demos/ before live AWS verification."
```
Wait for CI (`terraform` check) to pass and the owner to merge the PR into `main`, then sync the branch:
```bash
git fetch origin && git rebase origin/main
```

- [x] **Step 2: Bring up the AWS environment**

ASK the owner before running `AWS_PROFILE=quang-son-free-acc make up`. Wait for `make up` to complete unattended and print the CloudFront URL + seed verification.

- [x] **Step 3: Verify cluster baseline**

Run:
```bash
aws eks update-kubeconfig --name snapshot --region ap-southeast-1
kubectl top nodes
kubectl top pods -n snapshot
kubectl -n snapshot get hpa,pdb,pods
kubectl -n argocd get applications
```
Expected: `metrics-server` answers `kubectl top`; `feed-service` HPA shows real CPU percentage (not `<unknown>`); all 4 services show `PDB` with `MIN AVAILABLE 1`, `ALLOWED DISRUPTIONS 1`; all Argo CD apps are `Synced` and `Healthy`.

- [x] **Step 4: Run Demo 1 — HPA scale-out and scale-in**

Run:
```bash
AWS_PROFILE=quang-son-free-acc scripts/demos/demo-hpa.sh
```
(If `MAX_VUS=50` does not push CPU above 70%/`35m`, rerun with `MAX_VUS=100 HOLD_DURATION=3m` and record the tuning.)
Verify:
- `feed-service` scales from `2` up to `4–6` pods.
- `kubectl -n argocd get application feed-service` stays `Synced` / `Healthy` (no replica tug-of-war).
- After load ends (~1–2 minutes), HPA scales `feed-service` back to `2` pods.
Capture evidence screenshot/Grafana view to `docs/learn/img/eks-hpa-scale.png`.

- [x] **Step 5: Run Demo 2 — Zero-downtime kill-pod**

Run:
```bash
AWS_PROFILE=quang-son-free-acc scripts/demos/demo-kill-pod.sh
```
Expected: `k6` exits `0` with `http_req_failed: 0.00%`, replacement `feed-service` pod reaches `Ready`, and `kubectl -n snapshot get pdb` stays healthy across all 4 services.

- [x] **Step 6: Run Demo 3 — Poison message -> SQS DLQ**

Run:
```bash
AWS_PROFILE=quang-son-free-acc scripts/demos/demo-poison-dlq.sh
```
Expected: poison message fails 5 times (visible in Grafana Loki `{service_name="feed-service"} |= "event handling failed"` and `snapshot_events_handled_total{result="error"}`), lands in `snapshot-feed-dlq`, and is deleted cleanly (`ApproximateNumberOfMessages=0`). Capture evidence screenshot `docs/learn/img/eks-poison-dlq.png`.

- [x] **Step 7: Record live AWS proof in `docs/learn/19-hpa-and-resilience.md`**

Add an `AWS proof` section/table to `docs/learn/19-hpa-and-resilience.md` with measured pod counts, peak CPU %, `k6` RPS / p95 latency / `0.00%` failed requests, DLQ transit time, and Argo CD status.

- [x] **Step 8: Tear down AWS and verify clean**

ASK the owner before running:
```bash
AWS_PROFILE=quang-son-free-acc make down
AWS_PROFILE=quang-son-free-acc make verify-clean
```
Expected: `Destroy complete!` and `clean: nothing billable left`.

- [x] **Step 9: Tick Task 4 checkboxes in plan and commit**

```bash
git status --short
git add docs/learn/19-hpa-and-resilience.md docs/learn/img/ docs/superpowers/plans/2026-12-09-milestone-6-hpa-resilience.md
git commit -m "docs: record Milestone 6 AWS proof"
```

---

### Task 5: Final wrap-up & documentation

**Files:**
- Modify: `CLAUDE.md`
- Modify: `README.md`
- Modify: `docs/learn/19-hpa-and-resilience.md`

- [x] **Step 1: Run local verification suite**

```bash
bash scripts/test-chart.sh
bash scripts/demos/demo-poison-dlq_test.sh
bash scripts/verify-clean_test.sh
bash scripts/build-thumbnail-lambda.sh
terraform -chdir=infra/env fmt -check
terraform -chdir=infra/env validate
```
Expected: every check exits `0`.

- [x] **Step 2: Update `CLAUDE.md`**

Update `CLAUDE.md` to list Milestone 6 under Completed milestones, set Remaining milestones to `1. Ansible.`, update `Latest plan` to `docs/superpowers/plans/2026-12-09-milestone-6-hpa-resilience.md`, mention `hpa.yaml`/`pdb.yaml` under `deploy/` or commands table (`bash scripts/test-chart.sh`, `bash scripts/demos/demo-poison-dlq_test.sh`).

- [x] **Step 3: Update `README.md`**

Update `README.md` Status table with Milestone 6, change Remaining milestones to Ansible, add an `HPA & Resilience demos` note showing `scripts/test-chart.sh` and `scripts/demos/`, and add `[19 · HPA and resilience demos](docs/learn/19-hpa-and-resilience.md)` + spec/plan links.

- [x] **Step 4: Polish `docs/learn/19-hpa-and-resilience.md`**

Record the `make down && make verify-clean` result row in the AWS proof table and verify all 5 standard headings (`## What it is`, `## Why big tech uses it`, `## How it's wired here`, `## Interview talking points`, `## How to tear down`) are complete and jargon-free.

- [x] **Step 5: Tick Task 5 checkboxes, commit, and open final PR**

```bash
git status --short
git add CLAUDE.md README.md docs/learn/19-hpa-and-resilience.md docs/superpowers/plans/2026-12-09-milestone-6-hpa-resilience.md
git commit -m "docs: complete Milestone 6"
```
ASK the owner before running `git push -u origin milestone-6` and opening the final Milestone 6 PR (`gh pr create --base main --head milestone-6`).
